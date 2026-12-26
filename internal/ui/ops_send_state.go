package ui

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"it-ops-tookits/internal/events"
	"it-ops-tookits/internal/tool"

	syssend "it-ops-tookits/internal/builtin/syslog"
	syseng "it-ops-tookits/internal/syslog"
)

const (
	// sendDemoSample 是「填入示例」使用的现场防火墙 RFC5424 报文。
	sendDemoSample = `<190>1 2026-12-24T10:21:33.123456+08:00 core-fw-02 filterd 4821 FW-FLOW [fw@48577 src="10.0.12.8" dst="203.0.113.66" dpt="443"] interface eth-7 blocked TCP handshake action=drop session=88231`

	sendModeRaw   = "raw"   // 原样字节：除目标地址与端口外不改动任何字节
	sendModeRegen = "regen" // 按解析结果重新生成：时间 / 变量 / 报文头按当前配置生成
)

// sendPayloadItem 是一条「最终报文」候选（行原文 + 字节数 + 该条生效的级别 / 权重）。
type sendPayloadItem struct {
	line        string
	bytes       int
	severity    int
	weight      float64
	hasTemplate bool // regen 模式下由模板生成：severity / weight 有效
}

// sendUIState 是 Syslog 发送「F 仪器台」页面的跨帧状态（主线程独占，规约 R1 / R4）。
type sendUIState struct {
	mode      string // raw | regen
	autoParse bool   // 粘贴即解析

	parsedSig string // 已解析的样本原文（用于判断是否需要（重新）解析）
	parsed    syseng.ParsedSample
	parseMs   float64

	payloadSig string // 生成 payloads 时的表单签名
	payloads   []sendPayloadItem
	payloadErr string
	pageIdx    int

	tuneOpen bool
	modal    string // "" | "fullcfg" | "script"

	// —— 查找（发送的数据 / 微调）——
	payFind       string     // 发送的数据：查找词（大小写不敏感）
	payFindIdx    int        // 发送的数据：当前命中序号（0-based）
	payFindSig    string     // 上次命中计算对应的（报文 + 查找词）签名；变化即回到第一处并定位
	payFindApply  bool       // 需要把当前命中滚入视窗
	tuneFind      string     // 微调：查找词
	tuneFindIdx   int        // 微调：当前命中序号（跨字段按面板顺序）
	tuneFindApply bool       // 需要把当前命中在字段里选中（SetTextSelection）
	tuneFindFocus bool       // 同时把键盘焦点交给命中的字段（「定位修改」→ 直接键入覆盖）
	tuneFindSel   [2]int     // 最近一次应用在字段里的选区（rune 偏移，诊断 / 测试用）
	srcTA         ui.Element // 01 原始报文源输入框句柄（发送的数据「修改原文」定位用）
	srcSel        [2]int     // 最近一次在「原始报文源」里选中的偏移（rune，诊断 / 测试用）

	// —— 发送记录（底部动作条按钮 + 发送记录弹层列表）——
	pulses     []sendPulse  // 已完成的发送记录（最多 sendMaxPulses 条）
	runStart   time.Time    // 本轮开始发送的时刻
	runEnd     time.Time    // 本轮结束时刻（未结束为零值）
	listOpen   bool         // 发送记录弹层是否打开
	listFilter string       // "" 全部 | "fail" 仅失败 | "sys" 系统事件
	listExpand int          // 列表中展开的报文序号（0 = 无）
	listFollow bool         // 列表自动跟随最新
	listState  ui.ListState // 列表虚拟滚动状态

	profLoaded  bool
	profVersion int
	profEntries []tool.ProfileEntry
	profileSel  string

	// —— 配置变更追踪（改名 / 「保存配置档」高亮提示）——
	savedName string // 当前表单对应的已保存配置档名（"" = 尚未保存过 / 新建）；改名后保存 = 重命名原配置档
	baseSnap  string // 上次载入 / 保存 / 新建时的配置快照（与当前快照比对得出 dirty）
	dirty     bool   // 当前配置与已保存状态不同 → 高亮「保存配置档」

	scriptText string
	scriptErr  string
	presetSel  string

	// pendingAction 是字段内联动作（解析并填充 / 预览报文），在页面构建完成、输入写回后统一启动。
	pendingAction string

	// —— 「解析并填充」的就地反馈（替代全局 toast 浮层，不新增任何块状区域）——
	fillConfirm time.Time // 最近一次填充成功的时刻：短暂确认态（按钮文字 + 状态条变绿）
	fillHint    string    // 点击「解析并填充」但无法执行时的就地提示（如尚未粘贴原文）
	fillHintAt  time.Time

	// footNote 是底部动作条副标题位的短暂错误提示（如载入配置档失败）：复用既有文本槽，不弹浮层。
	footNote   string
	footNoteAt time.Time
}

// 「解析并填充」就地反馈的持续时长：确认态比提示略短，避免界面长时间停留在异常配色上。
const (
	sendFillConfirmDur = 2200 * time.Millisecond
	sendFillHintDur    = 3200 * time.Millisecond
	sendFootNoteDur    = 3200 * time.Millisecond
)

// confirmFill 记录一次「解析并填充」成功：清掉提示，进入短暂确认态。
func (st *sendUIState) confirmFill() {
	st.fillConfirm = time.Now()
	st.clearFillHint()
}

// clearFillHint 清掉就地提示。
func (st *sendUIState) clearFillHint() {
	st.fillHint = ""
	st.fillHintAt = time.Time{}
}

// fillConfirming 是否处于「已填充」短暂确认态。
func (st *sendUIState) fillConfirming(now time.Time) bool {
	return !st.fillConfirm.IsZero() && now.Sub(st.fillConfirm) < sendFillConfirmDur
}

// fillHinting 是否处于「无法填充」的就地提示态。
func (st *sendUIState) fillHinting(now time.Time) (string, bool) {
	if st.fillHint != "" && now.Sub(st.fillHintAt) < sendFillHintDur {
		return st.fillHint, true
	}
	return "", false
}

// sendState 取得（必要时创建）Syslog 发送页面的状态。
func (a *App) sendState(ts *toolState) *sendUIState {
	if ts.send == nil {
		ts.send = &sendUIState{mode: sendModeRaw, autoParse: true, listFollow: true}
	}
	if ts.send.mode == "" {
		ts.send.mode = sendModeRaw
	}
	return ts.send
}

// sendMaxPulses 发送记录保留的最大条数，超出丢弃最旧的（列表虚拟滚动只渲染可见行）。
const sendMaxPulses = 500

// sendPulse 是一条发送记录：成功 / 失败 / （仅渲染层合成的）正在发送占位。
// 高码率（>200 条/s）下引擎按 100ms 批次聚合，count > 1 表示这条记录代表一批。
type sendPulse struct {
	seq    int
	at     time.Time
	state  string // ok | fail | run
	count  int
	bytes  int
	digest string
	text   string
	err    string
}

// appendPulse 记录一次逐条发送结果，超出上限时丢弃最旧的记录。
func (st *sendUIState) appendPulse(ev events.UiEvent) {
	p := sendPulse{seq: ev.Seq, at: time.Now(), state: "ok", count: 1, bytes: ev.Size, digest: ev.Digest, text: ev.Text}
	if ev.Count > 1 {
		p.count = ev.Count
	}
	if !ev.OK {
		p.state, p.err, p.count = "fail", ev.Err, 1
	}
	if st.runStart.IsZero() {
		st.runStart = p.at
	}
	st.pulses = append(st.pulses, p)
	if len(st.pulses) > sendMaxPulses {
		st.pulses = append([]sendPulse(nil), st.pulses[len(st.pulses)-sendMaxPulses:]...)
	}
}

// beginRun 开始新一轮发送：发送记录清零、重新计时（不删系统事件日志）。
func (st *sendUIState) beginRun() {
	st.pulses = nil
	st.listExpand = 0
	st.runStart = time.Now()
	st.runEnd = time.Time{}
}

// clearLog 清空发送记录：逐条结果与系统事件一并清掉（列表筛选保留）。
func (st *sendUIState) clearLog(ts *toolState) {
	st.pulses = nil
	st.listExpand = 0
	st.runStart = time.Time{}
	st.runEnd = time.Time{}
	if ls := ts.logs[ts.firstLogView(ts.pageID)]; ls != nil {
		ls.lines = nil
	}
}

// pulseStats 读数：成功条数（聚合批次按条数累加）、失败条数。
func (st *sendUIState) pulseStats() (ok, fail int) {
	for _, p := range st.pulses {
		if p.state == "fail" {
			fail++
			continue
		}
		c := p.count
		if c < 1 {
			c = 1
		}
		ok += c
	}
	return
}

// inFlight 正在发送时，在发送记录列表末尾合成一个「发送中」占位行（序号 = 下一条）。
func (st *sendUIState) inFlight(ts *toolState) (sendPulse, bool) {
	if ts.running["start"] == nil {
		return sendPulse{}, false
	}
	seq := 1
	if n := len(st.pulses); n > 0 {
		seq = st.pulses[n-1].seq + 1
	}
	return sendPulse{seq: seq, at: time.Now(), state: "run"}, true
}

// runDur 本轮用时：发送中按当前时刻算，已结束按结束时刻算。
func (st *sendUIState) runDur(now time.Time) time.Duration {
	if st.runStart.IsZero() {
		return 0
	}
	end := st.runEnd
	if end.IsZero() || end.Before(st.runStart) {
		end = now
	}
	if d := end.Sub(st.runStart); d > 0 {
		return d
	}
	return 0
}

// parseNow 纯本地解析一条粘贴的样本（毫秒级，不触网、不发包）。
func (st *sendUIState) parseNow(raw string) {
	start := time.Now()
	if strings.TrimSpace(raw) == "" {
		st.parsed = syseng.ParsedSample{}
		st.parsedSig = raw
		st.parseMs = 0
		return
	}
	st.parsed = syseng.ParseSample(raw)
	st.parsedSig = raw
	st.parseMs = float64(time.Since(start).Microseconds()) / 1000.0
}

// sendFormSignature 把表单当前值压成一个签名（全部字段文本 + 布尔 + 发送语义），用于预览缓存失效判断。
func sendFormSignature(fs *formState) string {
	keys := make([]string, 0, len(fs.text))
	for k := range fs.text {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(fs.text[k])
		b.WriteByte(0)
	}
	fkeys := make([]string, 0, len(fs.flag))
	for k := range fs.flag {
		fkeys = append(fkeys, k)
	}
	sort.Strings(fkeys)
	for _, k := range fkeys {
		b.WriteString(k)
		b.WriteByte('=')
		if fs.flag[k] {
			b.WriteByte('1')
		} else {
			b.WriteByte('0')
		}
		b.WriteByte(0)
	}
	return b.String()
}

// refreshPayloads 重算「发送的数据」候选：原样模式 = 原文一字不改；重新生成 = 复用真实编码器逐条生成。
// 结果按表单签名缓存，只有字段变化时才重算（避免每帧随机变量导致画面抖动，也避免无谓的编码开销）。
func (st *sendUIState) refreshPayloads(fs *formState) {
	sig := st.mode + "\x00" + sendFormSignature(fs)
	if sig == st.payloadSig {
		return
	}
	st.payloadSig = sig
	st.payloads = nil
	st.payloadErr = ""
	if st.mode == sendModeRaw {
		// 仅剥掉复制粘贴自带的单个行尾换行（CR/LF），报文头、BOM、正文、空格一字不动。
		line := strings.TrimSuffix(fs.text["sample_raw"], "\n")
		line = strings.TrimSuffix(line, "\r")
		if strings.TrimSpace(line) == "" {
			st.pageIdx = 0
			return
		}
		st.payloads = []sendPayloadItem{{line: line, bytes: len(line)}}
	} else {
		cfg, err := syssend.BuildSendConfig(fs.params())
		if err != nil {
			st.payloadErr = err.Error()
			st.pageIdx = 0
			return
		}
		items, perr := syseng.PreviewTemplates(cfg)
		if perr != nil {
			st.payloadErr = perr.Error()
		} else {
			for _, it := range items {
				st.payloads = append(st.payloads, sendPayloadItem{
					line: it.Line, bytes: it.Bytes,
					severity: it.Severity, weight: it.Weight, hasTemplate: true,
				})
			}
		}
	}
	if st.pageIdx >= len(st.payloads) {
		st.pageIdx = 0
	}
	if st.pageIdx < 0 {
		st.pageIdx = 0
	}
}

// sendFormatBadge 把格式选项文案归一为（短徽标, 全名）。
func sendFormatBadge(format string) (short, full string) {
	switch {
	case strings.Contains(format, "5424"):
		return "RFC 5424", "RFC 5424"
	case strings.Contains(format, "3164"):
		return "RFC 3164", "RFC 3164"
	case strings.Contains(format, "raw") || strings.Contains(format, "纯正文"):
		return "RAW", "纯正文 Raw（无 syslog 头）"
	case strings.Contains(format, "自定义") || strings.Contains(format, "模板"):
		return "TEMPLATE", "自定义整行模板"
	}
	return "RFC 5424", format
}

// sendFormatToken 把界面格式文案归一为引擎格式 token。
func sendFormatToken(format string) string {
	short, _ := sendFormatBadge(format)
	switch short {
	case "RFC 3164":
		return "rfc3164"
	case "RAW":
		return "raw"
	case "TEMPLATE":
		return "template"
	}
	return "rfc5424"
}

func sendBodyKindLabel(kind string) string {
	switch kind {
	case "kv":
		return "键值对(KV)"
	case "json":
		return "JSON"
	case "cef":
		return "CEF"
	case "leef":
		return "LEEF"
	case "text":
		return "纯文本"
	}
	return ""
}

func fnv32a(s string) uint32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(s))
	return h.Sum32()
}

// sortedKVKeys 返回稳定的 KV 键顺序（map 迭代无序，直接渲染会一帧一变）。
func sortedKVKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// sendSnapshot 生成脚本回放 JSON（当前表单全部参数 + 发送语义），供「脚本参数」弹层导出 / 回填。
func sendSnapshot(fs *formState, st *sendUIState) string {
	params := map[string]any{}
	for k, v := range fs.text {
		params[k] = v
	}
	for k, v := range fs.flag {
		params[k] = v
	}
	params["send_mode"] = st.mode
	obj := map[string]any{
		"app":       "it-ops-toolkit",
		"tool":      "syslog-send",
		"send_mode": st.mode,
		"params":    params,
	}
	b, err := json.MarshalIndent(obj, "", "  ")
	if err != nil {
		return "{}"
	}
	return string(b)
}

// sendApplySnapshot 解析「脚本参数」弹层里的 JSON 并回填表单；返回错误信息（空 = 成功）。
func (a *App) sendApplySnapshot(t tool.Tool, ts *toolState, st *sendUIState, fs *formState, text string) string {
	var obj struct {
		SendMode string         `json:"send_mode"`
		Params   map[string]any `json:"params"`
	}
	if err := json.Unmarshal([]byte(text), &obj); err != nil {
		return "JSON 解析失败：" + err.Error()
	}
	if len(obj.Params) == 0 {
		return "缺少 params 对象"
	}
	a2 := obj.Params
	a2["send_mode"] = obj.SendMode
	a.applyParamsToForms(ts, t, a2)
	mode := strings.ToLower(strings.TrimSpace(obj.SendMode))
	if mode != sendModeRaw && mode != sendModeRegen {
		if v, ok := a2["send_mode"].(string); ok && (v == sendModeRaw || v == sendModeRegen) {
			mode = v
		} else {
			mode = sendModeRegen
		}
	}
	st.mode = mode
	if fs != nil {
		fs.text["send_mode"] = mode
	}
	st.payloadSig = ""
	st.parsedSig = "\x00force" // 让自动解析刷新读数
	return ""
}

// sendConfigKey 汇总参与「配置是否已修改」判定的表单参数（全部字段 + 发送语义），按键排序拼成稳定字符串。
func sendConfigKey(fs *formState, st *sendUIState) string {
	keys := make([]string, 0, len(fs.text)+len(fs.flag))
	for k := range fs.text {
		keys = append(keys, "t:"+k)
	}
	for k := range fs.flag {
		keys = append(keys, "f:"+k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString("mode=")
	b.WriteString(st.mode)
	b.WriteByte('\n')
	for _, k := range keys {
		name := k[2:]
		b.WriteString(name)
		b.WriteByte('=')
		if k[0] == 't' {
			b.WriteString(fs.text[name])
		} else if fs.flag[name] {
			b.WriteByte('1')
		} else {
			b.WriteByte('0')
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// sendMarkClean 把当前表单状态记为「已保存」（载入配置档 / 保存成功 / 新建配置后调用）：
// 之后任何修改（含改配置名称）都会让 dirty = true，触发「保存配置档」高亮。
func (st *sendUIState) sendMarkClean(fs *formState, savedName string) {
	if fs == nil {
		return
	}
	st.savedName = savedName
	st.baseSnap = sendConfigKey(fs, st)
	st.dirty = false
}

// sendSyncDirty 每帧比对当前配置与基线快照 → dirty（首次进入无基线时以当前为基线）。
func (st *sendUIState) sendSyncDirty(fs *formState) {
	if fs == nil {
		return
	}
	cur := sendConfigKey(fs, st)
	if st.baseSnap == "" {
		st.baseSnap = cur
	}
	st.dirty = cur != st.baseSnap
}

// sendModeNote 返回当前发送语义的一句话说明。
func sendModeNote(mode string) string {
	if mode == sendModeRaw {
		return "除目标与端口外，头 / BOM / 正文一字不动"
	}
	return "将重新生成报文头（时间与变量按当前配置）"
}

// sendLogColor 日志级别 → 仪器台配色。
func sendLogColor(o opsPalette, level string) ui.Color {
	switch level {
	case "error":
		return o.Err
	case "warn", "alert":
		return o.Warn
	case "ok":
		return o.Ok
	}
	return o.Ink2
}

var _ = fmt.Sprintf

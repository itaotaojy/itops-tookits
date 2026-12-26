package ui

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	syseng "it-ops-tookits/internal/syslog"
	"it-ops-tookits/internal/tool"
)

// recvToolID 是内置工具「Syslog 接收」的 ID（与 internal/builtin/syslog.RecvToolID 一致）。
const recvToolID = "syslog-recv"

// recvFootNoteDur 底部说明位临时提示（载入失败 / 导出失败等）的停留时长。
const recvFootNoteDur = 3200 * time.Millisecond

// recvUIState 是「Syslog 接收 · F 仪器台」页面的专属跨帧状态（仅 syslog-recv 使用，主线程独占）。
type recvUIState struct {
	// 顶栏配置档快速载入 + 配置档列表缓存（随 dataVersion 失效）
	profLoaded   bool
	profVersion  int
	profEntries  []tool.ProfileEntry
	profileSel   string
	profFilter   string
	profList     ui.ListState
	profLoadedF  bool
	profVerF     int
	profEntriesF []tool.ProfileEntry

	// 已保存基线（dirty 追踪）
	savedName string
	baseSnap  string
	dirty     bool

	// 实时报文快照（每帧从 RecvTool 拉取）
	msgs       []syseng.RecvMsg
	stats      syseng.RecvStats
	prevTotal  int
	rateVal    float64
	rateAt     time.Time
	selSeq     int64
	msgList    ui.ListState
	filterText string
	filterSev  string
	autoScroll bool

	// activeProfile 记录当前正在监听的配置档名（配置档列表行上显示「监听中」）
	activeProfile string

	// 底部日志细栏是否展开
	logOpen bool

	// 底部说明位的临时错误提示（载入失败 / 导出失败）
	footNote   string
	footNoteAt time.Time

	// deleting 记录从配置档列表行发起删除的目标名（动作完成后同步最近配置 / 标签页用）
	deleting string
}

func newRecvUIState() *recvUIState {
	return &recvUIState{autoScroll: true}
}

// recvConfigKey 把接收配置表单归一化为比较键（用于 dirty 判定）。
func recvConfigKey(fs *formState) string {
	if fs == nil {
		return ""
	}
	return strings.Join([]string{
		strings.TrimSpace(fs.text["name"]),
		strings.TrimSpace(fs.text["host"]),
		strings.TrimSpace(fs.text["port"]),
		strings.TrimSpace(fs.text["transport"]),
		strings.TrimSpace(fs.text["max_events"]),
	}, "\x00")
}

// bindProfile 把当前表单绑定到某个配置档（"" = 未保存的新配置）：记录已保存基线并清 dirty。
func (st *recvUIState) bindProfile(name string, fs *formState) {
	st.savedName = strings.TrimSpace(name)
	st.baseSnap = recvConfigKey(fs)
	st.dirty = false
}

// syncDirty 与基线比对刷新 dirty。
func (st *recvUIState) syncDirty(fs *formState) {
	if st.baseSnap == "" {
		st.bindProfile(st.savedName, fs)
		return
	}
	st.dirty = recvConfigKey(fs) != st.baseSnap
}

// saveState 返回保存状态徽标的 (文字, 类别)：类别 "" 已保存 | "dirty" 待保存 | "new" 未保存。
func (st *recvUIState) saveState() (string, string) {
	switch {
	case st.dirty:
		return "待保存", "dirty"
	case st.savedName == "":
		return "未保存", "new"
	default:
		return "已保存", ""
	}
}

// recvCfgErr 校验监听配置表单，返回用户可读错误（空串 = 有效）。
func recvCfgErr(fs *formState) string {
	if fs == nil {
		return ""
	}
	if strings.TrimSpace(fs.text["host"]) == "" {
		return "请填写监听地址（0.0.0.0 或 127.0.0.1）"
	}
	p := strings.TrimSpace(fs.text["port"])
	if n, err := strconv.Atoi(p); err != nil || n < 0 || n > 65535 || p == "" {
		return "端口需为 0-65535 的整数"
	}
	mx := strings.TrimSpace(fs.text["max_events"])
	if n, err := strconv.Atoi(mx); err != nil || n <= 0 || mx == "" {
		return "内存保留条数需为正整数"
	}
	return ""
}

// recvSevGroup 按级别分组：err(0-3) / warn(4) / info(5-6) / debug(7) / unp(未解析)。
func recvSevGroup(m syseng.RecvMsg) string {
	if !m.Parsed {
		return "unp"
	}
	switch {
	case m.Severity <= 3:
		return "err"
	case m.Severity == 4:
		return "warn"
	case m.Severity == 7:
		return "debug"
	default:
		return "info"
	}
}

// recvSevLabel 级别徽标文案：未解析 → 未解析；否则 emerg/alert/crit/err/warning/notice/info/debug。
func recvSevLabel(m syseng.RecvMsg) string {
	if !m.Parsed {
		return "未解析"
	}
	return syseng.SeverityName(m.Severity)
}

// recvMatchSev 级别筛选匹配。filter: "" 全部 | high err+ | warn | info | debug | unparsed。
func recvMatchSev(m syseng.RecvMsg, filter string) bool {
	switch filter {
	case "", "all":
		return true
	case "high":
		return m.Parsed && m.Severity <= 3
	case "warn":
		return m.Parsed && m.Severity == 4
	case "info":
		return m.Parsed && (m.Severity == 5 || m.Severity == 6)
	case "debug":
		return m.Parsed && m.Severity == 7
	case "unparsed":
		return !m.Parsed
	}
	return true
}

// recvMatchText 搜索过滤（内容 / 主机 / 标签 / 对端 / 原文，大小写不敏感）。
func recvMatchText(m syseng.RecvMsg, q string) bool {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return true
	}
	for _, s := range []string{m.Content, m.Host, m.Tag, m.Peer, m.Raw} {
		if strings.Contains(strings.ToLower(s), q) {
			return true
		}
	}
	return false
}

// recvFilterMsgs 按搜索词 + 级别筛选报文（保持接收顺序）。
func recvFilterMsgs(msgs []syseng.RecvMsg, q, sev string) []syseng.RecvMsg {
	out := make([]syseng.RecvMsg, 0, len(msgs))
	for _, m := range msgs {
		if recvMatchSev(m, sev) && recvMatchText(m, q) {
			out = append(out, m)
		}
	}
	return out
}

// recvSevCounts 统计各分组条数，供筛选 chips 与分布图使用。
type recvSevCounts struct {
	All, High, Warn, Info, Debug, Unp int
}

func recvCountSevs(msgs []syseng.RecvMsg) recvSevCounts {
	c := recvSevCounts{All: len(msgs)}
	for _, m := range msgs {
		switch recvSevGroup(m) {
		case "err":
			c.High++
		case "warn":
			c.Warn++
		case "info":
			c.Info++
		case "debug":
			c.Debug++
		default:
			c.Unp++
		}
	}
	return c
}

// recvFmtTime 把 RFC3339 接收时间格式化为 HH:MM:SS（解析失败时截取原串尾部时间片段）。
func recvFmtTime(s string) string {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.Format("15:04:05")
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.Format("15:04:05")
	}
	if len(s) >= 19 && s[10] == 'T' {
		return s[11:19]
	}
	return s
}

// recvDur 秒 → HH:MM:SS。
func recvDur(sec float64) string {
	s := int(sec)
	if s < 0 {
		s = 0
	}
	return fmt.Sprintf("%02d:%02d:%02d", s/3600, (s%3600)/60, s%60)
}

// recvShort 截断过长文本（按 rune，带省略号）。
func recvShort(s string, n int) string {
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	if n == 1 {
		return "…"
	}
	return string(r[:n-1]) + "…"
}

// recvHead 是从原始报文切出的头部字段（用于详情结构色条，与原型 parseRaw 同口径）。
type recvHead struct {
	Fmt   string // RFC 5424 | RFC 3164 | RAW
	OK    bool
	Pri   int
	Ver   string
	Ts    string
	Host  string
	App   string
	Pid   string
	Msgid string
	SD    string
	Msg   string
}

var (
	recvRe5424 = regexp.MustCompile(`^<(\d{1,3})>1 (\S+) (\S+) (\S+) (\S+) (\S+) (?:\[([\s\S]*?)\]|(-)) ?([\s\S]*)$`)
	recvRe3164 = regexp.MustCompile(`^<(\d{1,3})>([A-Z][a-z]{2} \d{1,2} \d{2}:\d{2}:\d{2}) (\S+) ([^:\[\s]+)(?:\[(\d+)\])?: ?([\s\S]*)$`)
)

// recvParseHead 轻量切分报文头（失败时退化为 RAW，仅用于详情展示）。
func recvParseHead(raw string) recvHead {
	if m := recvRe5424.FindStringSubmatch(raw); m != nil {
		pri, _ := strconv.Atoi(m[1])
		sd := m[8]
		if m[7] != "" {
			sd = "[" + m[7] + "]"
		}
		if sd == "" {
			sd = "-"
		}
		return recvHead{Fmt: "RFC 5424", OK: true, Pri: pri, Ver: "1", Ts: m[2], Host: m[3], App: m[4], Pid: m[5], Msgid: m[6], SD: sd, Msg: m[9]}
	}
	if m := recvRe3164.FindStringSubmatch(raw); m != nil {
		pri, _ := strconv.Atoi(m[1])
		return recvHead{Fmt: "RFC 3164", OK: true, Pri: pri, Ts: m[2], Host: m[3], App: m[4], Pid: m[5], Msg: m[6]}
	}
	return recvHead{Fmt: "RAW", Msg: raw}
}

// recvFmtLabel 报文格式徽标文案（未解析 → 未解析；否则 RFC 5424 / RFC 3164）。
func recvFmtLabel(m syseng.RecvMsg) string {
	if !m.Parsed {
		return "未解析"
	}
	if h := recvParseHead(m.Raw); h.OK && h.Fmt != "" {
		return h.Fmt
	}
	return "RFC 3164"
}

// recvSnippet 单行摘要（列表内容列用）。
func recvSnippet(m syseng.RecvMsg) string {
	if m.Content != "" {
		return strings.ReplaceAll(strings.ReplaceAll(m.Content, "\r\n", " "), "\n", " ")
	}
	return strings.ReplaceAll(strings.ReplaceAll(m.Raw, "\r\n", " "), "\n", " ")
}

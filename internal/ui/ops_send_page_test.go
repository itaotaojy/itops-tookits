package ui

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// saveOpsShot 在设置 OPS_UI_SHOT=<目录> 时把离屏渲染结果存成 PNG，用于人工核对仪器台界面。
func saveOpsShot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("OPS_UI_SHOT")
	if dir == "" {
		return
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatalf("create shot: %v", err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatalf("encode shot: %v", err)
	}
}

// enterSendConsole 进入 Syslog 发送 → 新建配置（仪器台详情态）。
func enterSendConsole(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if err := tt.Click("Syslog 发送"); err != nil {
		t.Fatalf("点击 Syslog 发送失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("新建配置"); err != nil {
		t.Fatalf("点击新建配置失败: %v", err)
	}
	tt.Frame()
}

// TestSendInstrumentConsoleLayout 仪器台主界面：两栏骨架 + 发送配置带 + 发送的数据 + 底部固定 5 按钮 +
// 原样字节默认语义 + 日志条。
func TestSendInstrumentConsoleLayout(t *testing.T) {
	app, tt, _ := newTestApp(t)
	enterSendConsole(t, tt)
	saveOpsShot(t, tt, "impl-send-empty.png")

	for _, want := range []string{
		"原始报文源", "粘贴即解析", "重新解析", "填入示例", "解析并填充", "字段与 KV 提取",
		"数据与发送", "发送配置", "发送的数据", "原样字节（默认）", "按解析结果重新生成",
		"微调", "预览报文", "开始发送", "发送记录", "停止", "保存配置档", "删除配置档", "自检",
		"完整配置", "脚本参数", "发送台", "配置档",
	} {
		if !tt.HasText(want) {
			t.Errorf("仪器台缺少文本 %q", want)
		}
	}
	// 5 个原生 Form 按钮全部在场（零删减）
	form := sendFormSpec(app.reg.Get(sendToolID))
	if form == nil {
		t.Fatal("未找到 send-form 规格")
	}
	if len(form.Fields) != 26 {
		t.Fatalf("Schema 字段数应为 26（移除预览条数后），得到 %d", len(form.Fields))
	}
	for _, b := range form.Buttons {
		if !tt.HasText(b.Label) {
			t.Errorf("缺少动作按钮 %q", b.Label)
		}
	}
	// 旧版「发送目标 / 消息内容」不再是主屏大标题（消息内容收进微调）
	ts := app.toolStates[sendToolID]
	fs := ts.forms["send-form"]
	if fs.text["send_mode"] != sendModeRaw {
		t.Errorf("新建配置默认发送语义应为原样字节 raw，得到 %q", fs.text["send_mode"])
	}
	if !tt.HasText("先在左侧粘贴一条现场报文") {
		t.Errorf("空原文时应给出提示，实际文本=%v", tt.Texts())
	}
}

// TestSendInstrumentImportFeedbackInline 「解析并填充」的反馈走页面内就地提示：
// 空原文点击 → 状态条琥珀提示（不弹全局 toast）；粘贴样本后填充 → 按钮短暂变「已填充 ✓」、状态条变绿。
func TestSendInstrumentImportFeedbackInline(t *testing.T) {
	app, tt, _ := newTestApp(t)
	enterSendConsole(t, tt)
	if err := tt.Click("解析并填充"); err != nil {
		t.Fatalf("点击解析并填充失败: %v", err)
	}
	tt.Frame()
	if _, active := app.actFlash(sendToolID, "import_sample", ""); active {
		t.Errorf("空原文点击解析并填充不应触发按钮完成高亮")
	}
	if !tt.HasText("请先粘贴一条现场报文") {
		t.Errorf("状态条应就地提示先粘贴原文；文本=%v", tt.Texts())
	}
	saveOpsShot(t, tt, "impl-send-fill-hint.png")

	// 粘上原文后再点：进入绿色确认态，按钮显示「已填充 ✓」，同样没有全局 toast。
	ts := app.toolStates[sendToolID]
	fs := ts.forms["send-form"]
	fs.text["sample_raw"] = sendDemoSample
	tt.Frame()
	for i := 0; i < 50 && !tt.HasText("解析并填充"); i++ {
		time.Sleep(20 * time.Millisecond)
		tt.Frame()
	}
	if err := tt.Click("解析并填充"); err != nil {
		t.Fatalf("点击解析并填充失败: %v", err)
	}
	ok := false
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(40 * time.Millisecond)
		tt.Frame()
		if tt.HasText("已填充到表单配置") && tt.HasText("已填充 ✓") {
			ok = true
			break
		}
	}
	if !ok {
		t.Fatalf("应进入就地确认态（状态条 + 按钮）；文本=%v", tt.Texts())
	}
	if ok, active := app.actFlash(sendToolID, "import_sample", ""); !active || !ok {
		t.Errorf("填充成功后按钮应短暂高亮（成功绿），得到 ok=%v active=%v", ok, active)
	}
	saveOpsShot(t, tt, "impl-send-fill-ok.png")
}

// TestSendInstrumentPasteParseAndPayload 粘贴即解析（0 点击）：原文一变就本地解析；
// 「发送的数据」在原样模式下与原文逐字节一致，不手工改一个字节。
func TestSendInstrumentPasteParseAndPayload(t *testing.T) {
	app, tt, _ := newTestApp(t)
	enterSendConsole(t, tt)
	ts := app.toolStates[sendToolID]
	st := ts.send
	fs := ts.forms["send-form"]

	sample := "<134>1 2024-09-10T19:14:55.000002+08:00 出口防火墙 出口防火墙 9828 - - " +
		"\ufeffdevid=\"3\" dname=\"出口防火墙\" type=\"dns\" severity=\"info\" dns_domain=\"self.events.data.microsoft.com\" dns_len=\"48\" time=\"1725966895\""
	fs.text["sample_raw"] = sample
	tt.Frame()
	tt.Frame()
	saveOpsShot(t, tt, "impl-send-pasted.png")

	// 0 点击：auto parse 已生效
	if st.parsedSig != sample {
		t.Fatalf("粘贴后应自动解析，parsedSig 未更新")
	}
	if st.parsed.Hostname != "出口防火墙" || st.parsed.ProcID != "9828" {
		t.Errorf("自动解析结果不对: host=%q procid=%q", st.parsed.Hostname, st.parsed.ProcID)
	}
	if !tt.HasText("本地解析完成") {
		t.Errorf("状态条应显示本地解析完成；文本=%v", tt.Texts())
	}
	// 原样字节：最终报文 === 原文（含 BOM、引号、空格）
	if len(st.payloads) != 1 || st.payloads[0].line != sample {
		t.Fatalf("原样模式下最终报文必须与原文逐字节一致；got=%q", st.payloads[0].line)
	}
	if st.payloads[0].bytes != len(sample) {
		t.Errorf("字节数应为 %d，得到 %d", len(sample), st.payloads[0].bytes)
	}
	if !tt.HasText(sample) {
		t.Errorf("主视窗应直接展示完整原文")
	}
	if !tt.HasText("RFC 5424") {
		t.Errorf("应展示格式徽标 RFC 5424")
	}
	if !tt.HasText("local0 / info") {
		t.Errorf("摘要行应展示 local0 / info 级别")
	}
	// KV 提取表出现自动解析出的字段
	if !tt.HasText("dns_domain") {
		t.Errorf("KV 提取应展示 dns_domain 字段")
	}

	// 暗色「机架」主题：同一套结构换令牌（暖纸白 ↔ 机架）
	app.themePref = "dark"
	tt.Frame()
	tt.Frame()
	saveOpsShot(t, tt, "impl-send-pasted-dark.png")
	app.themePref = "light"
	tt.Frame()
}

// TestSendInstrumentTemplateEditor 自定义整行模板：选中格式后主屏出现编辑器，默认字段一键填入，
// 占位符 chip 追加；原样字节模式下给出显式警告与切换按钮（不自作主张改语义）。
func TestSendInstrumentTemplateEditor(t *testing.T) {
	app, tt, _ := newTestApp(t)
	enterSendConsole(t, tt)
	ts := app.toolStates[sendToolID]
	st := ts.send
	fs := ts.forms["send-form"]

	fs.text["sample_raw"] = sendDemoSample
	fs.text["format"] = "自定义整行模板"
	fs.text["header_template"] = ""
	tt.Frame()
	tt.Frame()

	if !tt.HasText("整行模板") || !tt.HasText("填入默认字段模板") {
		t.Fatalf("选中模板格式后主屏应出现整行模板编辑器；文本=%v", tt.Texts())
	}
	if !tt.HasText("当前是「原样字节」模式：模板不生效") {
		t.Errorf("原样字节模式下应明确提示模板不生效")
	}
	saveOpsShot(t, tt, "impl-send-htpl.png")

	if err := tt.Click("填入默认字段模板"); err != nil {
		t.Fatalf("点击填入默认字段模板失败: %v", err)
	}
	tt.Frame()
	if fs.text["header_template"] != sendHtpl5424 {
		t.Errorf("应填入 5424 默认字段模板，得到 %q", fs.text["header_template"])
	}
	if err := tt.Click("3164 样式"); err != nil {
		t.Fatalf("点击 3164 样式失败: %v", err)
	}
	tt.Frame()
	if fs.text["header_template"] != sendHtpl3164 {
		t.Errorf("应填入 3164 样式模板，得到 %q", fs.text["header_template"])
	}
	// 点占位符 chip 追加
	if err := tt.Click("{procid}"); err != nil {
		t.Fatalf("点击占位符 {procid} 失败: %v", err)
	}
	tt.Frame()
	if !strings.HasSuffix(fs.text["header_template"], "{procid}") {
		t.Errorf("点击占位符应追加到模板末尾，得到 %q", fs.text["header_template"])
	}
	// 切到「重新生成」：警告消失、最终报文由引擎按模板生成
	if err := tt.Click("改按模板重新生成"); err != nil {
		t.Fatalf("点击改按模板重新生成失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if st.mode != sendModeRegen || fs.text["send_mode"] != sendModeRegen {
		t.Errorf("应显式切换到 regen，得到 mode=%q param=%q", st.mode, fs.text["send_mode"])
	}
	if st.payloadErr != "" {
		t.Fatalf("regen 预览报错: %s", st.payloadErr)
	}
	if len(st.payloads) == 0 || !strings.HasPrefix(st.payloads[0].line, "<") {
		t.Errorf("regen 模式应生成带 PRI 头的报文，得到 %+v", st.payloads)
	}
}

// TestSendInstrumentModesAndPager 语义拨杆：原样 ↔ 重新生成；重新生成下按模板条数翻页。
func TestSendInstrumentModesAndPager(t *testing.T) {
	app, tt, _ := newTestApp(t)
	enterSendConsole(t, tt)
	ts := app.toolStates[sendToolID]
	st := ts.send
	fs := ts.forms["send-form"]

	fs.text["sample_raw"] = sendDemoSample
	fs.text["templates"] = "first body line\nsecond body line"
	fs.text["hostname"] = "core-fw-02"
	fs.text["tag"] = "filterd"
	tt.Frame()
	tt.Frame()
	if st.mode != sendModeRaw {
		t.Fatalf("默认应为 raw")
	}
	if st.payloads[0].line != sendDemoSample {
		t.Fatalf("raw 模式 payload 应等于原文")
	}

	if err := tt.Click("按解析结果重新生成"); err != nil {
		t.Fatalf("点击语义拨杆失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if st.mode != sendModeRegen {
		t.Fatalf("点击后应切到 regen")
	}
	if len(st.payloads) != 2 {
		t.Fatalf("两条正文模板应生成 2 条候选报文，得到 %d", len(st.payloads))
	}
	if !strings.Contains(st.payloads[0].line, "core-fw-02") || !strings.Contains(st.payloads[0].line, "filterd") {
		t.Errorf("regen 报文应由当前字段生成，得到 %q", st.payloads[0].line)
	}
	if !strings.Contains(st.payloads[0].line, "first body line") {
		t.Errorf("第一条候选应是 first body line，得到 %q", st.payloads[0].line)
	}
	if !tt.HasText("1 / 2") {
		t.Errorf("翻页器应显示 1 / 2")
	}
	if err := tt.Click("›"); err != nil {
		t.Fatalf("点击下一页失败: %v", err)
	}
	tt.Frame()
	if st.pageIdx != 1 || !tt.HasText("2 / 2") {
		t.Errorf("翻页后应为第 2 条；idx=%d 文本=%v", st.pageIdx, tt.Texts())
	}
	if !strings.Contains(st.payloads[1].line, "second body line") {
		t.Errorf("第 2 条候选应含 second body line，得到 %q", st.payloads[1].line)
	}
	// 切回原样：payload 恢复为原文
	if err := tt.Click("原样字节（默认）"); err != nil {
		t.Fatalf("点击原样字节失败: %v", err)
	}
	tt.Frame()
	if st.mode != sendModeRaw || st.payloads[0].line != sendDemoSample {
		t.Errorf("切回 raw 后载荷应为原文，得到 %q", st.payloads[0].line)
	}
}

// TestSendInstrumentPreviewAndStart 预览报文（日志条自动展开）+ 原样字节开始发送（UDP 回环到未监听端口也不报错）。
func TestSendInstrumentPreviewAndStart(t *testing.T) {
	app, tt, _ := newTestApp(t)
	enterSendConsole(t, tt)
	ts := app.toolStates[sendToolID]
	st := ts.send
	fs := ts.forms["send-form"]

	fs.text["sample_raw"] = sendDemoSample
	fs.text["host"] = "127.0.0.1"
	fs.text["port"] = "1514"
	fs.text["max_count"] = "2"
	fs.text["stop_mode"] = "按总条数停止"
	fs.text["templates"] = "first body line | 3 | 2\nsecond body line | 6 | 1"
	tt.Frame()
	tt.Frame()
	// 切到「重新生成」：两行消息 → 预览恰好 2 条，并显示每行的级别 / 权重。
	if err := tt.Click("按解析结果重新生成"); err != nil {
		t.Fatalf("点击按解析结果重新生成失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if len(st.payloads) != 2 {
		t.Fatalf("两行消息应生成 2 条候选报文，得到 %d", len(st.payloads))
	}
	if !st.payloads[0].hasTemplate || st.payloads[0].severity != 3 || st.payloads[0].weight != 2 {
		t.Errorf("第 1 条应带行尾级别=3、权重=2，得到 %+v", st.payloads[0])
	}
	if !tt.HasText("级别 err(3) · 权重 2") {
		t.Errorf("预览区应显示当前报文的级别与权重；文本=%v", tt.Texts())
	}
	if err := tt.Click("›"); err != nil {
		t.Fatalf("点击下一页失败: %v", err)
	}
	tt.Frame()
	if !tt.HasText("级别 info(6) · 权重 1") {
		t.Errorf("翻到第 2 条应显示 info(6) / 权重 1；文本=%v", tt.Texts())
	}

	if err := tt.Click("预览报文"); err != nil {
		t.Fatalf("点击预览报文失败: %v", err)
	}
	if !st.listOpen || st.listFilter != "sys" {
		t.Errorf("点击预览报文后应打开「发送日志」弹层并按「系统事件」筛选：open=%v filter=%q", st.listOpen, st.listFilter)
	}
	previewed := false
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(40 * time.Millisecond)
		tt.Frame()
		if tt.HasText("#2 [") {
			previewed = true
			break
		}
	}
	if !previewed {
		t.Fatalf("预览应按消息行数生成 2 条；文本=%v", tt.Texts())
	}
	if tt.HasText("#3 [") {
		t.Errorf("两行消息不应生成第 3 条预览")
	}
	for _, want := range []string{"err(3)", "info(6)", "权重 2", "权重 1"} {
		if !tt.HasText(want) {
			t.Errorf("预览日志应包含 %q（逐行级别 / 权重）；文本=%v", want, tt.Texts())
		}
	}
	// 切回原样字节发送 2 条（UDP 127.0.0.1:1514 无人监听也不应导致失败）
	if err := tt.Click("关闭 ESC"); err != nil {
		t.Fatalf("关闭发送日志弹层失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if st.listOpen {
		t.Fatalf("点「关闭 ESC」后发送日志弹层应关闭")
	}
	if err := tt.Click("原样字节（默认）"); err != nil {
		t.Fatalf("切回原样字节失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("开始发送"); err != nil {
		t.Fatalf("点击开始发送失败: %v", err)
	}
	sent := false
	deadline = time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(60 * time.Millisecond)
		tt.Frame()
		if ts.running["start"] == nil && len(st.pulses) >= 2 && !st.runEnd.IsZero() {
			sent = true
			break
		}
	}
	if !sent {
		t.Fatalf("原样字节发送未在 15 秒内完成；pulses=%d logs=%v", len(st.pulses), logTexts(ts, "send-log"))
	}
	// 两条成功脉冲：成功计数 2、失败 0、列表里出现 #0001 与 #0002
	okN, failN := st.pulseStats()
	if okN != 2 || failN != 0 {
		t.Errorf("发送记录读数应为 成功 2 / 失败 0，得到 %d / %d", okN, failN)
	}
	if st.pulses[0].state != "ok" || st.pulses[1].seq != 2 || st.pulses[0].bytes == 0 || st.pulses[0].digest == "" {
		t.Errorf("发送记录内容不对: %+v", st.pulses)
	}
	tt.Frame()
	if !tt.HasText("发送记录") {
		t.Errorf("底栏应提供「发送记录」按钮")
	}
	if st.mode != sendModeRaw {
		t.Errorf("发送不应改变发送语义")
	}
	// 点底栏「发送记录」→ 打开弹层列表：逐条发送日志（成功行 + 系统事件）
	if err := tt.Click("发送记录"); err != nil {
		t.Fatalf("点击 发送记录 失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !st.listOpen {
		t.Fatalf("点「发送记录」应打开发送记录弹层")
	}
	for _, want := range []string{"发送记录", "DISPATCH LOG", "全部", "系统事件", "自动跟随最新", "复制全部"} {
		if !tt.HasText(want) {
			t.Errorf("发送记录弹层缺少 %q", want)
		}
	}
	if !tt.HasText("成功") || !tt.HasText("SYS") {
		t.Errorf("发送日志弹层应同时列出逐条结果与系统事件")
	}
}

func logTexts(ts *toolState, id string) []string {
	ls := ts.logs[id]
	if ls == nil {
		return nil
	}
	out := make([]string, 0, len(ls.lines))
	for _, l := range ls.lines {
		out = append(out, l.Text)
	}
	return out
}

// TestSendInstrumentFullConfigAndScript 「完整配置」弹层与「脚本参数」回填。
func TestSendInstrumentFullConfigAndScript(t *testing.T) {
	app, tt, _ := newTestApp(t)
	enterSendConsole(t, tt)
	ts := app.toolStates[sendToolID]
	fs := ts.forms["send-form"]

	fs.text["sample_raw"] = sendDemoSample
	fs.text["format"] = "RFC 5424（推荐）"
	tt.Frame()
	tt.Frame()

	if err := tt.Click("完整配置"); err != nil {
		t.Fatalf("点击完整配置失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	for _, want := range []string{"A　报文头字段", "B　时间来源、编码与预览", "C　故障注入", "D　模板变量、常用场景与权重", "PROCID", "MSGID"} {
		if !tt.HasText(want) {
			t.Errorf("完整配置弹层缺少 %q；文本=%v", want, tt.Texts())
		}
	}
	saveOpsShot(t, tt, "impl-send-fullcfg.png")
	// 点常用场景示例 → 追加到 templates
	before := fs.text["templates"]
	_ = before
	if err := tt.Click("关闭 ESC"); err != nil {
		t.Fatalf("关闭完整配置失败: %v", err)
	}
	tt.Frame()
	if ts.send.modal != "" {
		t.Errorf("关闭后 modal 应清空，得到 %q", ts.send.modal)
	}

	// 脚本参数：打开 → 快照 JSON → 改名后回填
	fs.text["name"] = "改名前的配置"
	tt.Frame()
	if err := tt.Click("脚本参数"); err != nil {
		t.Fatalf("点击脚本参数失败: %v", err)
	}
	tt.Frame()
	if !strings.Contains(ts.send.scriptText, `"tool": "syslog-send"`) || !strings.Contains(ts.send.scriptText, `"send_mode": "raw"`) {
		t.Errorf("脚本快照内容不对: %s", ts.send.scriptText)
	}
	// 模拟用户编辑 JSON：改名字段与端口
	edited := strings.Replace(ts.send.scriptText, "改名前的配置", "脚本回填配置", 1)
	edited = strings.Replace(edited, `"port": "1514"`, `"port": "2514"`, 1)
	ts.send.scriptText = edited
	tt.Frame()
	if err := tt.Click("应用并回填表单"); err != nil {
		t.Fatalf("点击应用并回填表单失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if fs.text["name"] != "脚本回填配置" || fs.text["port"] != "2514" {
		t.Errorf("脚本参数未回填表单：name=%q port=%q", fs.text["name"], fs.text["port"])
	}
	if ts.send.modal != "" {
		t.Errorf("回填成功后应关闭脚本参数弹层")
	}
}

// TestSendInstrumentProfilesTabAndQuickLoad 顶栏「配置档」页签走配置档列表（新建配置可用），
// 保存配置档后顶栏下拉可快速载入并恢复 raw 语义。
func TestSendInstrumentProfilesTabAndQuickLoad(t *testing.T) {
	app, tt, _ := newTestApp(t)
	enterSendConsole(t, tt)
	ts := app.toolStates[sendToolID]
	fs := ts.forms["send-form"]

	fs.text["sample_raw"] = sendDemoSample
	fs.text["name"] = "工单-88231-回放"
	fs.text["host"] = "10.0.0.9"
	tt.Frame()
	tt.Frame()
	if err := tt.Click("保存配置档"); err != nil {
		t.Fatalf("点击保存配置档失败: %v", err)
	}
	saved := false
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(40 * time.Millisecond)
		tt.Frame()
		if len(ts.send.profEntries) > 0 {
			saved = true
			break
		}
	}
	if !saved {
		t.Fatalf("保存配置档后顶栏应刷新出配置档条目；文本=%v", tt.Texts())
	}
	// 切到配置档页签 → 列表出现已保存条目与「新建配置」
	if err := tt.Click("配置档 1"); err != nil {
		t.Fatalf("点击配置档页签失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if ts.mode != "list" {
		t.Fatalf("应切到配置档列表态")
	}
	if !tt.HasText("新建配置") || !tt.HasText("工单-88231-回放") {
		t.Errorf("配置档列表应显示已保存条目与新建按钮；文本=%v", tt.Texts())
	}
	// 回到发送台
	if err := tt.Click("发送台"); err != nil {
		t.Fatalf("点击发送台页签失败: %v", err)
	}
	tt.Frame()
	if ts.mode != "detail" {
		t.Fatalf("应回到发送台")
	}
	// 从顶栏下拉快速载入
	if err := tt.Click("载入配置档…"); err != nil {
		t.Fatalf("点击配置档下拉失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if err := tt.Click("工单-88231-回放"); err != nil {
		t.Fatalf("在下拉中点击配置档失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	tt.Frame()
	if fs.text["host"] != "10.0.0.9" {
		t.Errorf("快速载入后 host 应为 10.0.0.9，得到 %q", fs.text["host"])
	}
	if ts.send.mode != sendModeRaw {
		t.Errorf("载入 raw 配置档后语义应为 raw，得到 %q", ts.send.mode)
	}
	if fs.text["sample_raw"] == "" || ts.send.payloads[0].line != fs.text["sample_raw"] {
		t.Errorf("载入后原样载荷应与保存的原文一致")
	}
}

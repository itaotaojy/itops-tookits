package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// findSample 一条含重复词的现场报文：出口防火墙 ×3（hostname 位置 1 次 + KV dname 1 次 + dns 段 1 次）。
const findSample = `<134>1 2024-09-10T19:14:55.000002+08:00 出口防火墙 出口防火墙 9828 - - ` +
	"\ufeff" + `devid="3" dname="出口防火墙" type="dns" severity="info" dns_domain="self.events.data.microsoft.com" dns_len="48"`

func TestFindAllFold(t *testing.T) {
	cases := []struct {
		text, q string
		want    [][2]int
	}{
		{"abcABCabc", "abc", [][2]int{{0, 3}, {3, 6}, {6, 9}}}, // 大小写不敏感
		{"aaaa", "aa", [][2]int{{0, 2}, {2, 4}}},               // 不重叠
		{"出口防火墙 到 出口防火墙", "出口防火墙", [][2]int{{0, 5}, {8, 13}}},  // 中文
		{"abc", "abcd", nil}, // 比原文长
		{"abc", "", nil},     // 空查询
		{"", "a", nil},       // 空原文
		{"dns_domain and DNS", "DnS", [][2]int{{0, 3}, {15, 18}}}, // 混合大小写
	}
	for _, c := range cases {
		got := findAllFold(c.text, c.q)
		if len(got) != len(c.want) {
			t.Errorf("findAllFold(%q, %q) = %v, want %v", c.text, c.q, got, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("findAllFold(%q, %q)[%d] = %v, want %v", c.text, c.q, i, got[i], c.want[i])
			}
		}
	}
}

// TestSendFindPayload 「发送的数据」内置查找：输入即高亮、Enter / ‹ › 循环、无匹配提示、
// 「修改原文」跳到左侧原始报文源同一处选中并聚焦，直接键入即完成修改（报文随之更新、命中重算）。
func TestSendFindPayload(t *testing.T) {
	app, tt, _ := newTestApp(t)
	enterSendConsole(t, tt)
	ts := app.toolStates[sendToolID]
	st := ts.send
	fs := ts.forms["send-form"]
	fs.text["sample_raw"] = findSample
	tt.Frame()
	tt.Frame()
	if len(st.payloads) != 1 || st.payloads[0].line != findSample {
		t.Fatalf("原样模式 payload 应等于原文")
	}

	// 定位查找框并输入：输入即生效（无需点按钮）
	if err := tt.Click("查找报文内容"); err != nil {
		t.Fatalf("查找框不可点: %v", err)
	}
	tt.Frame()
	tt.Type("出口防火墙")
	tt.Frame()
	tt.Frame()
	saveOpsShot(t, tt, "impl-send-find.png")

	if st.payFind != "出口防火墙" {
		t.Fatalf("st.payFind = %q, want 出口防火墙", st.payFind)
	}
	if !tt.HasText("1 / 3") {
		t.Errorf("应显示 1 / 3（命中 3 处），实际文本=%v", tt.Texts())
	}
	if !tt.HasText("修改原文") {
		t.Errorf("原样模式下命中后应出现「修改原文」")
	}
	if !tt.HasText("出口防火墙") {
		t.Errorf("高亮后正文仍应包含报文内容")
	}

	// Enter → 下一处；到尾部回绕
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if st.payFindIdx != 1 || !tt.HasText("2 / 3") {
		t.Errorf("Enter 后应在第 2 处，idx=%d 文本=%v", st.payFindIdx, tt.Texts())
	}
	// 下一处按钮
	if err := tt.Click("下一处"); err != nil {
		t.Fatalf("点下一处失败: %v", err)
	}
	tt.Frame()
	if st.payFindIdx != 2 || !tt.HasText("3 / 3") {
		t.Errorf("下一处后应在第 3 处，idx=%d", st.payFindIdx)
	}
	if err := tt.Click("下一处"); err != nil {
		t.Fatalf("点下一处失败: %v", err)
	}
	tt.Frame()
	if st.payFindIdx != 0 || !tt.HasText("1 / 3") {
		t.Errorf("末处点下一处应回绕到第 1 处，idx=%d", st.payFindIdx)
	}
	// 上一处按钮回绕到末处
	if err := tt.Click("上一处"); err != nil {
		t.Fatalf("点上一处失败: %v", err)
	}
	tt.Frame()
	if st.payFindIdx != 2 || !tt.HasText("3 / 3") {
		t.Errorf("第 1 处点上一处应到末处，idx=%d", st.payFindIdx)
	}

	// 「修改原文」：左侧原始报文源选中最先出现的同一个词并聚焦
	hits := findAllFold(findSample, "出口防火墙")
	if len(hits) != 3 {
		t.Fatalf("样本命中数应为 3，得到 %d", len(hits))
	}
	if err := tt.Click("修改原文"); err != nil {
		t.Fatalf("点修改原文失败: %v", err)
	}
	tt.Frame()
	if st.srcSel != hits[0] {
		t.Errorf("修改原文应在原始报文源选中 %v，得到 %v", hits[0], st.srcSel)
	}
	if !tt.Focused("原始报文源") {
		t.Errorf("修改原文后键盘焦点应在「原始报文源」")
	}
	// 直接键入覆盖选中词 → 原文第 1 处被替换；payload 更新、命中重算为 2 处
	tt.Type("核心-出口")
	tt.Frame()
	tt.Frame()
	if !strings.Contains(fs.text["sample_raw"], "核心-出口") {
		t.Fatalf("键入应覆盖选中词，原文=%q", fs.text["sample_raw"])
	}
	if strings.Count(fs.text["sample_raw"], "出口防火墙") != 2 {
		t.Fatalf("应只剩 2 处「出口防火墙」，原文=%q", fs.text["sample_raw"])
	}
	if len(st.payloads) != 1 || st.payloads[0].line != fs.text["sample_raw"] {
		t.Fatalf("原样模式下 payload 应跟随原文更新")
	}
	if !tt.HasText("1 / 2") {
		t.Errorf("命中应重算为 1 / 2，实际=%v", tt.Texts())
	}
}

// TestSendFindPayloadNoMatchAndRegen 无匹配提示 → Esc 清除（恢复单节点纯文本）→
// 重新生成模式下命中后「在微调中修改」：自动展开微调、带入同一查找词并定位 / 聚焦到字段。
func TestSendFindPayloadNoMatchAndRegen(t *testing.T) {
	app, tt, _ := newTestApp(t)
	enterSendConsole(t, tt)
	ts := app.toolStates[sendToolID]
	st := ts.send
	fs := ts.forms["send-form"]
	fs.text["sample_raw"] = findSample
	tt.Frame()
	tt.Frame()

	if err := tt.Click("查找报文内容"); err != nil {
		t.Fatalf("查找框不可点: %v", err)
	}
	tt.Frame()
	tt.Type("绝不存在的内容")
	tt.Frame()
	tt.Frame()
	if !tt.HasText("无匹配") {
		t.Errorf("无命中时应显示「无匹配」，文本=%v", tt.Texts())
	}
	if tt.HasText("修改原文") || tt.HasText("在微调中修改") {
		t.Errorf("无命中时不应出现修改按钮")
	}
	if !tt.HasText(findSample) {
		t.Errorf("无命中时仍应显示完整原文（单节点纯文本）")
	}

	// ✕ 清除查找：清空并把焦点留在输入框
	if err := tt.Click("清除查找"); err != nil {
		t.Fatalf("点清除查找失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if st.payFind != "" {
		t.Fatalf("点 ✕ 应清空查找词，得到 %q", st.payFind)
	}
	if !tt.HasText(findSample) {
		t.Errorf("清除后应恢复完整原文显示")
	}
	// 清空后焦点仍在输入框：直接键入新词；Esc 也能清空
	tt.Type("出口")
	tt.Frame()
	tt.Frame()
	if st.payFind != "出口" {
		t.Fatalf("清除后直接键入应生效，得到 %q", st.payFind)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if st.payFind != "" {
		t.Fatalf("Esc 应清空查找词，得到 %q", st.payFind)
	}
	if !tt.HasText(findSample) {
		t.Errorf("Esc 清空查找后应恢复完整原文显示")
	}

	// 切到「按解析结果重新生成」
	if err := tt.Click("按解析结果重新生成"); err != nil {
		t.Fatalf("切重新生成失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if st.mode != sendModeRegen {
		t.Fatalf("应切到重新生成模式，得到 %q", st.mode)
	}
	fs.text["hostname"] = "出口防火墙-b"
	fs.text["templates"] = "line one 出口防火墙"
	tt.Frame()
	tt.Frame()
	if err := tt.Click("查找报文内容"); err != nil {
		t.Fatalf("查找框不可点: %v", err)
	}
	tt.Frame()
	tt.Type("出口防火墙")
	tt.Frame()
	tt.Frame()
	if !tt.HasText("在微调中修改") {
		t.Fatalf("重新生成模式下命中后应出现「在微调中修改」，文本=%v", tt.Texts())
	}
	if err := tt.Click("在微调中修改"); err != nil {
		t.Fatalf("点「在微调中修改」失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	saveOpsShot(t, tt, "impl-send-find-tune.png")
	if !st.tuneOpen {
		t.Fatalf("应自动展开微调面板")
	}
	if st.tuneFind != "出口防火墙" {
		t.Fatalf("微调查找词应带入 %q，得到 %q", "出口防火墙", st.tuneFind)
	}
	if !tt.Focused("主机 HOSTNAME") {
		t.Errorf("「在微调中修改」应把焦点放到第一个命中字段（主机 HOSTNAME）")
	}
}

// TestSendFindTune 微调面板查找：扫字段 / 内容、命中计数、命中词在输入框内选中、
// 「定位修改」聚焦并直接键入覆盖、‹ › 跨字段循环、Facility 下拉按展示名命中、无匹配提示。
func TestSendFindTune(t *testing.T) {
	app, tt, _ := newTestApp(t)
	enterSendConsole(t, tt)
	ts := app.toolStates[sendToolID]
	st := ts.send
	fs := ts.forms["send-form"]
	fs.text["sample_raw"] = findSample
	fs.text["hostname"] = "出口防火墙-A"
	fs.text["tag"] = "edge-fw"
	fs.text["templates"] = "first line 出口防火墙 here\nsecond 出口防火墙 line"
	tt.Frame()
	tt.Frame()

	// 展开「微调」
	if err := tt.Click("微调"); err != nil {
		t.Fatalf("展开微调失败: %v", err)
	}
	tt.Frame()
	if !st.tuneOpen {
		t.Fatalf("微调面板应已展开")
	}
	if err := tt.Click("查找微调字段"); err != nil {
		t.Fatalf("微调查找框不可点: %v", err)
	}
	tt.Frame()
	tt.Type("出口防火墙")
	tt.Frame()
	tt.Frame()
	if st.tuneFind != "出口防火墙" {
		t.Fatalf("st.tuneFind = %q", st.tuneFind)
	}
	// 命中：hostname 值 1 处 + templates 2 处 = 3
	if !tt.HasText("1 / 3") {
		t.Errorf("应显示 1 / 3，实际文本=%v", tt.Texts())
	}
	// 当前命中（hostname 值第 0..5 rune）应已在输入框内选中
	if st.tuneFindSel != [2]int{0, 5} {
		t.Errorf("hostname 命中选区应为 [0,5)，得到 %v", st.tuneFindSel)
	}
	// 定位修改 → 焦点进入 hostname 字段，直接键入覆盖选中词
	if err := tt.Click("定位修改"); err != nil {
		t.Fatalf("点定位修改失败: %v", err)
	}
	tt.Frame()
	if !tt.Focused("主机 HOSTNAME") {
		t.Errorf("定位修改后焦点应在「主机 HOSTNAME」输入框")
	}
	tt.Type("核心出口")
	tt.Frame()
	tt.Frame()
	if fs.text["hostname"] != "核心出口-A" {
		t.Fatalf("键入应覆盖选中词，hostname=%q", fs.text["hostname"])
	}
	// 剩下 templates 2 处命中 → 当前自动落在第 1 处
	if !tt.HasText("1 / 2") {
		t.Errorf("修改后命中应重算为 1 / 2，实际=%v", tt.Texts())
	}
	// 下一处 → templates 第 2 处，再定位修改并覆盖：只改选中的那一处
	if err := tt.Click("下一处"); err != nil {
		t.Fatalf("点下一处失败: %v", err)
	}
	tt.Frame()
	if !tt.HasText("2 / 2") {
		t.Errorf("应在第 2 处（2 / 2），实际=%v", tt.Texts())
	}
	if err := tt.Click("定位修改"); err != nil {
		t.Fatalf("点定位修改失败: %v", err)
	}
	tt.Frame()
	if !tt.Focused("消息内容") {
		t.Errorf("定位修改后焦点应在「消息内容」多行框")
	}
	tt.Type("改名")
	tt.Frame()
	tt.Frame()
	if fs.text["templates"] != "first line 出口防火墙 here\nsecond 改名 line" {
		t.Fatalf("应只覆盖选中的第 2 处，templates=%q", fs.text["templates"])
	}

	// Esc 清空查找 → 输入 Facility 展示名的一部分：下拉字段按展示名命中
	if err := tt.Click("查找微调字段"); err != nil {
		t.Fatalf("微调查找框不可点: %v", err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if st.tuneFind != "" {
		t.Fatalf("Esc 应清空微调查找词，得到 %q", st.tuneFind)
	}
	tt.Type("local7")
	tt.Frame()
	tt.Frame()
	if st.tuneFind != "local7" {
		t.Fatalf("st.tuneFind = %q, want local7", st.tuneFind)
	}
	if !tt.HasText("1 / 1") {
		t.Errorf("Facility 展示名应命中 1 处，实际=%v", tt.Texts())
	}
	// 无匹配
	tt.Type("-zzzz")
	tt.Frame()
	tt.Frame()
	if !tt.HasText("无匹配") {
		t.Errorf("微调无命中时应显示「无匹配」，文本=%v", tt.Texts())
	}
	// ✕ 清除
	if err := tt.Click("清除查找"); err != nil {
		t.Fatalf("点清除查找失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if st.tuneFind != "" {
		t.Fatalf("点 ✕ 应清空微调查找词，得到 %q", st.tuneFind)
	}
}

// TestSendFindTuneScanFields scanTuneHits 覆盖标题命中、多行逐次命中与枚举整体命中。
func TestSendFindTuneScanFields(t *testing.T) {
	app, tt, _ := newTestApp(t)
	enterSendConsole(t, tt)
	ts := app.toolStates[sendToolID]
	st := ts.send
	fs := ts.forms["send-form"]
	fs.text["hostname"] = "edge-01"
	fs.text["tag"] = "mockd"
	fs.text["facility"] = "23 · local7"
	fs.text["templates"] = "ping ok\nping fail"
	tt.Frame()
	flds := sendFieldMap(sendFormSpec(app.reg.Get(sendToolID)))

	// 值命中：tag + templates 各按出现次数
	st.tuneFind = "mock"
	hits := app.scanTuneHits(st, fs, flds)
	if len(hits) != 1 || hits[0].field != "tag" {
		t.Errorf("查 mock 应只命中 tag 值：%v", hits)
	}
	st.tuneFind = "ping"
	hits = app.scanTuneHits(st, fs, flds)
	if len(hits) != 2 || hits[0].field != "templates" || hits[0].start != 0 || hits[1].start != 8 {
		t.Errorf("查 ping 应在 templates 命中 2 处（0 与 8）：%v", hits)
	}
	// 标题命中："Facility" 标题 + 值（展示名 local7 含 local7 不匹配 Facility；标题含 facility）
	st.tuneFind = "facility"
	hits = app.scanTuneHits(st, fs, flds)
	foundLabel := false
	for _, h := range hits {
		if h.field == "facility" && !h.selectable {
			foundLabel = true
		}
	}
	if !foundLabel {
		t.Errorf("查 facility 应命中 Facility 字段标题：%v", hits)
	}
	// 枚举按展示名整体命中一次
	st.tuneFind = "LOCAL7"
	hits = app.scanTuneHits(st, fs, flds)
	if len(hits) != 1 || hits[0].field != "facility" || hits[0].selectable {
		t.Errorf("查 LOCAL7 应整体命中 facility 下拉一次：%v", hits)
	}
	// 空查找词 → 无命中
	st.tuneFind = ""
	if hits := app.scanTuneHits(st, fs, flds); len(hits) != 0 {
		t.Errorf("空查找词不应有命中：%v", hits)
	}
}

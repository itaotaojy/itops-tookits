package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestHomeToolMatrixAndPopovers 首页：最近配置空态 + 工具矩阵全量卡片；顶部「工具矩阵」「最近配置」下拉面板开合。
func TestHomeToolMatrixAndPopovers(t *testing.T) {
	app, tt, _ := newTestApp(t)
	saveOpsShot(t, tt, "impl-home.png")

	// 首页即默认视图，没有左侧菜单栏
	if !app.showHome || app.tabIdx != -1 {
		t.Fatalf("默认应停在首页（showHome=%v tabIdx=%d）", app.showHome, app.tabIdx)
	}
	if !tt.HasText("IT 运维工具箱") || !tt.HasText("还没有保存过配置档") {
		t.Fatalf("首页内容不完整；文本=%v", tt.Texts())
	}
	// 工具矩阵卡片：仅展示常用工具，旧版解析/模板类工具不在矩阵中
	hidden := []string{"Syslog 解析", "Syslog 模板", "IPMI 解析"}
	for _, want := range []string{"MIB 解析", "Syslog 发送", "SNMP Mock", "IPMI Mock"} {
		if !tt.HasText(want) {
			t.Errorf("首页工具矩阵缺少工具 %q", want)
		}
	}
	for _, gone := range hidden {
		if tt.HasText(gone) {
			t.Errorf("首页工具矩阵不应再展示 %q", gone)
		}
	}
	if !tt.HasText("共 4 个") {
		t.Errorf("工具计数应只统计矩阵内可见工具（共 4 个）；文本=%v", tt.Texts())
	}

	// 工具矩阵下拉
	if err := tt.Click("工具矩阵"); err != nil {
		t.Fatalf("点击工具矩阵失败: %v", err)
	}
	tt.Frame()
	if app.topMenu != "matrix" {
		t.Fatalf("点击后应打开工具矩阵面板，topMenu=%q", app.topMenu)
	}
	if !tt.HasText("点击打开；已打开的工具会切回它的标签页") {
		t.Errorf("工具矩阵面板未渲染")
	}
	for _, gone := range hidden {
		if tt.HasText(gone) {
			t.Errorf("工具矩阵下拉面板不应再展示 %q", gone)
		}
	}
	saveOpsShot(t, tt, "impl-topbar-matrix.png")
	if err := tt.Click("工具矩阵"); err != nil {
		t.Fatalf("再次点击工具矩阵失败: %v", err)
	}
	tt.Frame()
	if app.topMenu != "" {
		t.Errorf("再次点击应收起工具矩阵面板，topMenu=%q", app.topMenu)
	}

	// 最近配置下拉（此时还没有保存过配置档）
	if err := tt.Click("最近配置"); err != nil {
		t.Fatalf("点击最近配置失败: %v", err)
	}
	tt.Frame()
	if app.topMenu != "recent" {
		t.Fatalf("点击后应打开最近配置面板，topMenu=%q", app.topMenu)
	}
	if !tt.HasText("最近常用配置") || !tt.HasText("一点即回；↗ 在新标签页打开") {
		t.Errorf("最近配置面板未渲染；文本=%v", tt.Texts())
	}
	if err := tt.Click("最近配置"); err != nil {
		t.Fatalf("再次点击最近配置失败: %v", err)
	}
	tt.Frame()
	if app.topMenu != "" {
		t.Errorf("再次点击应收起最近配置面板，topMenu=%q", app.topMenu)
	}
}

// TestHomeOpenToolTabAndClose 首页工具卡片 → 新标签页打开工具列表态 → 顶部「首页」返回 → 点标签切回 → × 关闭标签回首页。
func TestHomeOpenToolTabAndClose(t *testing.T) {
	app, tt, _ := newTestApp(t)
	if err := tt.Click("Syslog 发送"); err != nil {
		t.Fatalf("点击首页工具卡片 Syslog 发送失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if app.showHome || app.tabIdx != 0 || len(app.tabs) != 1 || app.activeTool != sendToolID {
		t.Fatalf("应在新标签页打开 syslog-send：home=%v idx=%d tabs=%d tool=%q", app.showHome, app.tabIdx, len(app.tabs), app.activeTool)
	}
	if !tt.HasText("新建配置") || !tt.HasText("共 0 条") {
		t.Errorf("工具标签页应显示配置档列表态")
	}

	// 顶部首页按钮回到首页
	if err := tt.Click("首页"); err != nil {
		t.Fatalf("点击首页失败: %v", err)
	}
	tt.Frame()
	if !app.showHome || app.tabIdx != -1 {
		t.Fatalf("点首页后应回到首页")
	}
	if !tt.HasText("最近配置") || !tt.HasText("工具矩阵") {
		t.Errorf("首页内容缺失")
	}

	// 再点同名标签（顶部标签文字排在首页卡片之前）→ 切回该工具标签页
	if err := tt.Click("Syslog 发送"); err != nil {
		t.Fatalf("点击标签页 Syslog 发送失败: %v", err)
	}
	tt.Frame()
	if app.showHome || len(app.tabs) != 1 {
		t.Errorf("点标签应切回已有标签页且不新增：home=%v tabs=%d", app.showHome, len(app.tabs))
	}

	// 关闭标签页 → 回首页且标签清空
	if err := tt.Click("×"); err != nil {
		t.Fatalf("点击关闭标签页失败: %v", err)
	}
	tt.Frame()
	if len(app.tabs) != 0 || !app.showHome || app.tabIdx != -1 {
		t.Errorf("关闭唯一标签后应回首页：tabs=%d home=%v idx=%d", len(app.tabs), app.showHome, app.tabIdx)
	}
}

// TestRecentConfigOneClickAndNewTab 保存配置档 → 首页「最近配置」出现卡片（一键返回）→ ↗ 在新标签页打开
// → 首页卡片点击复用已开标签 → 最近配置下拉面板 → ↗ 新标签再开一个标签。
func TestRecentConfigOneClickAndNewTab(t *testing.T) {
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
	for i := 0; i < 100 && !saved; i++ {
		tt.Frame()
		if len(ts.send.profEntries) > 0 {
			saved = true
		}
	}
	if !saved {
		t.Fatalf("保存配置档后应出现配置档条目；文本=%v", tt.Texts())
	}

	// 首页：最近配置卡片出现
	if err := tt.Click("首页"); err != nil {
		t.Fatalf("点击首页失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("工单-88231-回放") {
		t.Fatalf("首页最近配置应显示刚保存的配置档；文本=%v", tt.Texts())
	}
	if !tt.HasText("最近使用 1 · 已保存 1") {
		t.Errorf("首页最近配置计数不对；文本=%v", tt.Texts())
	}
	if !tt.HasText("Tx") && !tt.HasText("TX") {
		t.Errorf("最近配置卡片应显示工具代码片 TX")
	}
	saveOpsShot(t, tt, "impl-home-recent.png")

	// ↗ 在新标签页打开：已有 1 个普通标签（Syslog 发送），再追加 1 个配置标签
	if err := tt.Click("↗"); err != nil {
		t.Fatalf("点击卡片 ↗ 失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if len(app.tabs) != 2 {
		t.Fatalf("↗ 应在新标签页打开（tabs 应为 2），得到 %d", len(app.tabs))
	}
	if app.showHome || app.activeTool != sendToolID || app.tabIdx != 1 {
		t.Errorf("应激活新的配置标签页：home=%v tool=%q idx=%d", app.showHome, app.activeTool, app.tabIdx)
	}
	if ts.mode != "detail" || ts.detailID != "工单-88231-回放" {
		t.Errorf("新标签页应直接载入该配置档：mode=%q detailID=%q", ts.mode, ts.detailID)
	}
	if fs.text["host"] != "10.0.0.9" || fs.text["sample_raw"] == "" {
		t.Errorf("载入的配置档字段不对：host=%q", fs.text["host"])
	}
	if ts.send.mode != sendModeRaw {
		t.Errorf("载入 raw 配置档后语义应为原样字节，得到 %q", ts.send.mode)
	}
	if !tt.HasText("原始报文源") || !tt.HasText("Syslog 发送 · 工单-88231-回放") {
		t.Errorf("应显示配置标签页标题；文本=%v", tt.Texts())
	}
	saveOpsShot(t, tt, "impl-recent-tab.png")

	// 回首页 → 最近配置下拉面板
	if err := tt.Click("首页"); err != nil {
		t.Fatalf("点击首页失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("最近配置"); err != nil {
		t.Fatalf("点击最近配置失败: %v", err)
	}
	tt.Frame()
	if app.topMenu != "recent" || !tt.HasText("最近常用配置") {
		t.Fatalf("最近配置面板应打开")
	}
	saveOpsShot(t, tt, "impl-topbar-recent.png")
	// 面板内「↗ 新标签」再开一个标签页（第 3 个）
	if err := tt.Click("↗ 新标签"); err != nil {
		t.Fatalf("点击 ↗ 新标签失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if len(app.tabs) != 3 || app.topMenu != "" {
		t.Errorf("面板 ↗ 新标签应追加标签并收起面板：tabs=%d topMenu=%q", len(app.tabs), app.topMenu)
	}
	if app.showHome || app.tabIdx != 2 {
		t.Errorf("应激活新开的第 3 个标签：idx=%d", app.tabIdx)
	}

	// 回首页点卡片本体（一键返回）：同工具+同配置档的标签已存在 → 复用，不再新增
	if err := tt.Click("首页"); err != nil {
		t.Fatalf("点击首页失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("工单-88231-回放"); err != nil {
		t.Fatalf("点击最近配置卡片失败: %v", err)
	}
	tt.Frame()
	if len(app.tabs) != 3 {
		t.Errorf("一键返回应复用已有标签页（tabs 仍为 3），得到 %d", len(app.tabs))
	}
	if app.showHome || app.tabIdx != 1 {
		t.Errorf("一键返回应切到第一个匹配的配置标签页（idx=1），得到 %d", app.tabIdx)
	}
	if ts.mode != "detail" || ts.detailID != "工单-88231-回放" {
		t.Errorf("一键返回后应停在该配置档详情：mode=%q detailID=%q", ts.mode, ts.detailID)
	}
}

// TestTopbarKeepsClearOfWindowControls 隐藏系统标题栏后，顶部应用栏同时充当窗口标题栏：
// 当系统窗口按钮（最小化 / 最大化 / 关闭）覆盖在顶栏右侧时，顶栏控件要让出这段空间（c.TitleBar().Right）。
func TestTopbarKeepsClearOfWindowControls(t *testing.T) {
	_, tt, _ := newTestApp(t)
	tt.SetTitleBar(ui.TitleBar{Height: 44, Right: 138})
	tt.Frame()
	withBar, ok := tt.Find("设置")
	if !ok {
		t.Fatal("未找到顶部设置按钮")
	}
	if withBar.X+withBar.W > float32(1400-138) {
		t.Errorf("设置按钮应让出系统窗口按钮的位置：right=%v（应 ≤ %d）", withBar.X+withBar.W, 1400-138)
	}
	tt.SetTitleBar(ui.TitleBar{})
	tt.Frame()
	noBar, ok := tt.Find("设置")
	if !ok {
		t.Fatal("未找到顶部设置按钮（无系统按钮）")
	}
	if noBar.X <= withBar.X {
		t.Errorf("没有系统窗口按钮时设置按钮应更靠右：with=%v without=%v", withBar.X, noBar.X)
	}
	if noBar.X+noBar.W > 1396 || noBar.X < 1300 {
		t.Errorf("设置按钮应贴在顶栏右端：%+v", noBar)
	}
}

// TestRecentConfigPersistedAcrossRestart 最近配置持久化到 settings 表：重建 App 后仍能读到。
func TestRecentConfigPersistedAcrossRestart(t *testing.T) {
	app, tt, _ := newTestApp(t)
	enterSendConsole(t, tt)
	ts := app.toolStates[sendToolID]
	fs := ts.forms["send-form"]
	fs.text["sample_raw"] = sendDemoSample
	fs.text["name"] = "夜间回放"
	tt.Frame()
	if err := tt.Click("保存配置档"); err != nil {
		t.Fatalf("点击保存配置档失败: %v", err)
	}
	saved := false
	for i := 0; i < 100 && !saved; i++ {
		tt.Frame()
		if len(ts.send.profEntries) > 0 {
			saved = true
		}
	}
	if !saved {
		t.Fatalf("配置档未保存成功")
	}
	v, err := app.core.Store.GetSetting(recentConfigsKey)
	if err != nil || v == "" {
		t.Fatalf("最近配置应写入 settings（key=%s）：v=%q err=%v", recentConfigsKey, v, err)
	}
	app.recentLoaded = false
	app.recent = nil
	app.loadRecents()
	if len(app.recent) != 1 || app.recent[0].Profile != "夜间回放" || app.recent[0].ToolID != sendToolID {
		t.Errorf("重启后读回的最近配置不对：%+v", app.recent)
	}
}

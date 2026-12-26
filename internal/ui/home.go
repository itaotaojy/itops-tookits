package ui

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"it-ops-tookits/internal/tool"
)

// appTab 顶部标签页：某个工具（可绑定一个已载入的配置档）。
type appTab struct {
	ToolID  string
	Profile string // 非空 = 打开时按该配置档载入详情
	Title   string // 标签标题（≤20 字符）
}

// recentConfig 一条「最近 / 常用配置」（跨工具聚合）：来自各工具保存的配置档 + 本次使用记录。
type recentConfig struct {
	ToolID   string `json:"tool"`
	ToolName string `json:"-"`
	Profile  string `json:"profile"`
	Title    string `json:"title"`
	Sub      string `json:"sub,omitempty"`
	UsedAt   int64  `json:"used_at,omitempty"` // Unix 毫秒；0 = 已保存但本次还没用过
}

const recentConfigsKey = "ui.recent_configs"

// ---------- 导航 / 标签页状态操作 ----------

// openHome 回到首页（最近配置 + 工具矩阵）。
func (a *App) openHome() {
	a.showHome = true
	a.showSettings = false
	a.topMenu = ""
	a.tabIdx = -1
}

// openSettingsPage 打开设置页。
func (a *App) openSettingsPage() {
	a.showSettings = true
	a.showHome = false
	a.topMenu = ""
	a.tabIdx = -1
}

// openToolTab 打开一个工具：已有同工具的普通标签页则切回，否则新开标签页。
func (a *App) openToolTab(toolID string) {
	t := a.reg.Get(toolID)
	if t == nil {
		return
	}
	for i, tab := range a.tabs {
		if tab.ToolID == toolID && tab.Profile == "" {
			a.activateTab(i)
			return
		}
	}
	a.tabs = append(a.tabs, appTab{ToolID: toolID, Title: truncateRunes(t.Descriptor().Name, 20)})
	a.activateTab(len(a.tabs) - 1)
}

// activateTab 切到某个标签页：按表状态复位到列表态，带配置档的标签直接载入详情。
func (a *App) activateTab(i int) {
	if i < 0 || i >= len(a.tabs) {
		a.openHome()
		return
	}
	tab := a.tabs[i]
	t := a.reg.Get(tab.ToolID)
	if t == nil {
		a.openHome()
		return
	}
	a.tabIdx = i
	a.topMenu = ""
	a.showHome = false
	a.showSettings = false
	a.activeTool = tab.ToolID
	ts := a.stateFor(t)
	if tab.Profile != "" {
		a.openDetail(ts, t, tab.Profile)
	} else {
		ts.mode = "list"
		ts.detailID = ""
	}
}

// openConfig 打开一个配置档（一键返回 / 在新标签页打开）。
// newTab=false：已有同工具 + 同配置档的标签页则直接切回；newTab=true：总是新开一个标签页。
func (a *App) openConfig(toolID, profile, title string, newTab bool) {
	if strings.TrimSpace(profile) == "" {
		a.openToolTab(toolID)
		return
	}
	if !newTab {
		for i, tab := range a.tabs {
			if tab.ToolID == toolID && tab.Profile == profile {
				a.activateTab(i)
				a.recordRecent(toolID, profile, title, "")
				return
			}
		}
	}
	t := a.reg.Get(toolID)
	if t == nil {
		return
	}
	tabTitle := t.Descriptor().Name
	if title != "" {
		tabTitle = t.Descriptor().Name + " · " + title
	}
	a.tabs = append(a.tabs, appTab{ToolID: toolID, Profile: profile, Title: truncateRunes(tabTitle, 24)})
	a.activateTab(len(a.tabs) - 1)
	a.recordRecent(toolID, profile, title, "")
}

// closeTab 关闭标签页；关掉当前页则切到相邻标签，关完则回首页。
func (a *App) closeTab(i int) {
	if i < 0 || i >= len(a.tabs) {
		return
	}
	wasActive := a.tabIdx == i
	a.tabs = append(a.tabs[:i], a.tabs[i+1:]...)
	if len(a.tabs) == 0 {
		a.openHome()
		return
	}
	switch {
	case wasActive:
		ni := i
		if ni >= len(a.tabs) {
			ni = len(a.tabs) - 1
		}
		a.activateTab(ni)
	case a.tabIdx > i:
		a.tabIdx--
	}
}

// tabForTool 返回某工具的第一个标签页索引（没有则 -1）。
func (a *App) tabForTool(toolID string) int {
	for i, tab := range a.tabs {
		if tab.ToolID == toolID {
			return i
		}
	}
	return -1
}

// pruneTabs 清理已不存在的工具留下的标签页（插件被禁用 / 卸载后）。
func (a *App) pruneTabs() {
	if len(a.tabs) == 0 {
		return
	}
	out := make([]appTab, 0, len(a.tabs))
	newIdx := -1
	for i, tab := range a.tabs {
		if !a.reg.Has(tab.ToolID) {
			continue
		}
		if i == a.tabIdx {
			newIdx = len(out)
		}
		out = append(out, tab)
	}
	a.tabs = out
	if len(a.tabs) == 0 {
		a.tabIdx = -1
		if !a.showHome && !a.showSettings {
			a.openHome()
		}
		return
	}
	if newIdx >= 0 {
		a.tabIdx = newIdx
	} else if a.tabIdx >= len(a.tabs) {
		a.tabIdx = len(a.tabs) - 1
	} else if a.tabIdx >= 0 && newIdx == -1 && !a.showHome && !a.showSettings {
		a.tabIdx = -1
		a.openHome()
	}
}

// truncateRunes 按字符数截断并以 … 结尾（标签 / 卡片标题用）。
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	if n <= 1 {
		return "…"
	}
	return string(r[:n-1]) + "…"
}

// ---------- 最近配置（跨工具聚合 + 持久化） ----------

// isConfigTool 判断工具是否是「配置档型」（Profiles 行带删除配置档动作，而不是运行批次历史）。
func isConfigTool(d tool.Descriptor) bool {
	for _, pg := range d.Pages {
		for _, v := range pg.Views {
			if v.Profiles == nil {
				continue
			}
			for _, act := range v.Profiles.Actions {
				if act.ActionID == "delete_profile" {
					return true
				}
			}
		}
	}
	return false
}

func (a *App) loadRecents() {
	if a.recentLoaded {
		return
	}
	a.recentLoaded = true
	if a.core == nil || a.core.Store == nil {
		return
	}
	if s, err := a.core.Store.GetSetting(recentConfigsKey); err == nil && s != "" {
		_ = json.Unmarshal([]byte(s), &a.recent)
	}
}

func (a *App) saveRecents() {
	if a.core == nil || a.core.Store == nil {
		return
	}
	if b, err := json.Marshal(a.recent); err == nil {
		_ = a.core.Store.SetSetting(recentConfigsKey, string(b))
	}
}

// recordRecent 记录一次配置档使用（置顶、去重、最多 12 条），并写入 settings 表。
func (a *App) recordRecent(toolID, profile, title, sub string) {
	if strings.TrimSpace(profile) == "" {
		return
	}
	a.loadRecents()
	key := toolID + "\x00" + profile
	out := make([]recentConfig, 0, len(a.recent)+1)
	out = append(out, recentConfig{ToolID: toolID, Profile: profile, Title: title, Sub: sub, UsedAt: time.Now().UnixMilli()})
	for _, r := range a.recent {
		if r.ToolID+"\x00"+r.Profile == key {
			continue
		}
		if len(out) >= 12 {
			break
		}
		out = append(out, r)
	}
	a.recent = out
	a.saveRecents()
}

// noteProfileOpened 通用配置档列表里打开 / 查看某个配置档时记一笔最近使用（仅配置档型工具）。
func (a *App) noteProfileOpened(t tool.Tool, entry tool.ProfileEntry) {
	d := t.Descriptor()
	if !isConfigTool(d) {
		return
	}
	a.recordRecent(d.ID, entry.ID, entry.Title, entry.Sub)
}

// dropRecent 从最近使用记录中移除某个配置档（配置档改名 / 删除后调用，避免「最近配置」残留旧名）。
func (a *App) dropRecent(toolID, profile string) {
	if strings.TrimSpace(profile) == "" {
		return
	}
	a.loadRecents()
	key := toolID + "\x00" + profile
	out := make([]recentConfig, 0, len(a.recent))
	for _, r := range a.recent {
		if r.ToolID+"\x00"+r.Profile == key {
			continue
		}
		out = append(out, r)
	}
	a.recent = out
	a.saveRecents()
}

// onSendProfileChanged Syslog 发送配置档动作（保存 / 删除）成功后的状态同步：
//   - 保存：记住当前表单对应的配置档名、刷新已保存基线（清 dirty）；若改了配置名称（old → new），
//     视为重命名原配置档：同步已打开的标签页标题 / 关联、最近配置记录与 detailID（后端按 _old_name 原地改名）。
//   - 删除：解除与当前表单的关联（再保存 = 新建配置档），同步标签页与最近配置。
func (a *App) onSendProfileChanged(ts *toolState, action string) {
	st := ts.send
	fs := ts.forms["send-form"]
	if st == nil || fs == nil {
		return
	}
	name := strings.TrimSpace(fs.text["name"])
	t := a.reg.Get(sendToolID)
	toolName := "Syslog 发送"
	if t != nil {
		toolName = t.Descriptor().Name
	}
	switch action {
	case "save_profile":
		if name == "" {
			return
		}
		old := st.savedName
		st.sendMarkClean(fs, name)
		ts.detailID = name
		if old != "" && old != name {
			a.dropRecent(sendToolID, old)
			title := truncateRunes(toolName+" · "+name, 24)
			for i := range a.tabs {
				if tab := &a.tabs[i]; tab.ToolID == sendToolID && tab.Profile == old {
					tab.Profile = name
					tab.Title = title
				}
			}
		}
		a.recordRecent(sendToolID, name, name, "")
	case "delete_profile":
		old := strings.TrimSpace(st.savedName)
		if old == "" || old != name {
			old = name
		}
		if old != "" {
			a.dropRecent(sendToolID, old)
			if ts.detailID == old {
				ts.detailID = ""
			}
			for i := range a.tabs {
				if tab := &a.tabs[i]; tab.ToolID == sendToolID && tab.Profile == old {
					tab.Profile = ""
					tab.Title = truncateRunes(toolName, 20)
				}
			}
		}
		if st.savedName == old {
			st.savedName = ""
		}
	}
}

// savedConfigs 汇总所有配置档型工具当前保存的配置档（按 dataVersion 缓存，避免每帧查库）。
func (a *App) savedConfigs() []recentConfig {
	if a.savedCfgLoaded && a.savedCfgVer == a.dataVersion {
		return a.savedCfgs
	}
	var out []recentConfig
	for _, t := range a.reg.All() {
		d := t.Descriptor()
		if !isConfigTool(d) {
			continue
		}
		for _, pg := range d.Pages {
			for _, v := range pg.Views {
				if v.Profiles == nil {
					continue
				}
				entries, err := v.Profiles.Source("")
				if err != nil {
					continue
				}
				for _, e := range entries {
					out = append(out, recentConfig{ToolID: d.ID, ToolName: d.Name, Profile: e.ID, Title: e.Title, Sub: e.Sub})
				}
			}
		}
	}
	a.savedCfgs = out
	a.savedCfgVer = a.dataVersion
	a.savedCfgLoaded = true
	return out
}

// recentConfigs 合并「最近使用（按使用时间倒序）」+「其余已保存的常用配置」，并剔除已删除的配置档。
func (a *App) recentConfigs() []recentConfig {
	a.loadRecents()
	saved := a.savedConfigs()
	byKey := make(map[string]recentConfig, len(saved))
	for _, s := range saved {
		byKey[s.ToolID+"\x00"+s.Profile] = s
	}
	seen := map[string]bool{}
	out := make([]recentConfig, 0, len(saved))
	for _, rc := range a.recent {
		k := rc.ToolID + "\x00" + rc.Profile
		s, ok := byKey[k]
		if !ok || seen[k] {
			continue
		}
		s.UsedAt = rc.UsedAt
		out = append(out, s)
		seen[k] = true
	}
	for _, s := range saved {
		k := s.ToolID + "\x00" + s.Profile
		if seen[k] {
			continue
		}
		out = append(out, s)
		seen[k] = true
	}
	return out
}

// toolCodeOf 工具 ID → 两位导轨代码（未知工具回退 "TO"）。
func (a *App) toolCodeOf(toolID string) string {
	if t := a.reg.Get(toolID); t != nil {
		return railCode(t.Descriptor().Icon)
	}
	return "TO"
}

// matrixHiddenTools 是「工具矩阵」（首页卡片 / 顶部下拉 / 工具计数）中不展示的工具。
// 这些旧版解析/模板类工具仍保留注册与代码（最近配置、脚本、测试仍可打开），只是不再占用主界面矩阵入口。
var matrixHiddenTools = map[string]bool{
	"syslog-parse":    true, // Syslog 解析
	"syslog-template": true, // Syslog 模板
	"ipmi-parse":      true, // IPMI 解析
}

// matrixVisible 过滤出工具矩阵中应展示的工具（保持原有顺序）。
func matrixVisible(tools []tool.Tool) []tool.Tool {
	out := make([]tool.Tool, 0, len(tools))
	for _, tl := range tools {
		if matrixHiddenTools[tl.Descriptor().ID] {
			continue
		}
		out = append(out, tl)
	}
	return out
}

// toolBlurb 工具矩阵卡片上的一句话说明（未收录的工具回退到首个页面标题）。
func toolBlurb(d tool.Descriptor) string {
	switch d.Name {
	case "MIB 解析":
		return "MIB 文件解析 · OID 树浏览"
	case "Syslog 解析":
		return "Syslog 日志解析 · 级别 / 关键字筛选"
	case "Syslog 模板":
		return "Syslog 模板配置 · 预解析与验证"
	case "Syslog 发送":
		return "Syslog 发送 · 原样字节 / 模板回放"
	case "Syslog 接收":
		return "Syslog 接收 · 监听与导出"
	case "SNMP Mock":
		return "SNMP Mock · 设备模拟与 GET 测试"
	case "IPMI 解析":
		return "IPMI 解析 · 采集批次与记录查询"
	case "IPMI Mock":
		return "IPMI Mock · 传感器状态机模拟"
	}
	if len(d.Pages) > 0 {
		return d.Pages[0].Title
	}
	return d.ID
}

// ---------- 顶部应用栏 ----------

func (a *App) tbDivider(c *ui.Context, r railColors) {
	ui.Box(c).Width(1).Height(20).Background(r.Line).Margin(4, 4)
}

func (a *App) tbNavBtn(c *ui.Context, r railColors, key, label string, active, caret bool) ui.Element {
	b := ui.ButtonBase(c.Key(key)).Height(28).Padding(0, 10).Radius(5).AlignItems(ui.Center).Gap(5).Shrink(0)
	b.Background(ui.Transparent)
	if active {
		b.Background(r.ActiveBG)
	} else if b.Hovered() {
		b.Background(r.HoverBG)
	}
	b.Children(func() {
		col := r.Ink2
		w := 500
		if active {
			col = r.Accent
			w = 700
		}
		ui.Text(c, label).FontSize(12).FontWeight(w).TextColor(col).SingleLine()
		if caret {
			cc := r.Ink3
			if active {
				cc = r.Accent
			}
			ui.Text(c, "▾").FontSize(9).TextColor(cc).SingleLine()
		}
	})
	return b
}

// topbar 顶部应用栏（全局）：品牌 · 首页 · 工具矩阵▾ · 最近配置▾ · 标签页 · 设置。
// 窗口使用隐藏标题栏（mygo.TitleBarHidden）：这一条就是窗口标题栏——整条可拖动（DragWindow，双击最大化），
// 并按 c.TitleBar() 在左右两端留出系统窗口按钮（最小化 / 最大化 / 关闭）的位置，控件不被盖住。
func (a *App) topbar(c *ui.Context, p appPalette) {
	r := railColorsFor(p.Dark)
	mono := "monospace"

	tb := c.TitleBar()
	h := float32(44)
	if tb.Height > h {
		h = tb.Height
	}
	padL := float32(8) + tb.Left
	padR := float32(8) + tb.Right

	ui.Row(c.Key("app-topbar")).FillWidth().Height(h).Shrink(0).Background(r.BG).
		BorderWidth(0, 0, 1, 0).BorderColor(r.Line).Padding(0, padR, 0, padL).AlignItems(ui.Center).Gap(4).
		DragWindow().Children(func() {
		// 品牌
		ui.Row(c.Key("tb-brand")).AlignItems(ui.Center).Gap(8).Padding(0, 4, 0, 4).Children(func() {
			ui.Box(c.Key("tb-logo")).Size(26, 26).Radius(6).Background(r.ChipBG).Border(1, r.Line2).
				AlignItems(ui.Center).Justify(ui.Center).Shrink(0).Children(func() {
				brandImage(c, true).Size(16, 16)
			})
			ui.Text(c, "IT Ops Toolkit").FontSize(12.5).Bold().Font(mono).TextColor(r.Ink).SingleLine()
			ui.Text(c, "v"+a.Version).FontSize(8.5).Font(mono).TextColor(r.Ink3).SingleLine()
		})
		a.tbDivider(c, r)

		// 首页
		homeActive := a.showHome
		if a.tbNavBtn(c, r, "tb-home", "首页", homeActive, false).Clicked() {
			a.openHome()
		}

		// 工具矩阵（下拉面板）
		mBtn := a.tbNavBtn(c, r, "tb-matrix", "工具矩阵", a.topMenu == "matrix", true)
		if mBtn.Clicked() {
			if a.topMenu == "matrix" {
				a.topMenu = ""
			} else {
				a.topMenu = "matrix"
			}
		}
		mOpen := a.topMenu == "matrix"
		ui.PopoverBase(c, mBtn, &mOpen, func(panel ui.Element) { a.matrixPanel(c, panel, p) })
		if !mOpen && a.topMenu == "matrix" {
			a.topMenu = ""
		}

		// 最近配置（下拉面板）
		a.loadRecents()
		rBtn := a.tbNavBtn(c, r, "tb-recent", "最近配置", a.topMenu == "recent", true)
		if rBtn.Clicked() {
			if a.topMenu == "recent" {
				a.topMenu = ""
			} else {
				a.topMenu = "recent"
			}
		}
		rOpen := a.topMenu == "recent"
		ui.PopoverBase(c, rBtn, &rOpen, func(panel ui.Element) { a.recentPanel(c, panel, p) })
		if !rOpen && a.topMenu == "recent" {
			a.topMenu = ""
		}

		// 标签页
		if len(a.tabs) == 0 {
			ui.Box(c).Grow(1)
		} else {
			a.tbDivider(c, r)
			ui.Row(c.Key("tb-tabs")).Grow(1).AlignItems(ui.Center).Gap(3).Children(func() {
				for i := 0; i < len(a.tabs) && i < 7; i++ {
					i := i
					tab := a.tabs[i]
					active := a.tabIdx == i && a.topMenu == ""
					row := ui.Row(c.Key("tb-tab-"+fmt.Sprint(i))).Height(28).Radius(5).AlignItems(ui.Center).Padding(0, 3, 0, 0).Shrink(0)
					row.Background(ui.Transparent)
					if active {
						row.Background(r.TabOn)
					}
					row.Children(func() {
						main := ui.ButtonBase(c.Key("tab-"+fmt.Sprint(i))).Height(28).Padding(0, 8).Radius(5).AlignItems(ui.Center).Gap(6).Background(ui.Transparent)
						main.Children(func() {
							codeCol := r.Ink3
							titleCol := r.Ink2
							if active {
								codeCol = r.Accent
								titleCol = r.TabOnInk
							}
							ui.Text(c, a.toolCodeOf(tab.ToolID)).FontSize(8.5).Font(mono).FontWeight(700).TextColor(codeCol).SingleLine()
							ui.Text(c, tab.Title).FontSize(11.5).FontWeight(600).TextColor(titleCol).SingleLine()
						})
						if main.Clicked() {
							a.activateTab(i)
						}
						closeB := ui.ButtonBase(c.Key("tab-close-" + fmt.Sprint(i))).Width(18).Height(18).Radius(4).
							AlignItems(ui.Center).Justify(ui.Center).Background(ui.Transparent).Tooltip("关闭标签页")
						if closeB.Hovered() {
							closeB.Background(r.HoverBG)
						}
						closeB.Children(func() {
							cc := r.Ink3
							if active {
								cc = r.Ink2
							}
							ui.Text(c, "×").FontSize(11).Font(mono).TextColor(cc).SingleLine()
						})
						if closeB.Clicked() {
							a.closeTab(i)
						}
					})
				}
				ui.Box(c).Grow(1)
			})
		}

		// 设置
		setBtn := ui.ButtonBase(c.Key("tb-settings")).Height(28).Padding(0, 9).Radius(5).AlignItems(ui.Center).Gap(5).Shrink(0).Background(ui.Transparent)
		if a.showSettings {
			setBtn.Background(r.ActiveBG)
		} else if setBtn.Hovered() {
			setBtn.Background(r.HoverBG)
		}
		setBtn.Children(func() {
			col := r.Ink2
			if a.showSettings {
				col = r.Accent
			}
			ui.Icon(c, iconSliders).FontSize(11).TextColor(col).Shrink(0)
			ui.Text(c, "设置").FontSize(12).FontWeight(500).TextColor(col).SingleLine()
		})
		if setBtn.Clicked() {
			a.openSettingsPage()
		}
	})
}

// matrixPanel 「工具矩阵」下拉：按分组列出全部工具，点击打开（已有普通标签页则切回）。
func (a *App) matrixPanel(c *ui.Context, panel ui.Element, p appPalette) {
	o := opsPaletteFor(p.Dark)
	mono := o.Mono
	panel.Width(688).Background(o.Card).Border(1, o.Line2).Radius(8).Padding(12, 14).Shadow(0, 8, 24, 0, ui.RGBA(0, 0, 0, 0.28))
	panel.Children(func() {
		ui.Column(c.Key("mx-col")).Gap(9).Children(func() {
			ui.Row(c.Key("mx-hd")).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, "全部工具").FontSize(12.5).FontWeight(700).TextColor(o.Ink).SingleLine()
				ui.Text(c, "点击打开；已打开的工具会切回它的标签页").FontSize(10.5).TextColor(o.Ink3).SingleLine()
				ui.Box(c).Grow(1)
				ui.Text(c, fmt.Sprintf("共 %d 个", len(matrixVisible(a.reg.All())))).FontSize(10).Font(mono).TextColor(o.Ink3).SingleLine()
			})
			groups := []struct{ id, code string }{
				{tool.GroupParse, "01"}, {tool.GroupMock, "02"}, {tool.GroupPlugins, "03"},
			}
			for _, g := range groups {
				tools := matrixVisible(a.reg.ByGroup(g.id))
				ui.Row(c.Key("mx-g-" + g.id)).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, g.code).FontSize(9.5).Font(mono).FontWeight(700).TextColor(o.Accent).SingleLine()
					ui.Text(c, railGroupCode(g.id)).FontSize(9.5).Font(mono).TextColor(o.Ink3).SingleLine()
					ui.Text(c, groupTitle(g.id)).FontSize(11).TextColor(o.Ink2).SingleLine()
					ui.Box(c).Grow(1).Height(1).Background(o.Line)
				})
				if len(tools) == 0 && g.id == tool.GroupPlugins {
					ui.Text(c, "暂无已启用插件 · 在「设置」的插件管理中安装").FontSize(11).TextColor(o.Ink3).Padding(2, 4)
					continue
				}
				ui.Row(c.Key("mx-row-" + g.id)).Wrap().Gap(6).Children(func() {
					for _, tl := range tools {
						tl := tl
						d := tl.Descriptor()
						b := ui.ButtonBase(c.Key("mx-"+d.ID)).Width(212).Height(46).Radius(5).AlignItems(ui.Center).Gap(8).
							Padding(0, 8).Background(o.Plate).Border(1, o.Line)
						if b.Hovered() {
							b.BorderColor(o.Accent)
							b.Background(o.Plate2)
						}
						b.Children(func() {
							chip := ui.Box(c).Width(26).Height(22).Radius(4).Background(o.Plate2).Border(1, o.Line2).
								AlignItems(ui.Center).Justify(ui.Center).Shrink(0)
							chip.Children(func() {
								ui.Text(c, railCode(d.Icon)).FontSize(9).Font(mono).FontWeight(700).TextColor(o.Ink).SingleLine()
							})
							ui.Column(c).Grow(1).Gap(1).Children(func() {
								ui.Text(c, d.Name).FontSize(12).FontWeight(600).TextColor(o.Ink).SingleLine()
								ui.Text(c, toolBlurb(d)).FontSize(9.5).TextColor(o.Ink3).SingleLine()
							})
						})
						if b.Clicked() {
							a.topMenu = ""
							a.openToolTab(d.ID)
						}
					}
				})
			}
		})
	})
}

// recentPanel 「最近配置」下拉：跨工具的最近使用 / 常用配置列表；主区点击一键返回，↗ 在新标签页打开。
func (a *App) recentPanel(c *ui.Context, panel ui.Element, p appPalette) {
	o := opsPaletteFor(p.Dark)
	mono := o.Mono
	cfgs := a.recentConfigs()
	if len(cfgs) > 10 {
		cfgs = cfgs[:10]
	}
	panel.Width(440).Background(o.Card).Border(1, o.Line2).Radius(8).Padding(12, 14).Shadow(0, 8, 24, 0, ui.RGBA(0, 0, 0, 0.28))
	panel.Children(func() {
		ui.Column(c.Key("rp-col")).Gap(6).Children(func() {
			ui.Row(c.Key("rp-hd")).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, "最近常用配置").FontSize(12.5).FontWeight(700).TextColor(o.Ink).SingleLine()
				ui.Text(c, "一点即回；↗ 在新标签页打开").FontSize(10.5).TextColor(o.Ink3).SingleLine()
			})
			if len(cfgs) == 0 {
				ui.Text(c, "还没有保存过配置档：在工具里保存配置档后会自动出现在这里。").FontSize(11.5).TextColor(o.Ink3).Padding(4, 0)
				return
			}
			for i, rc := range cfgs {
				i, rc := i, rc
				ui.Row(c.Key("rp-row-"+fmt.Sprint(i))).FillWidth().Height(46).AlignItems(ui.Center).Gap(2).Radius(5).Padding(0, 2, 0, 4).Children(func() {
					main := ui.ButtonBase(c.Key("rp-open-"+fmt.Sprint(i))).Grow(1).FillHeight().AlignItems(ui.Center).Gap(9).
						Padding(0, 4).Background(ui.Transparent).Radius(5)
					if main.Hovered() {
						main.Background(o.Plate2)
					}
					main.Children(func() {
						chip := ui.Box(c).Width(28).Height(22).Radius(4).Background(o.Plate2).Border(1, o.Line2).
							AlignItems(ui.Center).Justify(ui.Center).Shrink(0)
						chip.Children(func() {
							ui.Text(c, a.toolCodeOf(rc.ToolID)).FontSize(9).Font(mono).FontWeight(700).TextColor(o.Ink2).SingleLine()
						})
						ui.Column(c).Grow(1).Gap(1).Children(func() {
							ui.Text(c, rc.Title).FontSize(12).FontWeight(600).TextColor(o.Ink).SingleLine()
							sub := rc.ToolName
							if rc.Sub != "" {
								sub += " · " + truncateRunes(rc.Sub, 30)
							}
							ui.Text(c, sub).FontSize(10).TextColor(o.Ink3).SingleLine()
						})
					})
					if main.Clicked() {
						a.openConfig(rc.ToolID, rc.Profile, rc.Title, false)
					}
					nb := ui.ButtonBase(c.Key("rp-newtab-"+fmt.Sprint(i))).Height(26).Padding(0, 8).Radius(5).AlignItems(ui.Center).
						Justify(ui.Center).Background(ui.Transparent).Tooltip("在新标签页打开")
					if nb.Hovered() {
						nb.Background(o.AccentSoft)
					}
					nb.Children(func() {
						ui.Text(c, "↗ 新标签").FontSize(10).Font(mono).TextColor(o.Accent).SingleLine()
					})
					if nb.Clicked() {
						a.openConfig(rc.ToolID, rc.Profile, rc.Title, true)
					}
				})
			}
		})
	})
}

// ---------- 首页 ----------

// homePage 首页（F · 精密仪器）：工具矩阵 + 最近配置（常用配置）+ 全部工具。
func (a *App) homePage(c *ui.Context, p appPalette) {
	o := opsPaletteFor(p.Dark)
	sendApplyTheme(c, o)
	mono := o.Mono
	a.loadRecents()
	cfgs := a.recentConfigs()
	saved := a.savedConfigs()
	all := matrixVisible(a.reg.All())
	usedCount := 0
	for _, rc := range cfgs {
		if rc.UsedAt > 0 {
			usedCount++
		}
	}

	ui.Column(c.Key("home")).Grow(1).FillWidth().FillHeight().Background(o.BG).Children(func() {
		ui.Scroll(c.Key("home-scroll")).Grow(1).FillWidth().Children(func() {
			ui.Column(c.Key("home-in")).FillWidth().Padding(20, 26).Gap(14).Children(func() {
				// ---------- Hero ----------
				ui.Row(c.Key("home-hero")).FillWidth().AlignItems(ui.Center).Gap(14).Background(o.Plate).Border(1, o.Line).
					Radius(6).Padding(12, 16).Children(func() {
					ui.Box(c.Key("home-logo")).Size(42, 42).Radius(8).Background(o.Bezel).AlignItems(ui.Center).Justify(ui.Center).Shrink(0).
						Children(func() { brandImage(c, true).Size(25, 25) })
					ui.Column(c).Gap(3).Grow(1).Children(func() {
						ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
							ui.Text(c, "IT 运维工具箱").FontSize(18).FontWeight(700).TextColor(o.Ink).SingleLine()
							ui.Text(c, "HOME · FIELD INSTRUMENT").FontSize(9.5).Font(mono).TextColor(o.Ink3).SingleLine()
						})
						ui.Text(c, "本地优先 · 原样字节默认 · 结果可复现：从「最近配置」一键回到上次的配置档，或在下方工具矩阵里选一个工具。").
							FontSize(11.5).TextColor(o.Ink2).SingleLine()
					})
					a.homeStat(c, o, "TOOLS", fmt.Sprint(len(all)))
					a.homeStat(c, o, "SAVED", fmt.Sprint(len(saved)))
					a.homeStat(c, o, "RECENT", fmt.Sprint(usedCount))
				})

				// ---------- 最近配置 / 常用配置 ----------
				a.homeRecentSection(c, o, cfgs)

				// ---------- 工具矩阵 ----------
				a.homeMatrixSection(c, o, all)
			})
		})
	})
}

// homeStat Hero 右侧的黑底读数（等宽数字）。
func (a *App) homeStat(c *ui.Context, o opsPalette, label, value string) {
	ui.Box(c.Key("home-stat-"+label)).Background(o.Bezel).Radius(5).Padding(5, 12).AlignItems(ui.Center).Gap(1).Shrink(0).Children(func() {
		ui.Text(c, value).FontSize(15).FontWeight(700).Font(o.Mono).TextColor(o.BezelInk).SingleLine()
		ui.Text(c, label).FontSize(8).Font(o.Mono).TextColor(o.BezelDim).SingleLine()
	})
}

func (a *App) homeRecentSection(c *ui.Context, o opsPalette, cfgs []recentConfig) {
	usedCount := 0
	for _, r := range cfgs {
		if r.UsedAt > 0 {
			usedCount++
		}
	}
	ui.Column(c.Key("home-recent")).FillWidth().Gap(8).Children(func() {
		ui.Row(c.Key("home-recent-hd")).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "最近配置").FontSize(13).FontWeight(700).TextColor(o.Ink).SingleLine()
			ui.Text(c, "常用配置 · 点卡片一键返回；点 ↗ 在新标签页打开").FontSize(11).TextColor(o.Ink3).SingleLine()
			ui.Box(c).Grow(1)
			ui.Text(c, fmt.Sprintf("最近使用 %d · 已保存 %d", usedCount, len(cfgs))).FontSize(10.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()
		})
		if len(cfgs) == 0 {
			ui.Row(c.Key("home-recent-empty")).FillWidth().AlignItems(ui.Center).Gap(10).Padding(12, 16).
				Background(o.Plate).Border(1, o.Line).Radius(6).Children(func() {
				ui.Text(c, "还没有保存过配置档：在工具里保存配置档后，会自动出现在这里，之后可一键返回。").
					FontSize(11.5).TextColor(o.Ink2).SingleLine().Grow(1)
				if opsBtn(c, o, "home-go-matrix", "打开工具矩阵", opsBtnCard, true, false).Clicked() {
					a.topMenu = "matrix"
				}
			})
			return
		}
		ui.Row(c.Key("home-recent-grid")).FillWidth().Wrap().Gap(10).Children(func() {
			for i, rc := range cfgs {
				if i >= 8 {
					break
				}
				a.homeRecentCard(c, o, i, rc)
			}
		})
	})
}

// homeRecentCard 最近配置卡片：主区一点即回（复用已有标签页），↗ 在新标签页打开。
func (a *App) homeRecentCard(c *ui.Context, o opsPalette, i int, rc recentConfig) {
	mono := o.Mono
	card := ui.Row(c.Key("rc-card-"+fmt.Sprint(i))).Width(336).Height(60).Background(o.Card).Border(1, o.Line).Radius(6).
		AlignItems(ui.Center).Padding(0, 5, 0, 8)
	if card.Hovered() {
		card.BorderColor(o.Line2)
	}
	card.Children(func() {
		main := ui.ButtonBase(c.Key("rc-open-"+fmt.Sprint(i))).Grow(1).FillHeight().AlignItems(ui.Center).Gap(10).
			Padding(0, 4).Background(ui.Transparent).Radius(5).Tooltip("一键返回该配置")
		if main.Hovered() {
			main.Background(o.Plate2)
		}
		main.Children(func() {
			chip := ui.Box(c).Width(30).Height(24).Radius(4).Background(o.Plate2).Border(1, o.Line2).
				AlignItems(ui.Center).Justify(ui.Center).Shrink(0)
			chip.Children(func() {
				ui.Text(c, a.toolCodeOf(rc.ToolID)).FontSize(9.5).Font(mono).FontWeight(700).TextColor(o.Ink2).SingleLine()
			})
			ui.Column(c).Grow(1).Gap(2).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, rc.Title).FontSize(12.5).FontWeight(650).TextColor(o.Ink).SingleLine()
					if rc.UsedAt > 0 {
						ui.Text(c, "最近").FontSize(8.5).Font(mono).FontWeight(700).TextColor(o.Accent).SingleLine()
					}
				})
				sub := rc.ToolName
				if rc.Sub != "" {
					sub += " · " + truncateRunes(rc.Sub, 24)
				}
				if rc.UsedAt == 0 {
					sub += " · 常用"
				}
				ui.Text(c, sub).FontSize(10.5).TextColor(o.Ink3).SingleLine()
			})
		})
		if main.Clicked() {
			a.openConfig(rc.ToolID, rc.Profile, rc.Title, false)
		}
		nb := ui.ButtonBase(c.Key("rc-newtab-" + fmt.Sprint(i))).Width(26).Height(26).Radius(5).AlignItems(ui.Center).
			Justify(ui.Center).Background(ui.Transparent).Tooltip("在新标签页打开")
		if nb.Hovered() {
			nb.Background(o.AccentSoft)
		}
		nb.Children(func() {
			ui.Text(c, "↗").FontSize(12).Font(mono).TextColor(o.Ink2).SingleLine()
		})
		if nb.Clicked() {
			a.openConfig(rc.ToolID, rc.Profile, rc.Title, true)
		}
	})
}

// homeMatrixSection 首页「工具矩阵」：按分组铺开全部工具卡片，点击在新标签页打开。
func (a *App) homeMatrixSection(c *ui.Context, o opsPalette, all []tool.Tool) {
	mono := o.Mono
	ui.Column(c.Key("home-matrix")).FillWidth().Gap(8).Children(func() {
		ui.Row(c.Key("home-matrix-hd")).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "工具矩阵").FontSize(13).FontWeight(700).TextColor(o.Ink).SingleLine()
			ui.Text(c, "全部工具 · 点击在新标签页打开").FontSize(11).TextColor(o.Ink3).SingleLine()
			ui.Box(c).Grow(1)
			ui.Text(c, fmt.Sprintf("共 %d 个", len(all))).FontSize(10.5).Font(mono).TextColor(o.Ink3).SingleLine()
		})
		groups := []struct{ id, code string }{
			{tool.GroupParse, "01"}, {tool.GroupMock, "02"}, {tool.GroupPlugins, "03"},
		}
		for _, g := range groups {
			tools := matrixVisible(a.reg.ByGroup(g.id))
			ui.Row(c.Key("hm-g-" + g.id)).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, g.code).FontSize(9.5).Font(mono).FontWeight(700).TextColor(o.Accent).SingleLine()
				ui.Text(c, railGroupCode(g.id)).FontSize(9.5).Font(mono).TextColor(o.Ink3).SingleLine()
				ui.Text(c, groupTitle(g.id)).FontSize(11).TextColor(o.Ink2).SingleLine()
				ui.Box(c).Grow(1).Height(1).Background(o.Line)
			})
			if len(tools) == 0 && g.id == tool.GroupPlugins {
				b := ui.ButtonBase(c.Key("hm-plugins-empty")).FillWidth().Height(56).Radius(6).AlignItems(ui.Center).Gap(8).
					Padding(0, 14).Background(o.Plate).Border(1, o.Line)
				if b.Hovered() {
					b.BorderColor(o.Line2)
				}
				b.Children(func() {
					ui.Text(c, "暂无已启用插件").FontSize(11.5).FontWeight(600).TextColor(o.Ink2).SingleLine()
					ui.Text(c, "在「设置 › 插件管理」中安装并启用后，会出现在这里").FontSize(10.5).TextColor(o.Ink3).SingleLine()
				})
				if b.Clicked() {
					a.openSettingsPage()
				}
				continue
			}
			ui.Row(c.Key("hm-row-" + g.id)).FillWidth().Wrap().Gap(10).Children(func() {
				for _, tl := range tools {
					tl := tl
					a.homeToolTile(c, o, tl)
				}
			})
		}
	})
}

// homeToolTile 工具矩阵卡片：代码片 + 工具名 + 一句话说明，点击在新标签页打开。
func (a *App) homeToolTile(c *ui.Context, o opsPalette, tl tool.Tool) {
	mono := o.Mono
	d := tl.Descriptor()
	b := ui.ButtonBase(c.Key("tile-"+d.ID)).Width(318).Height(62).Background(o.Card).Border(1, o.Line).Radius(6).
		AlignItems(ui.Center).Gap(11).Padding(0, 12)
	if b.Hovered() {
		b.BorderColor(o.Accent)
		b.Background(o.Plate)
	}
	b.Children(func() {
		chip := ui.Box(c).Width(32).Height(32).Radius(6).Background(o.Plate2).Border(1, o.Line2).
			AlignItems(ui.Center).Justify(ui.Center).Shrink(0)
		chip.Children(func() {
			ui.Text(c, railCode(d.Icon)).FontSize(10.5).Font(mono).FontWeight(700).TextColor(o.Ink).SingleLine()
		})
		ui.Column(c).Grow(1).Gap(2).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, d.Name).FontSize(12.5).FontWeight(650).TextColor(o.Ink).SingleLine()
				if d.Kind == "plugin" {
					ui.Text(c, "PLUGIN").FontSize(8).Font(mono).TextColor(o.Ink3).SingleLine()
				}
			})
			ui.Text(c, toolBlurb(d)).FontSize(10.5).TextColor(o.Ink3).SingleLine()
		})
		ui.Text(c, "→").FontSize(12).Font(mono).TextColor(o.Ink3).SingleLine()
	})
	if b.Clicked() {
		a.openToolTab(d.ID)
	}
}

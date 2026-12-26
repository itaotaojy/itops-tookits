package ui

import (
	"context"
	"fmt"

	"github.com/egoist/mygo/ui"

	"it-ops-tookits/internal/tool"
)

// toolState 是某个工具在界面上的持久状态（主线程独占，跨帧保留）。
// 注意（规约 R4）：ListState 等跨帧控件状态必须是这里的字段，绝不能是 view 函数的局部变量。
type toolState struct {
	id     string
	pageID string

	// pages 是 Descriptor 的页面→视图索引（事件路由用）。
	pages map[string][]tool.ViewSpec

	forms  map[string]*formState
	tables map[string]*tableState
	logs   map[string]*logState
	trees  map[string]*treeState

	status                     string
	progressCur, progressTotal int

	running        map[string]context.CancelFunc // actionID -> cancel
	lastLongAction string

	// 动作 → 按钮高亮反馈（替代底部浮动提示）：记录每个运行中动作的发起行（列表行内动作）与 Toast 结果。
	launches   map[string]*actLaunch // actionID → 高亮线索（startAction 登记，Done 时消费）
	pendingRow string                // runProfileAction 发起行内动作前暂存的行 ID，由 startAction 取走

	// 列表 ↔ 详情两态（profiles 型工具）：
	// list = 配置档/批次卡片列表；detail = 表单编辑态。
	mode        string
	detailID    string
	listFilter  string
	listEntries []tool.ProfileEntry
	listLoaded  bool
	listVersion int
	listErr     string
	listList    ui.ListState

	// send 是 Syslog 发送「F 仪器台」页面的专属跨帧状态（仅 syslog-send 使用）。
	send *sendUIState
	// recv 是 Syslog 接收「F 仪器台」页面的专属跨帧状态（仅 syslog-recv 使用）。
	recv *recvUIState
	// mib 是 MIB 解析「F 仪器台」页面的专属跨帧状态（仅 mib-parse 使用）。
	mib *mibUIState
}

// actLaunch 是一次已启动动作的高亮线索：发起行 ID（空 = 非行内）与工具通过 Toast 报告的业务结果。
type actLaunch struct {
	rowID    string
	toastOK  bool
	toastSet bool
}

// formState 表单当前值：文本类字段用 text，布尔字段用 flag。
// collapse 记录折叠区展开状态（key 由字段/分组派生），preset 记录模板示例下拉的临时选择。
type formState struct {
	text     map[string]string
	flag     map[string]bool
	collapse map[string]bool
	preset   map[string]string
	// toolID 记录表单所属工具：字段内联动作按钮要按「工具 + 动作」查按钮高亮态。
	toolID string
	// pendingAction 记录字段内联按钮在本帧被点击的 ActionID，由表单渲染结束后统一启动。
	pendingAction string
}

// params 收集表单当前值为动作参数（int 字段保持字符串，由工具自行解析；bool 为 bool）。
func (fs *formState) params() map[string]any {
	out := map[string]any{}
	for k, v := range fs.text {
		out[k] = v
	}
	for k, v := range fs.flag {
		out[k] = v
	}
	return out
}

// stateFor 取得（必要时创建）工具的界面状态。
func (a *App) stateFor(t tool.Tool) *toolState {
	d := t.Descriptor()
	if ts, ok := a.toolStates[d.ID]; ok {
		return ts
	}
	ts := newToolState(t)
	a.toolStates[d.ID] = ts
	return ts
}

func newToolState(t tool.Tool) *toolState {
	d := t.Descriptor()
	ts := &toolState{
		id:      d.ID,
		pages:   map[string][]tool.ViewSpec{},
		forms:   map[string]*formState{},
		tables:  map[string]*tableState{},
		logs:    map[string]*logState{},
		trees:   map[string]*treeState{},
		running: map[string]context.CancelFunc{},
		status:  "就绪",
		mode:    "list",
	}
	if len(d.Pages) > 0 {
		ts.pageID = d.Pages[0].ID
	}
	for _, pg := range d.Pages {
		ts.pages[pg.ID] = pg.Views
		for _, v := range pg.Views {
			switch v.Kind {
			case tool.ViewForm:
				fs := &formState{text: map[string]string{}, flag: map[string]bool{}, collapse: map[string]bool{}, preset: map[string]string{}, toolID: d.ID}
				if v.Form != nil {
					for _, f := range v.Form.Fields {
						if f.Kind == "bool" {
							fs.flag[f.Key] = f.Default == "true" || f.Default == "1"
						} else {
							fs.text[f.Key] = f.Default
						}
					}
				}
				ts.forms[v.ID] = fs
			case tool.ViewTable:
				ps := 50
				if v.Table != nil && v.Table.PageSize > 0 {
					ps = v.Table.PageSize
				}
				ts.tables[v.ID] = &tableState{page: 1, size: ps, selected: -1}
			case tool.ViewLog:
				ls := &logState{}
				ls.list.FollowEnd = true
				ts.logs[v.ID] = ls
			case tool.ViewTree:
				ts.trees[v.ID] = &treeState{spec: v.Tree, expand: map[string]bool{}, cache: map[string][]tool.TreeNode{}, dirty: true}
			}
		}
	}
	return ts
}

// pageFor 返回当前页（保证 pageID 在 Descriptor 中存在，否则回退首页）。
func (ts *toolState) pageFor(d tool.Descriptor) tool.Page {
	for _, pg := range d.Pages {
		if pg.ID == ts.pageID {
			return pg
		}
	}
	if len(d.Pages) > 0 {
		ts.pageID = d.Pages[0].ID
		return d.Pages[0]
	}
	return tool.Page{}
}

// viewsOfPage 返回指定页的视图清单（页不存在时回退到任意一页）。
func (ts *toolState) viewsOfPage(pageID string) []tool.ViewSpec {
	if vs, ok := ts.pages[pageID]; ok {
		return vs
	}
	for _, vs := range ts.pages {
		return vs
	}
	return nil
}

// findProfilesView 返回页内的列表卡片视图（profiles 型工具），没有返回 nil。
func findProfilesView(views []tool.ViewSpec) *tool.ViewSpec {
	for i := range views {
		if views[i].Kind == tool.ViewProfiles {
			return &views[i]
		}
	}
	return nil
}

// findViewById 按视图 ID 查找。
func findViewById(views []tool.ViewSpec, id string) *tool.ViewSpec {
	for i := range views {
		if views[i].ID == id {
			return &views[i]
		}
	}
	return nil
}

// firstLogView / firstTableView 找到某页第一个日志/表格视图的 ID（事件路由用）。
func (ts *toolState) firstLogView(pageID string) string {
	for _, v := range ts.viewsOfPage(pageID) {
		if v.Kind == tool.ViewLog {
			return v.ID
		}
	}
	return ""
}

func (ts *toolState) firstTableView(pageID string) string {
	for _, v := range ts.viewsOfPage(pageID) {
		if v.Kind == tool.ViewTable {
			return v.ID
		}
	}
	return ""
}

// ---------- 工具页渲染 ----------

func findAction(actions []tool.Action, id string) *tool.Action {
	for i := range actions {
		if actions[i].ID == id {
			return &actions[i]
		}
	}
	return nil
}

// toolPage 渲染一个工具的全部界面：标题行（图标/名称/状态/进度）+ 页签 + 当前页的视图。
func (a *App) toolPage(c *ui.Context, t tool.Tool, p appPalette) {
	d := t.Descriptor()
	ts := a.stateFor(t)
	// 刷新页面→视图索引（插件注册后 Descriptor 可能变化）
	ts.pages = map[string][]tool.ViewSpec{}
	for _, pg := range d.Pages {
		ts.pages[pg.ID] = pg.Views
	}
	page := ts.pageFor(d)

	// 标题行
	ui.Row(c.Key("toolhead")).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
		ui.Icon(c, toolIcon(d.Icon)).FontSize(20).Shrink(0)
		ui.Text(c, d.Name).FontSize(20).Bold()
		if d.Kind == "plugin" {
			ui.Box(c).Padding(2, 8).Radius(999).Background(p.AccentSoft).Children(func() {
				ui.Text(c, "插件").FontSize(10.5).TextColor(p.Accent)
			})
		}
		ui.Box(c).Grow(1)
		// 运行进度
		if ts.progressTotal > 0 {
			frac := float64(ts.progressCur) / float64(ts.progressTotal)
			if frac > 1 {
				frac = 1
			}
			ui.Text(c, fmt.Sprintf("%d / %d", ts.progressCur, ts.progressTotal)).FontSize(12).TextColor(p.TextMuted)
			ui.Box(c).Width(160).Children(func() {
				ui.Progress(c, frac).FillWidth()
			})
		}
		if ts.status != "" {
			ui.Box(c).Padding(3, 10).Radius(999).Background(p.SurfaceAlt).Border(1, p.Border).Children(func() {
				ui.Text(c, ts.status).FontSize(11.5).TextColor(p.TextMuted).SingleLine()
			})
		}
	})

	// 页签（多页时）
	if len(d.Pages) > 1 {
		ui.Row(c.Key("pagetabs")).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			for _, pg := range d.Pages {
				pg := pg
				active := pg.ID == ts.pageID
				btn := ui.ButtonBase(c.Key("ptab-"+pg.ID)).Padding(5, 12).Radius(8).Label(pg.Title)
				if active {
					btn.Background(p.AccentSoft).TextColor(p.Accent)
				} else if btn.Hovered() {
					btn.Background(p.ControlHover)
				}
				btn.Children(func() {
					ui.Text(c, pg.Title).FontSize(13).FontWeight(500).SingleLine()
				})
				if btn.Clicked() {
					ts.pageID = pg.ID
					ts.mode = "list"
					ts.detailID = ""
				}
			}
		})
	}

	// 视图容器：profiles 型工具按「列表 ↔ 详情」两态分流；其余按顺序渲染。
	profView := findProfilesView(page.Views)
	switch {
	case profView != nil && ts.mode == "detail":
		a.renderDetailBody(c, t, ts, page, d, p)
	case profView != nil:
		a.renderProfiles(c, t, ts, profView, p)
		if lv := firstViewOfKind(page.Views, tool.ViewLog); lv != nil {
			a.renderLog(c, ts, *lv, p, 170)
		}
	default:
		a.renderOrderedViews(c, t, ts, page, d, p)
	}
}

// renderOrderedViews 按 Descriptor 顺序渲染页内全部视图（表格/树占满剩余，日志有表格时固定高度）。
func (a *App) renderOrderedViews(c *ui.Context, t tool.Tool, ts *toolState, page tool.Page, d tool.Descriptor, p appPalette) {
	hasTable := false
	for _, v := range page.Views {
		if v.Kind == tool.ViewTable || v.Kind == tool.ViewTree {
			hasTable = true
		}
	}
	ui.Column(c.Key("toolbody-" + page.ID)).Grow(1).FillWidth().Gap(12).Children(func() {
		for i := range page.Views {
			v := page.Views[i]
			switch v.Kind {
			case tool.ViewForm:
				a.renderForm(c, t, ts, v, d, p)
			case tool.ViewTable:
				a.renderTable(c, ts, v, p)
			case tool.ViewLog:
				h := float32(0) // 0 = grow
				if hasTable {
					h = 170
				}
				a.renderLog(c, ts, v, p, h)
			case tool.ViewTree:
				a.renderTree(c, ts, v, p)
			}
		}
	})
}

// firstViewOfKind 返回页内指定类型的第一个视图。
func firstViewOfKind(views []tool.ViewSpec, kind string) *tool.ViewSpec {
	for i := range views {
		if views[i].Kind == kind {
			return &views[i]
		}
	}
	return nil
}

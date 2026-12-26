// Package ui 是 IT Ops Toolkit 的界面外壳与通用工具容器（toolhost）。
//
// 线程模型（规约 R1）：App 状态仅 MyGo 主线程读写；后台 goroutine 只向 App.evtCh 发 events.UiEvent，
// 事件泵 goroutine 收到后经 post() 投递到主线程队列，view() 每帧开头 drain() 统一应用。
package ui

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"it-ops-tookits/internal/appinit"
	"it-ops-tookits/internal/events"
	"it-ops-tookits/internal/plugin"
	"it-ops-tookits/internal/tool"
)

// App 是应用的全部持久状态（主线程独占，除 mu/queue/svc 外）。
type App struct {
	core *appinit.Core
	reg  *tool.Registry
	pl   *plugin.Manager

	win *mygo.Window

	mu    sync.Mutex
	svc   ui.Services
	queue []func()
	evtCh chan events.UiEvent

	themePref string // system | light | dark

	activeTool   string // 当前工具 ID
	showSettings bool

	// 顶部导航 + 首页 + 标签页（替代旧左侧菜单栏）
	showHome bool     // 是否停在首页（最近配置 + 工具矩阵）
	topMenu  string   // 顶部下拉面板："" | "matrix"（工具矩阵）| "recent"（最近配置）
	tabs     []appTab // 打开的工具标签页（不含首页）
	tabIdx   int      // 当前激活的标签页索引；-1 = 首页 / 设置

	// 最近配置（跨工具聚合的配置档使用记录，持久化到 settings 表 ui.recent_configs）
	recent         []recentConfig
	recentLoaded   bool
	savedCfgs      []recentConfig
	savedCfgVer    int
	savedCfgLoaded bool

	toolStates map[string]*toolState
	// dataVersion 是数据刷新令牌：Refresh 事件/动作完成后递增，表格与树据此重载数据源。
	dataVersion int

	// flashes 是按钮原地高亮表（键 → 结果 + 时刻）：替代原先浮在底部的全局提示条（见 btnflash.go）。
	flashes map[string]btnFlash

	settings *settingsState
	plugins  *pluginsState

	// 软件运行日志预览（设置页「软件运行日志」卡片）
	appLogLoaded     bool
	appLogLines      []string
	appLogLastCopied string
	appLogCopied     string

	settingsScroll ui.ScrollState // 设置页外层滚动位置（测试可直接设置 Y 定位到日志卡片）

	// 版本信息
	Version string
}

// NewApp 创建应用（不启动窗口）。
func NewApp(core *appinit.Core, reg *tool.Registry, pl *plugin.Manager, version string) *App {
	a := &App{
		core:       core,
		reg:        reg,
		pl:         pl,
		evtCh:      make(chan events.UiEvent, 8192),
		themePref:  "system",
		showHome:   true,
		tabIdx:     -1,
		toolStates: map[string]*toolState{},
		settings:   &settingsState{},
		plugins:    newPluginsState(),
		Version:    version,
	}
	// 默认选中第一个工具
	if all := reg.All(); len(all) > 0 {
		a.activeTool = all[0].Descriptor().ID
	}
	go a.pump()
	return a
}

// Run 创建窗口并进入事件循环（阻塞）。
func (a *App) Run() error {
	mygo.App.SetName("IT Ops Toolkit")
	mygo.App.WhenReady(func() {
		a.win = mygo.NewWindow(mygo.WindowOptions{
			Title:     "IT Ops Toolkit",
			Width:     1400,
			Height:    900,
			MinWidth:  1240,
			MinHeight: 720,
			// 隐藏系统白色标题栏：顶部应用栏直接贴到窗口最上沿；系统窗口按钮（最小化/最大化/关闭）
			// 覆盖在顶栏右侧的 44px 带内，顶栏用 c.TitleBar() 留出让位并整条可拖动（DragWindow）。
			TitleBarStyle:   mygo.TitleBarHidden,
			TitleBarHeight:  44,
			BackgroundColor: "#1A1C20",
			Content:         ui.View(a.view),
		})
		// 深色顶栏上把窗口按钮画成浅色（Windows；macOS / Linux 跟随应用外观）。
		a.win.SetWindowButtonsTheme(mygo.ThemeDark)
	})
	return mygo.App.Run()
}

// ---------- 线程封送（R1） ----------

// post 把一个函数排到主线程队列并请求重绘。
func (a *App) post(fn func()) {
	a.mu.Lock()
	a.queue = append(a.queue, fn)
	sv := a.svc
	a.mu.Unlock()
	sv.Invalidate()
}

// later 在 d 之后把 fn 排到主线程队列并重绘：用于「短暂确认态」之类的定时恢复，
// 保证没有后续输入时界面也会自己回到常态（fn 只会在主线程执行，可安全改 UI 状态）。
func (a *App) later(d time.Duration, fn func()) {
	time.AfterFunc(d, func() { a.post(fn) })
}

// pump 事件泵：后台 goroutine，只负责把事件搬进主线程队列（不在本 goroutine 改状态）。
func (a *App) pump() {
	for ev := range a.evtCh {
		ev := ev
		a.post(func() { a.applyEvent(ev) })
	}
}

// drain 在每帧开头于主线程执行积压队列。
func (a *App) drain() {
	a.mu.Lock()
	q := a.queue
	a.queue = nil
	a.mu.Unlock()
	for _, fn := range q {
		fn()
	}
}

// ---------- 视图根 ----------

// view 是 MyGo 的每帧构建函数（主线程）。
func (a *App) view(c *ui.Context) {
	a.mu.Lock()
	a.svc = c.Services()
	a.mu.Unlock()
	a.drain()

	_, p := a.theme(c)

	ui.Column(c.Key("root")).Fill().Background(p.Canvas).Children(func() {
		// 顶部应用栏（全局）：首页 / 工具矩阵 / 最近配置 / 标签页 / 设置
		a.topbar(c, p)
		a.pruneTabs()

		if a.showSettings {
			ui.Column(c.Key("main")).Grow(1).FillHeight().Padding(22, 24).Gap(14).Children(func() {
				a.settingsPage(c, p)
			})
			return
		}
		if a.showHome {
			a.homePage(c, p)
			return
		}
		// Syslog 发送走「F · 精密仪器」整页（自带顶栏 / 工作台 / 日志条，无外层留白）。
		if a.activeTool == sendToolID && a.reg.Has(sendToolID) {
			if t := a.reg.Get(sendToolID); t != nil {
				a.sendInstrumentPage(c, t, p)
				return
			}
		}
		// Syslog 接收走同一套「F · 精密仪器」整页（与发送页同一视觉 / 布局 / 交互）。
		if a.activeTool == recvToolID && a.reg.Has(recvToolID) {
			if t := a.reg.Get(recvToolID); t != nil {
				a.recvInstrumentPage(c, t, p)
				return
			}
		}
		// MIB 解析走同一套「F · 精密仪器」整页（01 输入源与解析 / 02 结果工作台）。
		if a.activeTool == mibToolID && a.reg.Has(mibToolID) {
			if t := a.reg.Get(mibToolID); t != nil {
				a.mibInstrumentPage(c, t, p)
				return
			}
		}
		ui.Column(c.Key("main")).Grow(1).FillHeight().Padding(22, 24).Gap(14).Children(func() {
			if t := a.reg.Get(a.activeTool); t != nil {
				a.toolPage(c, t, p)
			} else {
				a.welcomePage(c, p)
			}
		})
	})
}

// welcomePage 没有任何工具时的空态。
func (a *App) welcomePage(c *ui.Context, p appPalette) {
	ui.Column(c.Key("welcome")).Fill().AlignItems(ui.Center).Justify(ui.Center).Gap(10).Children(func() {
		logo := ui.Box(c.Key("welcome-logo")).Size(52, 52).AlignItems(ui.Center).Justify(ui.Center)
		logo.Children(func() {
			brandImage(c, p.Dark).Size(40, 40)
		})
		ui.Text(c, "IT Ops Toolkit").FontSize(20).Bold()
		ui.Text(c, "请从顶部「工具矩阵」或首页选择一个工具").FontSize(13).TextColor(p.TextMuted)
	})
}

// ---------- 事件应用（主线程） ----------

func (a *App) applyEvent(ev events.UiEvent) {
	ts := a.toolStates[ev.ToolID]
	if ts == nil {
		return
	}
	switch ev.Kind {
	case events.KindPulse:
		// 逐条发送结果：记入「03 发送记录」（圆点 + 发送日志），由发送页渲染。
		if ts.send != nil {
			ts.send.appendPulse(ev)
		}
	case events.KindLog:
		ls := ts.logs[ev.ViewID]
		if ls == nil {
			return
		}
		ls.append(ev.Level, ev.Line)
	case events.KindProgress:
		ts.progressCur, ts.progressTotal = ev.Cur, ev.Total
	case events.KindTable:
		tb := ts.tables[ev.ViewID]
		if tb == nil {
			return
		}
		tb.setPushed(ev.Columns, ev.Rows)
	case events.KindToast:
		// 底部浮动提示已移除：Toast 不再渲染，只用来让触发它的按钮短暂高亮（成功绿 / 失败红）。
		if l := ts.launches[ev.Action]; l != nil {
			l.toastOK, l.toastSet = ev.OK, true
			a.flashBtn(actFlashKey(ev.ToolID, ev.Action, l.rowID), ev.OK)
		}
	case events.KindRefresh:
		a.dataVersion++
	case events.KindStatus:
		ts.status = ev.Msg
	case events.KindDone:
		if cancel, ok := ts.running[ev.Action]; ok {
			cancel()
			delete(ts.running, ev.Action)
		}
		// 动作结束 → 触发它的按钮短暂高亮（成功绿 / 失败红），代替原先的底部浮动提示。
		if l := ts.launches[ev.Action]; l != nil {
			ok := ev.OK
			if ok && l.toastSet && !l.toastOK {
				// 工具通过 Toast(false) 报告了业务失败（动作本身未返回 error）→ 仍按失败高亮。
				ok = false
			}
			delete(ts.launches, ev.Action)
			a.flashBtn(actFlashKey(ev.ToolID, ev.Action, l.rowID), ok)
		}
		// 发送动作结束：记下本轮用时（读数带「用时」用）。
		if ev.Action == "start" && ev.OK && ts.send != nil {
			ts.send.runEnd = time.Now()
		}
		if ev.Action == ts.lastLongAction && ts.lastLongAction != "" {
			ts.lastLongAction = ""
		}
		if len(ev.Params) > 0 {
			if t := a.reg.Get(ev.ToolID); t != nil {
				a.applyParamsToForms(ts, t, ev.Params)
			}
		}
		if ev.OK {
			a.dataVersion++
			// Syslog 发送：配置档保存 / 删除成功 → 同步当前表单对应的配置档名、已保存基线（清 dirty）、改名后的标签页 / 最近配置。
			if ts.send != nil && ts.id == sendToolID && (ev.Action == "save_profile" || ev.Action == "delete_profile") {
				a.onSendProfileChanged(ts, ev.Action)
			}
			// Syslog 接收：配置档保存 / 删除成功 → 同样的状态同步（基线 / 标签页 / 最近配置）。
			if ts.recv != nil && ts.id == recvToolID && (ev.Action == "save_profile" || ev.Action == "delete_profile") {
				a.onRecvProfileChanged(ts, ev.Action)
			}
			// Syslog 发送：「解析并填充」成功 → 页面内就地确认（按钮变「已填充 ✓」+ 状态条变绿），
			// 不弹全局 toast；到时自动恢复常态。
			if st := ts.send; st != nil && ts.id == sendToolID && ev.Action == "import_sample" {
				st.confirmFill()
				stamp := st.fillConfirm
				a.later(sendFillConfirmDur, func() {
					if st.fillConfirm.Equal(stamp) {
						st.fillConfirm = time.Time{}
					}
				})
			}
		} else if ev.Err != "" {
			ls := ts.logs[ts.firstLogView(ts.pageID)]
			if ls != nil {
				ls.append("error", "失败: "+ev.Err)
			}
		}
	}
}

// startAction 在后台 goroutine 启动一个工具动作，并登记可取消句柄。
func (a *App) startAction(ts *toolState, t tool.Tool, act *tool.Action, params map[string]any) {
	rowID := ts.pendingRow // 列表行内动作：发起行的 ID（非行内为空）
	ts.pendingRow = ""
	if ts.running[act.ID] != nil {
		// 同一动作正在运行：不弹提示，只把触发按钮闪红一下。
		a.flashBtn(actFlashKey(ts.id, act.ID, rowID), false)
		return
	}
	if ts.launches == nil {
		ts.launches = map[string]*actLaunch{}
	}
	ts.launches[act.ID] = &actLaunch{rowID: rowID}
	ctx, cancel := context.WithCancel(context.Background())
	ts.running[act.ID] = cancel
	if act.LongRunning {
		ts.lastLongAction = act.ID
	}
	pageID := act.PageID
	if pageID == "" {
		pageID = ts.pageID
	} else if pageID != ts.pageID {
		// 动作归属其他页签（如列表内「查看结果」→ 结果页）：自动切页签并复位到列表态。
		ts.pageID = pageID
		ts.mode = "list"
		ts.detailID = ""
	}
	sink := &appSink{
		ch:        a.evtCh,
		toolID:    ts.id,
		action:    act.ID,
		pageID:    pageID,
		logView:   ts.firstLogView(pageID),
		tableView: ts.firstTableView(pageID),
	}
	ts.status = "运行中: " + act.Label
	go func() {
		err := act.Run(ctx, params, sink)
		d := events.UiEvent{ToolID: ts.id, PageID: pageID, Kind: events.KindDone, Action: act.ID, OK: err == nil}
		if err != nil {
			d.Err = err.Error()
		}
		a.evtCh <- d
	}()
}

// appSink 是 tool.Sink 的实现：只把事件写入通道（不触碰 UI 状态）。
type appSink struct {
	ch        chan events.UiEvent
	toolID    string
	action    string // 触发本 sink 的动作 ID：随 Toast 事件上送，用于定位要闪亮 / 闪红的按钮
	pageID    string
	logView   string
	tableView string
}

func (s *appSink) Log(level, line string) {
	s.ch <- events.UiEvent{ToolID: s.toolID, PageID: s.pageID, ViewID: s.logView, Kind: events.KindLog, Level: level, Line: line}
}

func (s *appSink) Progress(cur, total int) {
	s.ch <- events.UiEvent{ToolID: s.toolID, PageID: s.pageID, Kind: events.KindProgress, Cur: cur, Total: total}
}

func (s *appSink) Table(columns []string, rows [][]string) {
	s.ch <- events.UiEvent{ToolID: s.toolID, PageID: s.pageID, ViewID: s.tableView, Kind: events.KindTable, Columns: columns, Rows: rows}
}

func (s *appSink) Toast(msg string, ok bool) {
	s.ch <- events.UiEvent{ToolID: s.toolID, Action: s.action, Kind: events.KindToast, Msg: msg, OK: ok}
}

// backfillParams 暂存动作结束后要回填表单的参数，由 KindDone 事件带出。
func (s *appSink) Backfill(params map[string]any) {
	if len(params) == 0 {
		return
	}
	s.ch <- events.UiEvent{ToolID: s.toolID, PageID: s.pageID, Kind: events.KindDone, Action: "backfill", Params: params}
}

func (s *appSink) Refresh() {
	s.ch <- events.UiEvent{ToolID: s.toolID, Kind: events.KindRefresh}
}

func (s *appSink) Status(text string) {
	s.ch <- events.UiEvent{ToolID: s.toolID, PageID: s.pageID, Kind: events.KindStatus, Msg: text}
}

// Pulse 实现 tool.PulseSink：把逐条发送结果（成功 / 失败 / 聚合批次）送到主线程。
func (s *appSink) Pulse(p tool.Pulse) {
	s.ch <- events.UiEvent{
		ToolID: s.toolID, PageID: s.pageID, Kind: events.KindPulse,
		Seq: p.Seq, OK: p.OK, Count: p.Count, Size: p.Size, Digest: p.Digest, Text: p.Text, Err: p.Err,
	}
}

// fmtErr 生成可读错误文本。
func fmtErr(format string, args ...any) string { return fmt.Sprintf(format, args...) }

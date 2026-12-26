package ui

import (
	"fmt"
	"strings"
	"time"

	"it-ops-tookits/internal/appinit"
	"it-ops-tookits/internal/builtin/mibparse"
	"it-ops-tookits/internal/model"
	"it-ops-tookits/internal/tool"
)

// 本文件是「MIB 解析 · F 精密仪器」整页的跨帧状态（主线程独占，规约 R1 / R4）。
// 页面布局 / 交互与 design/ui-redesign/MIB-Parse-F-Instrument.html 保持一致：
// 左栏 01 输入源与解析（源路径 / 离线开关 / 解析状态 / 当前任务读数），
// 右栏 02 结果工作台（OID 表格 / OID 树 Rocker + 节点详情折叠区 + 底部解析日志 / 文件明细 / 开始解析）。

const (
	mibToolID     = "mib-parse"
	mibPageSize   = 50
	mibHistArm    = 3 * time.Second         // 历史任务「删除」二次点击确认的有效期
	mibHintDur    = 3200 * time.Millisecond // 左栏就地提示的停留时长
	mibRunPoll    = 220 * time.Millisecond  // 解析运行期间的读数刷新间隔
	mibMatchLimit = 500                     // 树搜索命中最多收集条数
)

// mibUIState 是 MIB 解析整页的专属跨帧状态。
type mibUIState struct {
	// —— 左栏：输入源 ——
	source      string
	noHTTP      bool
	srcInited   bool
	srcNotice   string // 就地提示（空路径 / 运行中 / 已填入历史路径）
	srcNoticeAt time.Time
	srcNoticeOK bool // 提示语气：true = 绿色确认，false = 琥珀提醒

	// —— 顶栏 / 历史任务 ——
	tab         string // console（解析台）| history（历史任务）
	tasks       []model.ParseTask
	tasksTotal  int
	tasksLoaded bool
	tasksVer    int
	tasksErr    string
	taskSel     string // 顶栏「载入任务…」下拉的临时选中值
	recentSel   string // 左栏「最近」下拉的临时选中值
	histFilter  string
	deleteArmID int64
	deleteArmAt time.Time

	// —— 当前结果任务 ——
	curTaskID int64
	curTask   *model.ParseTask

	// —— 右栏：结果工作台 ——
	viewMode     string // table | tree
	search       string
	page         int
	rows         []model.OidEntry
	rowsTotal    int
	rowsKey      string
	rowsErr      string
	detailOpen   bool
	selectedOid  string
	treeSelected string
	treeMatchIdx int
	matchKey     string
	matchOids    []string
	expanded     map[string]bool
	smartAgg     bool
	treeScrollTo string

	// —— 弹层 ——
	modal      string // "" | logs | files | python
	logFilter  string // all | info | ok | error
	fileFilter string // all | success | error
	fileSel    int
	files      []model.ParseFile
	filesKey   string

	// —— 解析运行跟踪 ——
	runActive      bool
	runTaskID      int64
	runStart       time.Time
	runCurFile     string
	runSuccess     int
	runFailed      int
	runCheckedAt   time.Time
	runPollSeq     int
	runTickPending bool
	autoFollowRun  bool
	autoFollowID   int64

	// —— 导出 ——
	lastExportPath string
	exportPending  string
	exportLogMark  int

	// —— Python 环境缓存（右上角「Python 环境」状态灯 + 左栏读数）——
	pyKey    int
	pyLoaded bool
	pyPath   string
	pyErr    string
}

// mibState 取得（必要时创建）MIB 解析整页的状态。
func (a *App) mibState(ts *toolState) *mibUIState {
	if ts.mib == nil {
		ts.mib = &mibUIState{
			tab:        "console",
			viewMode:   "table",
			smartAgg:   true,
			logFilter:  "all",
			page:       1,
			expanded:   map[string]bool{},
			fileFilter: "all",
			noHTTP:     true,
		}
	}
	st := ts.mib
	if !st.srcInited {
		// 默认离线解析（--no-http）：不访问外网，与旧表单布尔默认值一致。
		st.noHTTP = true
		st.srcInited = true
	}
	if st.tab == "" {
		st.tab = "console"
	}
	if st.viewMode != "tree" {
		st.viewMode = "table"
	}
	if st.logFilter == "" {
		st.logFilter = "all"
	}
	if st.fileFilter == "" {
		st.fileFilter = "all"
	}
	if st.expanded == nil {
		st.expanded = map[string]bool{}
	}
	if st.page < 1 {
		st.page = 1
	}
	return st
}

// mibNotice 在左栏状态条就地给一句提示，到期自动恢复。
func (a *App) mibNotice(st *mibUIState, msg string, ok bool) {
	st.srcNotice = msg
	st.srcNoticeAt = time.Now()
	st.srcNoticeOK = ok
	stamp := st.srcNoticeAt
	a.later(mibHintDur, func() {
		if st.srcNoticeAt.Equal(stamp) {
			st.srcNotice = ""
		}
	})
}

// mibNoticeLive 返回当前仍有效的左栏提示。
func (st *mibUIState) mibNoticeLive(now time.Time) (string, bool, bool) {
	if st.srcNotice == "" || now.Sub(st.srcNoticeAt) >= mibHintDur {
		return "", false, false
	}
	return st.srcNotice, st.srcNoticeOK, true
}

// mibSrcMode 按源路径后缀判断是单个 MIB 文件还是目录。
func mibSrcMode(source string) string {
	clean := strings.ToLower(strings.TrimSpace(source))
	for _, ext := range []string{".mib", ".txt", ".my"} {
		if strings.HasSuffix(clean, ext) {
			return "file"
		}
	}
	return "dir"
}

// selectTask 切换当前结果任务并复位右栏视图状态（表格 / 搜索 / 页码 / 选中项 / 导出路径）。
func (st *mibUIState) selectTask(task *model.ParseTask) {
	if task == nil {
		st.curTaskID, st.curTask = 0, nil
	} else {
		st.curTaskID, st.curTask = task.ID, task
		if strings.TrimSpace(st.source) == "" {
			st.source = task.SourcePath
			st.noHTTP = task.NoHTTP
		}
	}
	st.viewMode = "table"
	st.search = ""
	st.page = 1
	st.selectedOid = ""
	st.treeSelected = ""
	st.treeMatchIdx = 0
	st.expanded = map[string]bool{}
	st.detailOpen = false
	st.treeScrollTo = ""
	st.rows = nil
	st.rowsTotal = 0
	st.rowsKey = "\x00"
	st.rowsErr = ""
	st.matchKey = "\x00"
	st.matchOids = nil
	st.lastExportPath = ""
	st.files = nil
	st.filesKey = "\x00"
	st.fileSel = 0
	st.fileFilter = "all"
}

// mibPrepare 在页面构建前刷新整页数据：运行跟踪 → 任务列表 → 自动跟随 → 导出结果落位。
func (a *App) mibPrepare(mt *mibparse.Tool, t tool.Tool, ts *toolState, st *mibUIState) {
	ts.pageID = "tasks" // 自定义整页固定归属 tasks 页（日志视图 task-log）
	a.mibSyncExport(t, ts, st)

	// 解析子进程已结束：刷新任务列表，并把当前结果切到刚完成的任务（保留已入库的部分结果）。
	if st.runActive && ts.running["parse"] == nil {
		st.runActive = false
		st.runCurFile = ""
		st.tasksLoaded = false
		st.tasksVer = -1
		if st.autoFollowRun && st.runTaskID != 0 {
			st.autoFollowID = st.runTaskID
		}
		st.autoFollowRun = false
	}
	if ts.running["parse"] != nil {
		a.mibSyncRunning(mt, ts, st)
	}

	a.mibEnsureTasks(mt, st)

	if st.autoFollowID != 0 {
		id := st.autoFollowID
		st.autoFollowID = 0
		if st.curTaskID != id {
			for i := range st.tasks {
				if st.tasks[i].ID == id {
					st.selectTask(&st.tasks[i])
					break
				}
			}
		} else {
			// 实时跟随的任务：解析完成后复位到表格视图并重新加载结果。
			st.viewMode = "table"
			st.rowsKey = "\x00"
			st.matchKey = "\x00"
			st.detailOpen = st.selectedOid != ""
		}
	}
}

// mibEnsureTasks 刷新任务列表缓存（随 dataVersion 失效）；当前任务被删或首次打开时自动选中最新任务。
func (a *App) mibEnsureTasks(mt *mibparse.Tool, st *mibUIState) {
	if st.tasksLoaded && st.tasksVer == a.dataVersion {
		return
	}
	tasks, total, err := mt.TaskList("", 1, 200)
	st.tasksLoaded = true
	st.tasksVer = a.dataVersion
	if err != nil {
		st.tasksErr = err.Error()
		return
	}
	st.tasks = tasks
	st.tasksTotal = total
	st.tasksErr = ""

	found := false
	for i := range st.tasks {
		if st.tasks[i].ID == st.curTaskID {
			st.curTask = &st.tasks[i]
			found = true
			break
		}
	}
	if !found {
		st.curTask = nil
		st.curTaskID = 0
		if len(st.tasks) > 0 {
			st.selectTask(&st.tasks[0])
		}
	} else if st.deleteArmID != 0 {
		if _, ok := st.taskByID(st.deleteArmID); !ok {
			st.deleteArmID = 0
		}
	}
}

// taskByID 在已加载任务缓存中查找任务。
func (st *mibUIState) taskByID(id int64) (*model.ParseTask, bool) {
	for i := range st.tasks {
		if st.tasks[i].ID == id {
			return &st.tasks[i], true
		}
	}
	return nil, false
}

// mibSyncRunning 在解析运行期间轮询最新任务 / 文件明细：已处理数、成功 / 失败数、当前解析文件。
// 不显示假百分比：文件总数由 Python 侧动态发现，界面只给「已处理 N 个文件」+ 不定长进度条。
func (a *App) mibSyncRunning(mt *mibparse.Tool, ts *toolState, st *mibUIState) {
	if !st.runActive {
		st.runActive = true
		st.runStart = time.Now()
		st.runCheckedAt = time.Time{}
		st.runTaskID = 0
		st.runCurFile = ""
		st.runSuccess, st.runFailed = 0, 0
	}
	now := time.Now()
	if st.runCheckedAt.IsZero() || now.Sub(st.runCheckedAt) >= mibRunPoll {
		st.runCheckedAt = now
		st.runPollSeq++
		if tasks, _, err := mt.TaskList("", 1, 1); err == nil && len(tasks) > 0 && tasks[0].Status == "running" {
			tk := tasks[0]
			if st.runTaskID != tk.ID {
				st.runTaskID = tk.ID
				if st.autoFollowRun {
					cp := tk
					st.selectTask(&cp)
				}
			}
			if files, err := mt.TaskFiles(tk.ID); err == nil {
				okN, errN, cur := 0, 0, ""
				for _, f := range files {
					switch f.Status {
					case "success":
						okN++
					case "error":
						errN++
					case "parsing":
						cur = f.FileName
					}
				}
				st.runSuccess, st.runFailed = okN, errN
				if cur != "" {
					st.runCurFile = cur
				}
			}
			if st.curTaskID == tk.ID {
				// 实时跟随：当前任务每轮重新读一页 OID，表格 / 树在解析过程中持续增长。
				st.rowsKey = "\x00"
				st.matchKey = "\x00"
			}
		}
	}
	if !st.runTickPending {
		st.runTickPending = true
		a.later(mibRunPoll, func() { st.runTickPending = false })
	}
}

// mibStartParse 启动解析动作（字段校验失败时在左栏状态条就地提示，不启动动作）。
func (a *App) mibStartParse(t tool.Tool, ts *toolState, st *mibUIState) {
	src := strings.TrimSpace(st.source)
	if src == "" {
		a.mibNotice(st, "请先填写或选择要解析的目录 / 文件路径", false)
		return
	}
	if ts.running["parse"] != nil {
		a.mibNotice(st, "已有解析任务正在运行", false)
		return
	}
	act := findAction(t.Actions(), "parse")
	if act == nil {
		return
	}
	st.srcNotice = ""
	st.autoFollowRun = true
	st.runActive = false
	st.runTaskID = 0
	st.runStart = time.Now()
	st.runCurFile = ""
	st.runSuccess, st.runFailed = 0, 0
	st.runCheckedAt = time.Time{}
	st.runPollSeq = 0
	st.tab = "console"
	a.startAction(ts, t, act, map[string]any{"source": src, "no_http": st.noHTTP})
}

// mibCancelParse 取消当前解析（杀掉正在运行的 Python 子进程）。
func (a *App) mibCancelParse(t tool.Tool, ts *toolState) {
	if ts.running["parse"] == nil || ts.running["cancel"] != nil {
		return
	}
	if act := findAction(t.Actions(), "cancel"); act != nil {
		a.startAction(ts, t, act, map[string]any{})
	}
}

// mibDeleteTask 启动历史任务删除（行内二次点击确认后调用）。
func (a *App) mibDeleteTask(t tool.Tool, ts *toolState, st *mibUIState, id int64) {
	act := findAction(t.Actions(), "delete_task")
	if act == nil || id <= 0 {
		return
	}
	st.deleteArmID = 0
	a.startAction(ts, t, act, map[string]any{"task_id": fmt.Sprint(id)})
}

// mibStartExport 启动导出并记下日志游标：动作完成后从日志「已导出 … → 路径」提取最近导出文件。
func (a *App) mibStartExport(t tool.Tool, ts *toolState, st *mibUIState, actionID string) {
	if st.curTaskID == 0 {
		return
	}
	act := findAction(t.Actions(), actionID)
	if act == nil || ts.running[actionID] != nil {
		return
	}
	mark := 0
	if ls := ts.logs[ts.firstLogView(ts.pageID)]; ls != nil {
		mark = len(ls.lines)
	}
	st.exportPending = actionID
	st.exportLogMark = mark
	a.startAction(ts, t, act, map[string]any{
		"task_id": fmt.Sprint(st.curTaskID),
		"search":  st.search,
	})
}

// mibSyncExport 导出动作结束后从新增日志里提取导出文件路径（用于底部「最近导出」与「复制路径」）。
func (a *App) mibSyncExport(t tool.Tool, ts *toolState, st *mibUIState) {
	if st.exportPending == "" || ts.running[st.exportPending] != nil {
		return
	}
	if ls := ts.logs[ts.firstLogView(ts.pageID)]; ls != nil {
		for i := st.exportLogMark; i < len(ls.lines); i++ {
			txt := ls.lines[i].Text
			idx := strings.LastIndex(txt, "→ ")
			if idx < 0 {
				continue
			}
			p := strings.TrimSpace(txt[idx+len("→ "):])
			lp := strings.ToLower(p)
			if strings.HasSuffix(lp, ".csv") || strings.HasSuffix(lp, ".json") {
				st.lastExportPath = p
			}
		}
	}
	st.exportPending = ""
}

// mibEnsureRows 按当前任务 / 搜索 / 页码加载一页 OID（带缓存键；解析运行中每轮刷新）。
func (a *App) mibEnsureRows(mt *mibparse.Tool, st *mibUIState) {
	if st.curTaskID == 0 {
		st.rows, st.rowsTotal, st.rowsErr = nil, 0, ""
		return
	}
	q := strings.TrimSpace(st.search)
	key := fmt.Sprintf("%d|%s|%d|%d|%d", st.curTaskID, q, st.page, a.dataVersion, st.runPollSeq)
	if key == st.rowsKey {
		return
	}
	rows, total, err := mt.QueryEntries(st.curTaskID, q, st.page, mibPageSize)
	if err != nil {
		st.rows, st.rowsTotal, st.rowsErr, st.rowsKey = nil, 0, err.Error(), key
		return
	}
	pages := (total + mibPageSize - 1) / mibPageSize
	if pages < 1 {
		pages = 1
	}
	if st.page > pages {
		st.page = pages
		rows, total, err = mt.QueryEntries(st.curTaskID, q, st.page, mibPageSize)
		if err != nil {
			st.rows, st.rowsTotal, st.rowsErr, st.rowsKey = nil, 0, err.Error(), key
			return
		}
		key = fmt.Sprintf("%d|%s|%d|%d|%d", st.curTaskID, q, st.page, a.dataVersion, st.runPollSeq)
	}
	st.rows, st.rowsTotal, st.rowsErr, st.rowsKey = rows, total, "", key
}

// mibTreeMatches 返回当前搜索词命中的 OID 列表（供树视图 ‹ 1 / N › 命中跳转）。
func (a *App) mibTreeMatches(mt *mibparse.Tool, st *mibUIState) []string {
	q := strings.TrimSpace(st.search)
	if q == "" || st.curTaskID == 0 {
		return nil
	}
	key := fmt.Sprintf("%d|%s|%d|%d", st.curTaskID, q, a.dataVersion, st.runPollSeq)
	if key == st.matchKey {
		return st.matchOids
	}
	st.matchKey = key
	st.matchOids = nil
	rows, _, err := mt.QueryEntries(st.curTaskID, q, 1, mibMatchLimit)
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	for _, r := range rows {
		oid := strings.TrimPrefix(strings.TrimSpace(r.Oid), ".")
		if oid != "" && !seen[oid] {
			seen[oid] = true
			st.matchOids = append(st.matchOids, oid)
		}
	}
	return st.matchOids
}

// mibExpandAncestors 展开某 OID 的所有祖先前缀（树中定位 / 命中跳转用）。
func (st *mibUIState) mibExpandAncestors(oid string) {
	parts := strings.Split(strings.TrimPrefix(strings.TrimSpace(oid), "."), ".")
	p := ""
	for _, seg := range parts {
		if seg == "" {
			continue
		}
		if p == "" {
			p = seg
		} else {
			p += "." + seg
		}
		st.expanded[p] = true
	}
}

// mibEnsureFiles 加载当前任务的文件明细（供文件明细弹层）。
func (a *App) mibEnsureFiles(mt *mibparse.Tool, st *mibUIState) {
	if st.curTaskID == 0 {
		st.files = nil
		return
	}
	key := fmt.Sprintf("%d|%d|%d", st.curTaskID, a.dataVersion, st.runPollSeq)
	if key == st.filesKey {
		return
	}
	if files, err := mt.TaskFiles(st.curTaskID); err == nil {
		st.files = files
	}
	st.filesKey = key
}

// mibFmtStamp 把 RFC3339 (UTC) 时间戳转成本地时间显示；withSec=false 显示 MM-DD HH:MM。
func mibFmtStamp(s string, withSec bool) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "—"
	}
	tm, err := time.Parse(time.RFC3339, s)
	if err != nil {
		if len(s) >= 16 {
			return s[:16]
		}
		return s
	}
	loc := tm.Local()
	if withSec {
		return loc.Format("2006-01-02 15:04:05")
	}
	return loc.Format("01-02 15:04")
}

// mibTaskDuration 由创建 / 结束时间算耗时文本（如 3.2s）；无法解析时返回 "—"。
func mibTaskDuration(tk *model.ParseTask) string {
	if tk == nil || tk.FinishedAt == "" {
		return "—"
	}
	a, ea := time.Parse(time.RFC3339, tk.CreatedAt)
	b, eb := time.Parse(time.RFC3339, tk.FinishedAt)
	if ea != nil || eb != nil {
		return "—"
	}
	d := b.Sub(a)
	if d < 0 {
		return "—"
	}
	if d < time.Second {
		return fmt.Sprintf("%d ms", d.Milliseconds())
	}
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
}

// mibEnsurePython 缓存解析子进程依赖的 Python 解释器探测结果（随 dataVersion 失效）。
func (a *App) mibEnsurePython(st *mibUIState) {
	if st.pyLoaded && st.pyKey == a.dataVersion {
		return
	}
	st.pyLoaded, st.pyKey = true, a.dataVersion
	st.pyPath, st.pyErr = "", ""
	if a.core == nil {
		st.pyErr = "核心依赖未初始化"
		return
	}
	py, err := appinit.ResolvePython(a.core.Store, a.core.RootDir)
	if err != nil {
		st.pyErr = err.Error()
		return
	}
	st.pyPath = py
}

// mibShortPath 把长路径压缩成尾部片段（顶栏下拉显示用）。
func mibShortPath(p string, max int) string {
	r := []rune(p)
	if len(r) <= max {
		return p
	}
	return "…" + string(r[len(r)-max+1:])
}

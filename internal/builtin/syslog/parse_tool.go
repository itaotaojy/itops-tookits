package syslog

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"it-ops-tookits/internal/model"
	"it-ops-tookits/internal/store"
	"it-ops-tookits/internal/syslog"
	"it-ops-tookits/internal/tool"
)

// ParseTool 是内置工具「Syslog 解析」：Go 引擎解析 RFC3164/RFC5424 日志 → 写 syslog_events 表。
type ParseTool struct {
	st   *store.Store
	root string

	mu      sync.Mutex
	cancel  context.CancelFunc
	lastRun int64 // 最近一次解析的 run_id

	// 查询条件（表格 Source 与「查询/导出」共用；用 mu 保护）
	qMu       sync.Mutex
	selRun    int64 // 0 = 自动（lastRun → 最新 run）
	sevFilter int   // -1 = 不过滤
	qSearch   string
}

// NewParseTool 创建 Syslog 解析工具。
func NewParseTool(st *store.Store, projectRoot string) *ParseTool {
	return &ParseTool{st: st, root: projectRoot, sevFilter: -1}
}

// Descriptor 工具描述。
func (t *ParseTool) Descriptor() tool.Descriptor {
	return tool.Descriptor{
		ID:    ParseToolID,
		Group: tool.GroupParse,
		Name:  "Syslog 解析",
		Icon:  "syslog",
		Kind:  "builtin",
		Order: 2,
		Pages: []tool.Page{
			{
				ID:    "parse",
				Title: "Syslog 解析",
				Views: []tool.ViewSpec{
					{
						ID: "profiles", Kind: tool.ViewProfiles, Title: "解析批次",
						Profiles: &tool.ProfilesSpec{
							Source:   t.sourceRunEntries,
							Empty:    "（暂无解析批次；点击「新建任务」填写日志路径并开始解析）",
							NewLabel: "新建任务",
							Actions: []tool.ProfileAction{
								{ActionID: "query", Label: "查看结果", Primary: true, LoadEntry: true},
								{ActionID: "delete_run", Label: "删除", Danger: true},
							},
						},
					},
					{
						ID: "parse-form", Kind: tool.ViewForm, Title: "解析配置",
						Form: &tool.FormSpec{
							Note: "填写日志文件或目录（目录下 *.log / *.txt / 无扩展名文件），解析 RFC3164 与 RFC5424 格式，结果写入数据库后可在下方表格按运行批次分页查看。",
							Fields: []tool.Field{
								{Key: "source", Label: "日志文件 / 目录", Kind: "text", Placeholder: `D:\logs\syslog 或 D:\logs\mixed.log`},
								{Key: "run_id", Label: "查看批次（运行记录）", Kind: "enum", OptionsFn: t.runOptions, Hint: "解析完成后自动切到本次批次；「查询」按钮按此批次刷新表格"},
								{Key: "severity", Label: "严重度过滤", Kind: "enum", Options: severityOptions(), Default: "全部"},
								{Key: "search", Label: "关键字（主机 / 标签 / 内容）", Kind: "text", Placeholder: "例如 BGP 或 rt-01"},
							},
							Buttons: []tool.Button{
								{ActionID: "parse", Label: "开始解析", Primary: true},
								{ActionID: "cancel", Label: "取消", Danger: true},
								{ActionID: "query", Label: "查询"},
								{ActionID: "export_csv", Label: "导出 CSV"},
								{ActionID: "export_json", Label: "导出 JSON"},
							},
						},
					},
					{
						ID: "event-table", Kind: tool.ViewTable, Title: "解析结果（syslog_events）",
						Table: &tool.TableSpec{
							PageSize: 50,
							Empty:    "（暂无解析结果；在上方填写日志路径后点击「开始解析」）",
							Columns: []tool.Column{
								{Title: "时间", Width: 170},
								{Title: "主机", Width: 120},
								{Title: "Facility", Width: 80},
								{Title: "Severity", Width: 80},
								{Title: "标签", Width: 90},
								{Title: "内容"},
							},
							Source: t.sourceEvents,
						},
					},
					{
						ID: "parse-log", Kind: tool.ViewLog, Title: "解析运行日志",
						Log: &tool.LogSpec{Title: "解析运行日志"},
					},
				},
			},
		},
	}
}

// Actions 动作清单。
func (t *ParseTool) Actions() []tool.Action {
	return []tool.Action{
		{ID: "parse", Label: "开始解析", PageID: "parse", LongRunning: true, Run: t.actionParse},
		{ID: "cancel", Label: "取消", PageID: "parse", Run: t.actionCancel},
		{ID: "query", Label: "查询", PageID: "parse", Run: t.actionQuery},
		{ID: "export_csv", Label: "导出 CSV", PageID: "parse", Run: t.actionExport(true)},
		{ID: "export_json", Label: "导出 JSON", PageID: "parse", Run: t.actionExport(false)},
		{ID: "delete_run", Label: "删除批次", PageID: "parse", Run: t.actionDeleteRun},
	}
}

func severityOptions() []string {
	out := []string{"全部"}
	for i, n := range severityNames {
		out = append(out, fmt.Sprintf("%d %s", i, n))
	}
	return out
}

// parseSeverity 解析「3 err」/「3」/「全部」形式的选项文本为数值；-1 = 不过滤。
func parseSeverity(v string) int {
	v = strings.TrimSpace(v)
	if v == "" || v == "全部" {
		return -1
	}
	if i := strings.IndexByte(v, ' '); i > 0 {
		v = v[:i]
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 || n > 7 {
		return -1
	}
	return n
}

// runOptions 动态枚举：本工具的运行记录（tool_runs）。
func (t *ParseTool) runOptions() []string {
	out := []string{"0 · 最近一次"}
	runs, _, err := t.st.ListToolRuns(ParseToolID, 1, 50)
	if err != nil {
		return out
	}
	for _, r := range runs {
		src := r.SourcePath
		if len(src) > 50 {
			src = "…" + src[len(src)-49:]
		}
		out = append(out, fmt.Sprintf("%d · %s · %d 条 · %s", r.ID, r.CreatedAt, r.Total, src))
	}
	return out
}

func (t *ParseTool) setQuery(selRun int64, sev int, search string) {
	t.qMu.Lock()
	t.selRun, t.sevFilter, t.qSearch = selRun, sev, strings.TrimSpace(search)
	t.qMu.Unlock()
}

func (t *ParseTool) getQuery() (selRun int64, sev int, search string) {
	t.qMu.Lock()
	defer t.qMu.Unlock()
	return t.selRun, t.sevFilter, t.qSearch
}

// resolveRun 把选项值解析为实际 run_id：>0 用选中值；0 → 最近一次解析 → 数据库最新一条运行记录。
func (t *ParseTool) resolveRun(sel int64) int64 {
	if sel > 0 {
		return sel
	}
	t.mu.Lock()
	last := t.lastRun
	t.mu.Unlock()
	if last > 0 {
		return last
	}
	runs, _, err := t.st.ListToolRuns(ParseToolID, 1, 1)
	if err == nil && len(runs) > 0 {
		return runs[0].ID
	}
	return 0
}

// sourceEvents 表格数据源：按查询条件分页读 syslog_events。filter 为表格筛选框输入（与查询搜索合并：非空时覆盖）。
func (t *ParseTool) sourceEvents(page int, filter string) ([][]string, int, error) {
	sel, sev, search := t.getQuery()
	runID := t.resolveRun(sel)
	if runID == 0 {
		return nil, 0, nil
	}
	if strings.TrimSpace(filter) != "" {
		search = strings.TrimSpace(filter)
	}
	events, total, err := t.st.QuerySyslogEvents(runID, sev, search, page, 50)
	if err != nil {
		return nil, 0, err
	}
	rows := make([][]string, 0, len(events))
	for _, e := range events {
		rows = append(rows, []string{
			e.Ts, e.Host, FacilityName(e.Facility), SeverityName(e.Severity), e.Tag, e.Content,
		})
	}
	return rows, total, nil
}

// ---------- 批次列表数据源 / 详情回填 ----------

// sourceRunEntries 批次卡片数据源：按源路径 / 批次号模糊过滤。
func (t *ParseTool) sourceRunEntries(filter string) ([]tool.ProfileEntry, error) {
	runs, _, err := t.st.ListToolRuns(ParseToolID, 1, 200)
	if err != nil {
		return nil, err
	}
	needle := strings.ToLower(strings.TrimSpace(filter))
	out := make([]tool.ProfileEntry, 0, len(runs))
	for _, r := range runs {
		title := fmt.Sprintf("批次 #%d", r.ID)
		if needle != "" && !strings.Contains(strings.ToLower(r.SourcePath), needle) &&
			!strings.Contains(strings.ToLower(title), needle) {
			continue
		}
		out = append(out, tool.ProfileEntry{
			ID:     fmt.Sprint(r.ID),
			Title:  title,
			Sub:    r.SourcePath,
			Status: runStatus(r.Status),
			Meta: []string{
				fmt.Sprintf("成功 %d", r.Success),
				fmt.Sprintf("失败 %d", r.Failed),
				r.CreatedAt,
			},
		})
	}
	return out, nil
}

// LoadEntry 按批次 ID 回填查询表单（实现 tool.ProfileLoader）。
func (t *ParseTool) LoadEntry(id string) (map[string]any, error) {
	runID, err := strconv.ParseInt(id, 10, 64)
	if err != nil || runID <= 0 {
		return nil, fmt.Errorf("批次 ID 非法: %s", id)
	}
	return map[string]any{"run_id": strconv.FormatInt(runID, 10)}, nil
}

// actionDeleteRun 删除批次及其结果数据（行内动作按 _entry_id 定位）。
func (t *ParseTool) actionDeleteRun(ctx context.Context, params map[string]any, sink tool.Sink) error {
	id := strings.TrimSpace(tool.ParamString(params, "_entry_id", ""))
	if id == "" {
		id = strings.TrimSpace(tool.ParamString(params, "run_id", ""))
	}
	runID, err := strconv.ParseInt(id, 10, 64)
	if err != nil || runID <= 0 {
		return fmt.Errorf("批次 ID 不能为空")
	}
	if err := t.st.DeleteToolRun(runID); err != nil {
		return err
	}
	sink.Log("ok", fmt.Sprintf("批次 #%d 已删除", runID))
	sink.Toast("批次已删除", true)
	sink.Refresh()
	return nil
}

// runStatus 把 tool_runs 状态映射为列表状态徽章语义（委托通用实现）。
func runStatus(s string) string { return tool.NormalizeRunStatus(s) }

// ---------- 动作 ----------

func (t *ParseTool) actionQuery(ctx context.Context, params map[string]any, sink tool.Sink) error {
	sel := parseTaskID(tool.ParamString(params, "run_id", ""))
	sev := parseSeverity(tool.ParamString(params, "severity", "全部"))
	search := tool.ParamString(params, "search", "")
	t.setQuery(sel, sev, search)
	runID := t.resolveRun(sel)
	sink.Log("info", fmt.Sprintf("查询批次 #%d（严重度=%s，关键字=%q）", runID, func() string {
		if sev < 0 {
			return "全部"
		}
		return SeverityName(sev)
	}(), search))
	sink.Refresh()
	return nil
}

func (t *ParseTool) actionCancel(ctx context.Context, params map[string]any, sink tool.Sink) error {
	t.mu.Lock()
	cancel := t.cancel
	t.mu.Unlock()
	if cancel == nil {
		sink.Log("warn", "当前没有正在运行的解析任务")
		return nil
	}
	cancel()
	sink.Log("warn", "已请求取消解析")
	return nil
}

// actionParse 解析入口：创建运行记录 → Go 引擎逐文件逐行解析 → 批量写库 → 收尾。
func (t *ParseTool) actionParse(ctx context.Context, params map[string]any, sink tool.Sink) error {
	src := strings.TrimSpace(tool.ParamString(params, "source", ""))
	src = strings.Trim(src, `"`)
	if src == "" {
		return fmt.Errorf("请填写日志文件或目录路径")
	}
	fi, err := os.Stat(src)
	if err != nil {
		return fmt.Errorf("路径不存在或不可访问: %s", src)
	}
	_ = fi

	files, err := syslog.CollectFiles(src)
	if err != nil {
		return fmt.Errorf("收集日志文件失败: %w", err)
	}
	if len(files) == 0 {
		return fmt.Errorf("目录下没有可解析的日志文件（*.log / *.txt / 无扩展名）")
	}

	runID, err := t.st.CreateToolRun(ParseToolID, src)
	if err != nil {
		return err
	}
	t.mu.Lock()
	t.lastRun = runID
	t.mu.Unlock()
	t.setQuery(0, -1, "")
	sink.Status(fmt.Sprintf("解析中 批次 #%d", runID))
	sink.Log("info", fmt.Sprintf("开始解析批次 #%d：%s", runID, src))

	runCtx, cancel := context.WithCancel(ctx)
	t.mu.Lock()
	t.cancel = cancel
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		t.cancel = nil
		t.mu.Unlock()
		cancel()
	}()

	total, failed, filesDone := 0, 0, 0
	insertErrs := 0
	year := time.Now().Year()
	const batchSize = 500

	for _, path := range files {
		select {
		case <-runCtx.Done():
			goto finish
		default:
		}
		name := filepath.Base(path)
		sink.Status("解析中 " + name)
		sink.Log("info", "开始解析文件: "+name)

		lines, err := syslog.ReadLines(path)
		if err != nil {
			failed++
			sink.Log("error", fmt.Sprintf("读取文件失败 %s: %v", name, err))
			continue
		}
		filesDone++

		batch := make([]model.SyslogEvent, 0, batchSize)
		flush := func() {
			if len(batch) == 0 {
				return
			}
			if err := t.st.InsertSyslogEvents(runID, batch); err != nil {
				insertErrs++
				if insertErrs <= 3 {
					sink.Log("error", "写入数据库失败: "+err.Error())
				}
				batch = batch[:0]
				return
			}
			prev := total
			total += len(batch)
			sink.Status(fmt.Sprintf("已解析 %d 条（批次 #%d）", total, runID))
			if prev/5000 != total/5000 {
				sink.Log("info", fmt.Sprintf("已解析 %d 条…", total))
			}
			batch = batch[:0]
		}

		for _, line := range lines {
			select {
			case <-runCtx.Done():
				flush()
				goto finish
			default:
			}
			ev, ok := syslog.ParseLine(line, year)
			if !ok {
				failed++
				if failed <= 50 {
					sink.Log("warn", fmt.Sprintf("跳过畸形行 [%s] %s", name, truncateLine(line, 500)))
				} else if failed == 51 {
					sink.Log("warn", "畸形行较多，后续不再逐条显示")
				}
				continue
			}
			batch = append(batch, model.SyslogEvent{
				Ts:       ev.Ts,
				Host:     ev.Host,
				Facility: ev.Facility,
				Severity: ev.Severity,
				Tag:      ev.Tag,
				Content:  ev.Content,
				Raw:      ev.Raw,
			})
			if len(batch) >= batchSize {
				flush()
			}
		}
		flush()
	}

finish:
	status := "success"
	switch {
	case runCtx.Err() != nil:
		status = "cancelled"
	case insertErrs > 0:
		status = "failed"
	}
	if err := t.st.FinishToolRun(runID, status, total, total, failed); err != nil {
		sink.Log("error", "更新运行记录失败: "+err.Error())
	}
	t.setQuery(0, -1, "")

	switch status {
	case "success":
		msg := fmt.Sprintf("解析完成：批次 #%d，%d 个文件，有效 %d 条，畸形行 %d 条", runID, filesDone, total, failed)
		sink.Status(fmt.Sprintf("批次 #%d 完成：%d 条", runID, total))
		sink.Log("ok", msg)
		sink.Toast(fmt.Sprintf("解析完成：%d 条", total), true)
	case "cancelled":
		sink.Status("已取消")
		sink.Log("warn", fmt.Sprintf("解析已取消：批次 #%d，已写入 %d 条", runID, total))
		sink.Toast("解析已取消", true)
	default:
		msg := fmt.Sprintf("解析失败（批次 #%d，写入错误 %d 次）", runID, insertErrs)
		sink.Status("解析失败")
		sink.Log("error", msg)
		sink.Toast("解析失败", false)
		return fmt.Errorf("%s", msg)
	}
	sink.Refresh()
	return nil
}

// actionExport 导出当前筛选条件（表单的 run_id/severity/search）下的全部事件到 <项目根>/exports/。
func (t *ParseTool) actionExport(asCSV bool) func(ctx context.Context, params map[string]any, sink tool.Sink) error {
	return func(ctx context.Context, params map[string]any, sink tool.Sink) error {
		sel := parseTaskID(tool.ParamString(params, "run_id", ""))
		sev := parseSeverity(tool.ParamString(params, "severity", "全部"))
		search := strings.TrimSpace(tool.ParamString(params, "search", ""))
		runID := t.resolveRun(sel)
		if runID == 0 {
			return fmt.Errorf("暂无可导出的解析批次，请先执行解析")
		}
		t.setQuery(sel, sev, search)
		events, _, err := t.st.QuerySyslogEvents(runID, sev, search, 1, 1000000)
		if err != nil {
			return err
		}
		outDir := filepath.Join(t.root, "exports")
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			return fmt.Errorf("创建导出目录失败: %w", err)
		}
		stamp := stampNow()
		var path string
		if asCSV {
			path = filepath.Join(outDir, fmt.Sprintf("syslog_run%d_%s.csv", runID, stamp))
			err = writeSyslogCSV(path, events)
		} else {
			path = filepath.Join(outDir, fmt.Sprintf("syslog_run%d_%s.json", runID, stamp))
			err = writeSyslogJSON(path, events)
		}
		if err != nil {
			return err
		}
		sink.Log("ok", fmt.Sprintf("已导出批次 #%d 共 %d 条事件 → %s", runID, len(events), path))
		sink.Toast(fmt.Sprintf("已导出 %d 条 → %s", len(events), path), true)
		sink.Refresh()
		return nil
	}
}

func truncateLine(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}

var (
	_ tool.Tool          = (*ParseTool)(nil)
	_ tool.ProfileLoader = (*ParseTool)(nil)
	_                    = model.SyslogEvent{}
)

package ipmi

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"it-ops-tookits/internal/appinit"
	"it-ops-tookits/internal/model"
	"it-ops-tookits/internal/proc"
	"it-ops-tookits/internal/store"
	"it-ops-tookits/internal/tool"
)

// ParseTool 是内置工具「IPMI 解析」：采集 ipmitool 输出并落库 ipmi_records。
type ParseTool struct {
	st   *store.Store
	root string

	mu      sync.Mutex
	curP    *proc.Proc
	lastRun int64

	qMu     sync.Mutex
	selRun  int64  // 0 = 自动（lastRun → 最新运行记录）
	qKind   string // "" = 全部
	qSearch string
}

// NewParseTool 创建 IPMI 解析工具。
func NewParseTool(st *store.Store, projectRoot string) *ParseTool {
	return &ParseTool{st: st, root: projectRoot}
}

// Descriptor 工具描述。
func (t *ParseTool) Descriptor() tool.Descriptor {
	return tool.Descriptor{
		ID:    ParseToolID,
		Group: tool.GroupParse,
		Name:  "IPMI 解析",
		Icon:  "ipmi",
		Kind:  "builtin",
		Order: 3,
		Pages: []tool.Page{
			{
				ID:    "parse",
				Title: "IPMI 解析",
				Views: []tool.ViewSpec{
					{
						ID: "profiles", Kind: tool.ViewProfiles, Title: "采集批次",
						Profiles: &tool.ProfilesSpec{
							Source:   t.sourceRunEntries,
							Empty:    "（暂无采集批次；点击「新建任务」填写采集参数并开始采集）",
							NewLabel: "新建任务",
							Actions: []tool.ProfileAction{
								{ActionID: "query", Label: "查看结果", Primary: true, LoadEntry: true},
								{ActionID: "delete_run", Label: "删除", Danger: true},
							},
						},
					},
					{
						ID: "parse-form", Kind: tool.ViewForm, Title: "采集配置（ipmitool）",
						Form: &tool.FormSpec{
							Note: "调用本机 ipmitool 采集 sensor list / sel list / sel info / fru print 四类输出并解析入库。无硬件环境可把「预录样例目录」填为 tests\\ipmitool_samples 走 --fake-output 测试钩子。",
							Fields: []tool.Field{
								{Key: "mode", Label: "采集模式", Kind: "enum", Options: []string{"local", "bmc"}, Default: "local", Hint: "local = 本机 KCS 通道；bmc = 通过 LAN 连接远端 BMC（-I lanplus）"},
								{Key: "host", Label: "BMC 地址（bmc 模式必填）", Kind: "text", Placeholder: "10.0.0.5"},
								{Key: "user", Label: "BMC 用户名", Kind: "text", Placeholder: "admin"},
								{Key: "password", Label: "BMC 密码", Kind: "password", Hint: "通过环境变量 IPMI_PASSWORD + -E 传给 ipmitool，不出现在命令行"},
								{Key: "fake_output", Label: "预录样例目录（测试钩子，可留空）", Kind: "text", Placeholder: `tests\ipmitool_samples`, Hint: "填写后不执行 ipmitool，直接解析该目录下的 sensor_list.txt / sel_list.txt / sel_info.txt / fru_print.txt"},
								{Key: "ipmitool", Label: "ipmitool 路径（可留空）", Kind: "text", Hint: "留空：环境变量 IPMITOOL_PATH → PATH"},
								{Key: "run_id", Label: "查看批次（运行记录）", Kind: "enum", OptionsFn: t.runOptions},
								{Key: "kind", Label: "记录类型过滤", Kind: "enum", Options: []string{"全部", KindSensor, KindSel, KindSelInfo, KindFru}, Default: "全部"},
								{Key: "search", Label: "关键字（名称 / 值）", Kind: "text", Placeholder: "例如 Temp 或 Fan"},
							},
							Buttons: []tool.Button{
								{ActionID: "start", Label: "开始采集", Primary: true},
								{ActionID: "cancel", Label: "取消", Danger: true},
								{ActionID: "probe", Label: "连通性探测"},
								{ActionID: "query", Label: "查询"},
								{ActionID: "export_csv", Label: "导出 CSV"},
							},
						},
					},
					{
						ID: "record-table", Kind: tool.ViewTable, Title: "采集结果（ipmi_records）",
						Table: &tool.TableSpec{
							PageSize: 50,
							Empty:    "（暂无采集结果；在上方点击「开始采集」，无硬件时可填预录样例目录 tests\\ipmitool_samples）",
							Columns: []tool.Column{
								{Title: "类型", Width: 80},
								{Title: "名称", Width: 220},
								{Title: "值", Width: 300},
								{Title: "单位", Width: 90},
								{Title: "状态", Width: 90},
								{Title: "实体 / 序号", Width: 150},
							},
							Source: t.sourceRecords,
						},
					},
					{
						ID: "parse-log", Kind: tool.ViewLog, Title: "采集运行日志",
						Log: &tool.LogSpec{Title: "采集运行日志"},
					},
				},
			},
		},
	}
}

// Actions 动作清单。
func (t *ParseTool) Actions() []tool.Action {
	return []tool.Action{
		{ID: "start", Label: "开始采集", PageID: "parse", LongRunning: true, Run: t.actionStart},
		{ID: "cancel", Label: "取消", PageID: "parse", Run: t.actionCancel},
		{ID: "probe", Label: "连通性探测", PageID: "parse", Run: t.actionProbe},
		{ID: "query", Label: "查询", PageID: "parse", Run: t.actionQuery},
		{ID: "export_csv", Label: "导出 CSV", PageID: "parse", Run: t.actionExportCSV},
		{ID: "delete_run", Label: "删除批次", PageID: "parse", Run: t.actionDeleteRun},
	}
}

// runOptions 动态枚举：本工具运行记录。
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

func (t *ParseTool) setQuery(selRun int64, kind, search string) {
	t.qMu.Lock()
	t.selRun, t.qKind, t.qSearch = selRun, kind, strings.TrimSpace(search)
	t.qMu.Unlock()
}

func (t *ParseTool) getQuery() (int64, string, string) {
	t.qMu.Lock()
	defer t.qMu.Unlock()
	return t.selRun, t.qKind, t.qSearch
}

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

// sourceRecords 表格数据源：按（批次, 类型, 关键字）分页读 ipmi_records；filter 非空时覆盖关键字。
func (t *ParseTool) sourceRecords(page int, filter string) ([][]string, int, error) {
	sel, kind, search := t.getQuery()
	runID := t.resolveRun(sel)
	if runID == 0 {
		return nil, 0, nil
	}
	if kind == "全部" {
		kind = ""
	}
	if strings.TrimSpace(filter) != "" {
		search = strings.TrimSpace(filter)
	}
	recs, total, err := t.st.QueryIpmiRecords(runID, kind, search, page, 50)
	if err != nil {
		return nil, 0, err
	}
	rows := make([][]string, 0, len(recs))
	for _, r := range recs {
		rows = append(rows, []string{KindLabel(r.RecordKind), r.Name, r.Value, r.Units, r.Status, r.Entity})
	}
	return rows, total, nil
}

// ---------- 批次列表数据源 / 详情回填 ----------

// sourceRunEntries 批次卡片数据源：按来源路径 / 批次号模糊过滤。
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
			Status: tool.NormalizeRunStatus(r.Status),
			Meta: []string{
				fmt.Sprintf("记录 %d", r.Success),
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

// actionDeleteRun 删除批次及其记录数据（行内动作按 _entry_id 定位）。
func (t *ParseTool) actionDeleteRun(ctx context.Context, params map[string]any, sink tool.Sink) error {
	id := strings.TrimSpace(tool.ParamString(params, "_entry_id", ""))
	if id == "" {
		id = strings.TrimSpace(tool.ParamString(params, "run_id", ""))
	}
	runID := parseRunID(id)
	if runID <= 0 {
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

// ---------- 动作 ----------

func (t *ParseTool) actionQuery(ctx context.Context, params map[string]any, sink tool.Sink) error {
	sel := parseRunID(tool.ParamString(params, "run_id", ""))
	kind := strings.TrimSpace(tool.ParamString(params, "kind", "全部"))
	if kind == "" {
		kind = "全部"
	}
	search := tool.ParamString(params, "search", "")
	t.setQuery(sel, kind, search)
	runID := t.resolveRun(sel)
	sink.Log("info", fmt.Sprintf("查询批次 #%d（类型=%s，关键字=%q）", runID, kind, search))
	sink.Refresh()
	return nil
}

func (t *ParseTool) actionCancel(ctx context.Context, params map[string]any, sink tool.Sink) error {
	t.mu.Lock()
	p := t.curP
	t.mu.Unlock()
	if p == nil {
		sink.Log("warn", "当前没有正在运行的采集任务")
		return nil
	}
	if err := p.Stop(); err != nil {
		return err
	}
	sink.Log("warn", "已请求取消采集")
	return nil
}

// parseArgs 由表单参数构造 ipmi_parse.py 的公共参数（parse / probe 共用）。
func (t *ParseTool) parseArgs(params map[string]any) (args []string, source string, err error) {
	mode := strings.TrimSpace(tool.ParamString(params, "mode", "local"))
	if mode != "local" && mode != "bmc" {
		mode = "local"
	}
	host := strings.TrimSpace(tool.ParamString(params, "host", ""))
	user := strings.TrimSpace(tool.ParamString(params, "user", ""))
	password := tool.ParamString(params, "password", "")
	ipmitool := strings.TrimSpace(strings.Trim(tool.ParamString(params, "ipmitool", ""), `"`))
	fakeDir := resolveFakeDir(t.root, tool.ParamString(params, "fake_output", ""))

	if mode == "bmc" && host == "" && fakeDir == "" {
		return nil, "", fmt.Errorf("bmc 模式需要填写 BMC 地址（host）")
	}
	if fakeDir != "" {
		if fi, statErr := os.Stat(fakeDir); statErr != nil || !fi.IsDir() {
			return nil, "", fmt.Errorf("预录样例目录不存在: %s", fakeDir)
		}
		source = "fake:" + fakeDir
	} else if mode == "bmc" {
		source = fmt.Sprintf("bmc://%s@%s", user, host)
	} else {
		source = "local"
	}
	args = []string{"--mode", mode}
	if host != "" {
		args = append(args, "--host", host)
	}
	if user != "" {
		args = append(args, "--user", user)
	}
	if password != "" {
		args = append(args, "--password", password)
	}
	if fakeDir != "" {
		args = append(args, "--fake-output", fakeDir)
	}
	if ipmitool != "" {
		args = append(args, "--ipmitool", ipmitool)
	}
	return args, source, nil
}

// actionStart 采集入口：创建运行记录 → 启动 ipmi_parse.py → 批量写库 → 收尾。
func (t *ParseTool) actionStart(ctx context.Context, params map[string]any, sink tool.Sink) error {
	mode := strings.TrimSpace(tool.ParamString(params, "mode", "local"))
	subArgs, source, err := t.parseArgs(params)
	if err != nil {
		sink.Log("error", "配置错误: "+err.Error())
		return err
	}
	py, err := appinit.ResolvePython(t.st, t.root)
	if err != nil {
		sink.Log("error", err.Error())
		return err
	}
	script := filepath.Join(t.root, "python", "ipmi_parse.py")
	if _, err := os.Stat(script); err != nil {
		return fmt.Errorf("未找到 ipmi_parse.py: %s", script)
	}
	runID, err := t.st.CreateToolRun(ParseToolID, source)
	if err != nil {
		return err
	}
	t.mu.Lock()
	t.lastRun = runID
	t.mu.Unlock()
	t.setQuery(0, "全部", "")
	sink.Status(fmt.Sprintf("采集中 批次 #%d", runID))
	sink.Log("info", fmt.Sprintf("开始 IPMI 采集（批次 #%d，mode=%s，来源=%s）", runID, mode, source))

	args := append([]string{script, "parse"}, subArgs...)
	total, failed, insertErrs := 0, 0, 0
	counts := map[string]int{}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	p, err := proc.Start(runCtx, proc.Options{
		Program: py,
		Args:    args,
		Dir:     t.root,
		Env:     []string{"PYTHONIOENCODING=utf-8", "PYTHONUTF8=1"},
	}, func(ev proc.Event) {
		name, _ := ev["event"].(string)
		switch name {
		case "command_start":
			kind, _ := ev["kind"].(string)
			sink.Status("采集中 " + KindLabel(kind))
			sink.Log("info", fmt.Sprintf("▶ [%s] %v", KindLabel(kind), ev["cmd"]))
		case "records":
			kind, _ := ev["kind"].(string)
			recs := ipmiRecordsFromEvent(ev)
			if len(recs) == 0 {
				sink.Log("info", fmt.Sprintf("  %s：0 条记录", KindLabel(kind)))
				return
			}
			if err := t.st.InsertIpmiRecords(runID, recs); err != nil {
				insertErrs++
				if insertErrs <= 3 {
					sink.Log("error", "写入数据库失败: "+err.Error())
				}
				return
			}
			total += len(recs)
			counts[kind] += len(recs)
			sink.Status(fmt.Sprintf("已采集 %d 条（批次 #%d）", total, runID))
			sink.Log("info", fmt.Sprintf("  %s：%d 条", KindLabel(kind), len(recs)))
		case "command_error":
			failed++
			kind, _ := ev["kind"].(string)
			sink.Log("error", fmt.Sprintf("命令失败 [%s]: %v", kind, ev["error"]))
		case "done":
			sink.Log("info", fmt.Sprintf("ipmi_parse 汇总：commands=%v records=%v failed=%v", ev["commands"], ev["records"], ev["failed"]))
		default:
			// proc 层非 JSON 输出行（"bad_line" 且无 kind）等
			if raw, ok := ev["raw"]; ok {
				sink.Log("warn", fmt.Sprintf("非事件输出行: %v", raw))
			} else if b, mErr := json.Marshal(ev); mErr == nil {
				sink.Log("info", string(b))
			}
		}
	})
	if err != nil {
		_ = t.st.FinishToolRun(runID, "failed", 0, 0, 0)
		sink.Status("已停止")
		sink.Log("error", "启动采集进程失败: "+err.Error())
		return err
	}
	t.mu.Lock()
	t.curP = p
	t.mu.Unlock()
	waitErr := p.Wait()
	t.mu.Lock()
	t.curP = nil
	t.mu.Unlock()

	status := "success"
	switch {
	case p.Killed() || ctx.Err() != nil:
		status = "cancelled"
	case waitErr != nil || p.ExitCode() != 0:
		status = "failed"
	case insertErrs > 0:
		status = "failed"
	}
	if err := t.st.FinishToolRun(runID, status, total, total, failed); err != nil {
		sink.Log("error", "更新运行记录失败: "+err.Error())
	}
	t.setQuery(0, "全部", "")

	switch status {
	case "success":
		summary := fmt.Sprintf("批次 #%d：共 %d 条（传感器 %d / SEL %d / SEL 信息 %d / FRU %d），失败命令 %d 个",
			runID, total, counts[KindSensor], counts[KindSel], counts[KindSelInfo], counts[KindFru], failed)
		sink.Status(fmt.Sprintf("批次 #%d 完成：%d 条", runID, total))
		if failed > 0 {
			sink.Log("warn", "采集完成（部分命令失败）→ "+summary)
		} else {
			sink.Log("ok", "采集完成 → "+summary)
		}
		sink.Toast(fmt.Sprintf("采集完成：%d 条", total), failed == 0)
	case "cancelled":
		sink.Status("已取消")
		sink.Log("warn", fmt.Sprintf("采集已取消：批次 #%d，已写入 %d 条", runID, total))
		sink.Toast("采集已取消", true)
	default:
		msg := fmt.Sprintf("采集失败（批次 #%d，exit=%d）: %s", runID, p.ExitCode(), proc.TailText(strings.TrimSpace(p.StderrTail()), 300))
		sink.Status("采集失败")
		sink.Log("error", msg)
		sink.Toast("采集失败", false)
		return fmt.Errorf("%s", msg)
	}
	sink.Refresh()
	return nil
}

// actionProbe 连通性探测：ipmi_parse.py probe（单行 JSON 结果打到日志）。
func (t *ParseTool) actionProbe(ctx context.Context, params map[string]any, sink tool.Sink) error {
	subArgs, _, err := t.parseArgs(params)
	if err != nil {
		return err
	}
	py, err := appinit.ResolvePython(t.st, t.root)
	if err != nil {
		return err
	}
	script := filepath.Join(t.root, "python", "ipmi_parse.py")
	sink.Log("info", "执行连通性探测: ipmi_parse.py probe "+strings.Join(maskArgs(subArgs), " "))
	var last proc.Event
	gotAny := false
	p, err := proc.Start(ctx, proc.Options{
		Program: py, Args: append([]string{script, "probe"}, subArgs...), Dir: t.root,
		Env: []string{"PYTHONIOENCODING=utf-8", "PYTHONUTF8=1"},
	}, func(ev proc.Event) {
		last = ev
		gotAny = true
	})
	if err != nil {
		return fmt.Errorf("启动探测失败: %w", err)
	}
	_ = p.Wait()
	if !gotAny || last == nil {
		return fmt.Errorf("探测无输出: %s", proc.TailText(strings.TrimSpace(p.StderrTail()), 300))
	}
	ok := false
	if b, isBool := last["ok"].(bool); isBool {
		ok = b
	}
	pretty, _ := json.MarshalIndent(last, "", "  ")
	if ok {
		sink.Log("ok", fmt.Sprintf("探测成功:\n%s", string(pretty)))
		sink.Toast("IPMI 连通性探测成功", true)
	} else {
		sink.Log("error", fmt.Sprintf("探测失败:\n%s", string(pretty)))
		sink.Toast("IPMI 连通性探测失败", false)
	}
	return nil
}

// maskArgs 日志展示时隐藏密码。
func maskArgs(args []string) []string {
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		if args[i] == "--password" && i+1 < len(args) {
			out = append(out, "--password", "***")
			i++
			continue
		}
		out = append(out, args[i])
	}
	return out
}

// actionExportCSV 导出当前筛选条件下的全部记录到 <项目根>/exports/ipmi_run{id}_{stamp}.csv（UTF-8 BOM）。
func (t *ParseTool) actionExportCSV(ctx context.Context, params map[string]any, sink tool.Sink) error {
	sel := parseRunID(tool.ParamString(params, "run_id", ""))
	kind := strings.TrimSpace(tool.ParamString(params, "kind", "全部"))
	if kind == "全部" {
		kind = ""
	}
	search := strings.TrimSpace(tool.ParamString(params, "search", ""))
	runID := t.resolveRun(sel)
	if runID == 0 {
		return fmt.Errorf("暂无可导出的采集批次，请先执行采集")
	}
	t.setQuery(sel, kind, search)
	recs, _, err := t.st.QueryIpmiRecords(runID, kind, search, 1, 1000000)
	if err != nil {
		return err
	}
	outDir := filepath.Join(t.root, "exports")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return fmt.Errorf("创建导出目录失败: %w", err)
	}
	path := filepath.Join(outDir, fmt.Sprintf("ipmi_run%d_%s.csv", runID, time.Now().Format("20060102-150405")))
	if err := writeIpmiCSV(path, recs); err != nil {
		return err
	}
	sink.Log("ok", fmt.Sprintf("已导出批次 #%d 共 %d 条记录 → %s", runID, len(recs), path))
	sink.Toast(fmt.Sprintf("已导出 %d 条 → %s", len(recs), path), true)
	sink.Refresh()
	return nil
}

func writeIpmiCSV(path string, recs []model.IpmiRecord) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Write([]byte{0xEF, 0xBB, 0xBF}); err != nil {
		return err
	}
	w := csv.NewWriter(f)
	_ = w.Write([]string{"类型", "记录类型", "名称", "值", "单位", "状态", "实体/序号", "原始行"})
	for _, r := range recs {
		_ = w.Write([]string{KindLabel(r.RecordKind), r.RecordKind, r.Name, r.Value, r.Units, r.Status, r.Entity, r.Raw})
	}
	w.Flush()
	return w.Error()
}

var (
	_ tool.Tool          = (*ParseTool)(nil)
	_ tool.ProfileLoader = (*ParseTool)(nil)
)

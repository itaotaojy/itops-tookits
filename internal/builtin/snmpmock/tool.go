// Package snmpmock 是内置工具「SNMP Mock」：配置档管理（mock_profiles 表）+ 启停 snmp_mock.py + probe 测试 + 请求日志。
package snmpmock

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"it-ops-tookits/internal/appinit"
	"it-ops-tookits/internal/model"
	"it-ops-tookits/internal/proc"
	"it-ops-tookits/internal/store"
	"it-ops-tookits/internal/tool"
)

// Tool 是 SNMP Mock 工具实例。
type Tool struct {
	st   *store.Store
	root string

	runMu sync.Mutex
	curP  *proc.Proc
	state string // stopped | starting | running:<pid>
}

// New 创建 SNMP Mock 工具。
func New(st *store.Store, projectRoot string) *Tool {
	return &Tool{st: st, root: projectRoot, state: "stopped"}
}

// Descriptor 工具描述。
func (t *Tool) Descriptor() tool.Descriptor {
	return tool.Descriptor{
		ID:    "snmp-mock",
		Group: tool.GroupMock,
		Name:  "SNMP Mock",
		Icon:  "snmp",
		Kind:  "builtin",
		Order: 1,
		Pages: []tool.Page{
			{
				ID:    "console",
				Title: "SNMP Mock",
				Views: []tool.ViewSpec{
					{
						ID: "mock-form", Kind: tool.ViewForm, Title: "Mock 配置",
						Form: &tool.FormSpec{
							Note: "启动时按当前表单值生成配置档文件传给 snmp_mock.py；「保存配置档」可持久化到数据库（与旧客户端 mock_profiles 表兼容）。",
							Fields: []tool.Field{
								{Key: "name", Label: "配置档名称", Kind: "text", Default: "default"},
								{Key: "host", Label: "监听地址", Kind: "text", Default: "0.0.0.0"},
								{Key: "port", Label: "监听端口", Kind: "text", Default: "1161", Hint: "161 端口需要管理员权限；建议 1161"},
								{Key: "community", Label: "团体字（v2c）", Kind: "text", Default: "public"},
								{Key: "task_id", Label: "关联解析任务", Kind: "enum", OptionsFn: t.taskOptions},
								{Key: "include_oids", Label: "包含的 OID（每行一个，来自解析任务）", Kind: "textarea", Placeholder: "1.3.6.1.2.1.1\n1.3.6.1.2.1.2.2.1.3"},
								{Key: "table_rows", Label: "表列行数（table_rows）", Kind: "text", Default: "3"},
								{Key: "auto_system_group", Label: "自动补齐 system 组", Kind: "bool", Default: "true"},
								{Key: "objects", Label: "手动对象（每行一条 JSON：name/oid/type/value）", Kind: "textarea", Placeholder: `{"name":"sysName.0","oid":"1.3.6.1.2.1.1.5.0","type":"str","value":"mock-router"}`},
								{Key: "probe_oid", Label: "测试 OID", Kind: "text", Default: "1.3.6.1.2.1.1.1.0"},
								{Key: "max_repetitions", Label: "GETBULK max-repetitions", Kind: "text", Default: "10"},
							},
							Buttons: []tool.Button{
								{ActionID: "start", Label: "启动", Primary: true},
								{ActionID: "stop", Label: "停止", Danger: true},
								{ActionID: "save_profile", Label: "保存配置档"},
								{ActionID: "delete_profile", Label: "删除配置档"},
								{ActionID: "probe_get", Label: "测试 GET"},
								{ActionID: "probe_getnext", Label: "测试 GETNEXT"},
								{ActionID: "probe_bulk", Label: "测试 GETBULK"},
							},
						},
					},
					{
						ID: "profiles", Kind: tool.ViewProfiles, Title: "配置档",
						Profiles: &tool.ProfilesSpec{
							Source:   t.sourceProfileEntries,
							Empty:    "（暂无配置档；点击「新建配置」填写并保存）",
							NewLabel: "新建配置",
							Actions: []tool.ProfileAction{
								{ActionID: "start", Label: "启动", Primary: true, LoadEntry: true},
								{ActionID: "probe_get", Label: "测试 GET", LoadEntry: true},
								{ActionID: "stop", Label: "停止"},
								{ActionID: "delete_profile", Label: "删除", Danger: true},
							},
						},
					},
					{
						ID: "mock-log", Kind: tool.ViewLog, Title: "运行 / 请求日志",
						Log: &tool.LogSpec{Title: "运行 / 请求日志"},
					},
				},
			},
		},
	}
}

// Actions 动作清单。
func (t *Tool) Actions() []tool.Action {
	return []tool.Action{
		{ID: "start", Label: "启动", PageID: "console", LongRunning: true, Run: t.Start},
		{ID: "stop", Label: "停止", PageID: "console", Run: t.actionStop},
		{ID: "save_profile", Label: "保存配置档", PageID: "console", Run: t.actionSaveProfile},
		{ID: "delete_profile", Label: "删除配置档", PageID: "console", Run: t.actionDeleteProfile},
		{ID: "probe_get", Label: "测试 GET", PageID: "console", Run: t.actionProbe("get")},
		{ID: "probe_getnext", Label: "测试 GETNEXT", PageID: "console", Run: t.actionProbe("getnext")},
		{ID: "probe_bulk", Label: "测试 GETBULK", PageID: "console", Run: t.actionProbe("getbulk")},
	}
}

// ---------- Lifecycle 接口 ----------

// Start 启动 snmp_mock.py（阻塞直到进程退出或被停止）。
func (t *Tool) Start(ctx context.Context, params map[string]any, sink tool.Sink) error {
	host := strings.TrimSpace(tool.ParamString(params, "host", "0.0.0.0"))
	if host == "" {
		host = "0.0.0.0"
	}
	port, _ := strconv.Atoi(strings.TrimSpace(tool.ParamString(params, "port", "1161")))
	if port <= 0 {
		port = 1161
	}
	community := strings.TrimSpace(tool.ParamString(params, "community", "public"))
	if community == "" {
		community = "public"
	}
	taskID := parseTaskID(tool.ParamString(params, "task_id", ""))
	tableRows, _ := strconv.Atoi(strings.TrimSpace(tool.ParamString(params, "table_rows", "3")))
	if tableRows <= 0 {
		tableRows = 3
	}
	autoSystem := tool.ParamBool(params, "auto_system_group", true)
	includeOids := splitLines(tool.ParamString(params, "include_oids", ""))
	objects, err := parseObjects(tool.ParamString(params, "objects", ""))
	if err != nil {
		return err
	}
	sink.Log("info", fmt.Sprintf("配置：监听 %s:%d 团体字 %s 任务 %d 包含 OID %d 条 手动对象 %d 条", host, port, community, taskID, len(includeOids), len(objects)))

	py, err := appinit.ResolvePython(t.st, t.root)
	if err != nil {
		sink.Log("error", err.Error())
		return err
	}
	script := filepath.Join(t.root, "python", "snmp_mock.py")
	if _, err := os.Stat(script); err != nil {
		return fmt.Errorf("未找到 snmp_mock.py: %s", script)
	}
	// 生成配置 JSON（字段与旧 Rust 端 MockConfigJson 完全一致）
	cfg := map[string]any{
		"server": map[string]any{"host": host, "port": port, "community": community},
		"mock": map[string]any{
			"task_id": taskID, "db_path": t.st.Path(), "table_rows": tableRows,
			"include_oids": includeOids, "auto_system_group": autoSystem,
		},
		"objects": objects,
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	tmp := filepath.Join(os.TempDir(), fmt.Sprintf("itops-snmp-mock-%d-%d.json", os.Getpid(), port))
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return fmt.Errorf("写临时配置失败: %w", err)
	}
	defer os.Remove(tmp)

	t.setProc(nil, "starting")
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	p, err := proc.Start(runCtx, proc.Options{
		Program: py,
		Args:    []string{script, "--config-json", tmp, "--ndjson"},
		Dir:     t.root,
		Env:     []string{"PYTHONIOENCODING=utf-8", "PYTHONUTF8=1"},
	}, func(ev proc.Event) {
		t.handleMockEvent(ev, sink)
	})
	if err != nil {
		t.setProc(nil, "stopped")
		sink.Log("error", "启动 mock 失败: "+err.Error())
		return err
	}
	t.setProc(p, fmt.Sprintf("running:%d", p.PID()))
	waitErr := p.Wait()
	t.setProc(nil, "stopped")

	if p.Killed() || ctx.Err() != nil {
		sink.Status("已停止")
		sink.Log("warn", "SNMP Mock 已停止")
		sink.Toast("SNMP Mock 已停止", true)
		return nil
	}
	if waitErr != nil {
		msg := fmt.Sprintf("SNMP Mock 进程退出（exit=%d）: %s", p.ExitCode(), proc.TailText(strings.TrimSpace(p.StderrTail()), 300))
		sink.Status("已停止")
		sink.Log("error", msg)
		sink.Toast("SNMP Mock 异常退出", false)
		return fmt.Errorf("%s", msg)
	}
	sink.Status("已停止")
	sink.Log("info", "SNMP Mock 正常退出")
	return nil
}

// Stop 停止 snmp_mock.py 进程树。
func (t *Tool) Stop() error {
	t.runMu.Lock()
	p := t.curP
	t.runMu.Unlock()
	if p == nil {
		return nil
	}
	return p.Stop()
}

// Status 返回 "running:<pid>" | "stopped" | "starting"。
func (t *Tool) Status() string {
	t.runMu.Lock()
	defer t.runMu.Unlock()
	return t.state
}

func (t *Tool) setProc(p *proc.Proc, state string) {
	t.runMu.Lock()
	t.curP = p
	t.state = state
	t.runMu.Unlock()
}

// handleMockEvent 处理 snmp_mock.py 的 NDJSON 事件：started / request / stopped。
func (t *Tool) handleMockEvent(ev proc.Event, sink tool.Sink) {
	name, _ := ev["event"].(string)
	switch name {
	case "started":
		addr := ""
		if ev["host"] != nil {
			addr = fmt.Sprintf("%v:%v", ev["host"], ev["port"])
		}
		sink.Status("运行中 " + addr)
		sink.Log("ok", fmt.Sprintf("SNMP Mock 已启动：%s（community=%v）", addr, ev["community"]))
	case "request":
		op := fmt.Sprint(ev["op"])
		peer := fmt.Sprint(ev["peer"])
		comm := fmt.Sprint(ev["community"])
		oids := ""
		if arr, ok := ev["oids"].([]any); ok {
			parts := make([]string, 0, len(arr))
			for _, o := range arr {
				parts = append(parts, fmt.Sprint(o))
			}
			oids = strings.Join(parts, ", ")
		}
		extra := ""
		if ev["max_repetitions"] != nil {
			extra = fmt.Sprintf(" max-rep=%v", ev["max_repetitions"])
		}
		level := "info"
		if op == "set" {
			level = "warn"
		}
		sink.Log(level, fmt.Sprintf("%-7s %-21s community=%-8s %s%s", strings.ToUpper(op), peer, comm, oids, extra))
	case "stopped":
		sink.Log("info", "SNMP Mock stopped 事件已收到")
	case "error":
		sink.Log("error", fmt.Sprint(ev["error"]))
	default:
		if b, err := json.Marshal(ev); err == nil {
			sink.Log("info", string(b))
		}
	}
}

// actionStop 停止动作。
func (t *Tool) actionStop(ctx context.Context, params map[string]any, sink tool.Sink) error {
	if err := t.Stop(); err != nil {
		return err
	}
	sink.Log("warn", "已请求停止 SNMP Mock")
	return nil
}

// actionSaveProfile 把表单值保存为 mock_profiles 配置档（同名更新，否则新建）。
func (t *Tool) actionSaveProfile(ctx context.Context, params map[string]any, sink tool.Sink) error {
	name := strings.TrimSpace(tool.ParamString(params, "name", ""))
	if name == "" {
		return fmt.Errorf("配置档名称不能为空")
	}
	port, _ := strconv.Atoi(strings.TrimSpace(tool.ParamString(params, "port", "1161")))
	if port <= 0 {
		port = 1161
	}
	tableRows, _ := strconv.Atoi(strings.TrimSpace(tool.ParamString(params, "table_rows", "3")))
	if tableRows <= 0 {
		tableRows = 3
	}
	objects := tool.ParamString(params, "objects", "[]")
	// 校验 objects 每行 JSON
	if _, err := parseObjects(objects); err != nil {
		return err
	}
	incRaw, _ := json.Marshal(splitLines(tool.ParamString(params, "include_oids", "")))
	p := &model.MockProfile{
		Name:            name,
		Host:            strings.TrimSpace(tool.ParamString(params, "host", "0.0.0.0")),
		Port:            port,
		Community:       strings.TrimSpace(tool.ParamString(params, "community", "public")),
		TaskID:          parseTaskID(tool.ParamString(params, "task_id", "")),
		IncludeOidsJSON: string(incRaw),
		TableRows:       tableRows,
		AutoSystemGroup: tool.ParamBool(params, "auto_system_group", true),
		ObjectsJSON:     normalizeObjectsJSON(objects),
	}
	// 同名配置档 → 更新
	existing, err := t.st.ListMockProfiles()
	if err != nil {
		return err
	}
	for i := range existing {
		if existing[i].Name == name {
			p.ID = existing[i].ID
			break
		}
	}
	id, err := t.st.SaveMockProfile(p)
	if err != nil {
		return err
	}
	sink.Log("ok", fmt.Sprintf("配置档「%s」已保存（id=%d）", name, id))
	sink.Toast("配置档已保存", true)
	sink.Refresh()
	return nil
}

// actionDeleteProfile 按名称删除配置档（行内动作优先用 _entry_id）。
func (t *Tool) actionDeleteProfile(ctx context.Context, params map[string]any, sink tool.Sink) error {
	name := strings.TrimSpace(tool.ParamString(params, "name", ""))
	if name == "" {
		name = strings.TrimSpace(tool.ParamString(params, "_entry_id", ""))
	}
	if name == "" {
		return fmt.Errorf("配置档名称不能为空")
	}
	existing, err := t.st.ListMockProfiles()
	if err != nil {
		return err
	}
	for i := range existing {
		if existing[i].Name == name {
			if err := t.st.DeleteMockProfile(existing[i].ID); err != nil {
				return err
			}
			sink.Log("ok", fmt.Sprintf("配置档「%s」已删除", name))
			sink.Toast("配置档已删除", true)
			sink.Refresh()
			return nil
		}
	}
	return fmt.Errorf("配置档「%s」不存在", name)
}

// actionProbe 执行 snmp_mock.py --probe <op>，结果打到日志。
func (t *Tool) actionProbe(op string) func(ctx context.Context, params map[string]any, sink tool.Sink) error {
	return func(ctx context.Context, params map[string]any, sink tool.Sink) error {
		host := strings.TrimSpace(tool.ParamString(params, "host", "127.0.0.1"))
		if host == "" || host == "0.0.0.0" {
			host = "127.0.0.1"
		}
		port := strings.TrimSpace(tool.ParamString(params, "port", "1161"))
		community := strings.TrimSpace(tool.ParamString(params, "community", "public"))
		probeOid := strings.TrimSpace(tool.ParamString(params, "probe_oid", "1.3.6.1.2.1.1.1.0"))
		maxRep := strings.TrimSpace(tool.ParamString(params, "max_repetitions", "10"))
		if maxRep == "" {
			maxRep = "10"
		}
		py, err := appinit.ResolvePython(t.st, t.root)
		if err != nil {
			return err
		}
		script := filepath.Join(t.root, "python", "snmp_mock.py")
		args := []string{script, "--probe", op, "--host", host, "--port", port, "--community", community,
			"--probe-oid", probeOid, "--max-repetitions", maxRep}
		sink.Log("info", fmt.Sprintf("执行测试: %s %s:%s community=%s oid=%s", strings.ToUpper(op), host, port, community, probeOid))

		var last proc.Event
		gotAny := false
		p, err := proc.Start(ctx, proc.Options{
			Program: py, Args: args, Dir: t.root,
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
			return fmt.Errorf("探测无输出（目标无响应或地址/端口/团体字错误）")
		}
		if evName, _ := last["event"].(string); evName == "bad_line" {
			return fmt.Errorf("探测输出不是合法 JSON: %v", last["raw"])
		}
		pretty, _ := json.MarshalIndent(last, "", "  ")
		ok := true
		if v, exists := last["ok"]; exists {
			if b, isBool := v.(bool); isBool {
				ok = b
			}
		}
		level := "ok"
		if !ok {
			level = "error"
		}
		sink.Log(level, fmt.Sprintf("测试 %s 结果:\n%s", strings.ToUpper(op), string(pretty)))
		if ok {
			sink.Toast(fmt.Sprintf("%s 测试成功", strings.ToUpper(op)), true)
		} else {
			sink.Toast(fmt.Sprintf("%s 测试失败", strings.ToUpper(op)), false)
		}
		return nil
	}
}

// ---------- 列表数据源 / 详情回填 ----------

// sourceProfileEntries 列表卡片数据源：按名称 / 监听地址模糊过滤。
func (t *Tool) sourceProfileEntries(filter string) ([]tool.ProfileEntry, error) {
	profiles, err := t.st.ListMockProfiles()
	if err != nil {
		return nil, err
	}
	needle := strings.ToLower(strings.TrimSpace(filter))
	out := make([]tool.ProfileEntry, 0, len(profiles))
	for _, p := range profiles {
		addr := fmt.Sprintf("%s:%d", p.Host, p.Port)
		if needle != "" && !strings.Contains(strings.ToLower(p.Name), needle) && !strings.Contains(strings.ToLower(addr), needle) {
			continue
		}
		out = append(out, tool.ProfileEntry{
			ID:     p.Name,
			Title:  p.Name,
			Sub:    addr,
			Status: "idle",
			Meta: []string{
				"团体字 " + p.Community,
				fmt.Sprintf("OID %d", countJSONArray(p.IncludeOidsJSON)),
				fmt.Sprintf("对象 %d", countJSONArray(p.ObjectsJSON)),
			},
		})
	}
	return out, nil
}

// LoadEntry 按配置档名还原表单参数（实现 tool.ProfileLoader）。
func (t *Tool) LoadEntry(id string) (map[string]any, error) {
	profiles, err := t.st.ListMockProfiles()
	if err != nil {
		return nil, err
	}
	for _, p := range profiles {
		if p.Name != id {
			continue
		}
		var include []string
		_ = json.Unmarshal([]byte(p.IncludeOidsJSON), &include)
		var objects []map[string]any
		_ = json.Unmarshal([]byte(p.ObjectsJSON), &objects)
		objLines := make([]string, 0, len(objects))
		for _, o := range objects {
			if b, err := json.Marshal(o); err == nil {
				objLines = append(objLines, string(b))
			}
		}
		return map[string]any{
			"name":              p.Name,
			"host":              p.Host,
			"port":              fmt.Sprint(p.Port),
			"community":         p.Community,
			"task_id":           t.taskOptionLabel(p.TaskID),
			"include_oids":      strings.Join(include, "\n"),
			"table_rows":        fmt.Sprint(p.TableRows),
			"auto_system_group": p.AutoSystemGroup,
			"objects":           strings.Join(objLines, "\n"),
		}, nil
	}
	return nil, fmt.Errorf("配置档「%s」不存在", id)
}

// taskOptionLabel 把任务 ID 还原为枚举选项文本（与 taskOptions 格式一致）。
func (t *Tool) taskOptionLabel(taskID int64) string {
	if taskID == 0 {
		return "0 · 不绑定任务"
	}
	tasks, _, err := t.st.ListParseTasks("", 1, 200)
	if err == nil {
		for _, tk := range tasks {
			if tk.ID == taskID {
				name := tk.SourcePath
				if len(name) > 60 {
					name = "…" + name[len(name)-59:]
				}
				return fmt.Sprintf("%d · %s", tk.ID, name)
			}
		}
	}
	return fmt.Sprintf("%d · 任务", taskID)
}

// taskOptions 动态枚举：解析任务（含「不绑定任务」）。
func (t *Tool) taskOptions() []string {
	out := []string{"0 · 不绑定任务"}
	tasks, _, err := t.st.ListParseTasks("", 1, 200)
	if err != nil {
		return out
	}
	for _, tk := range tasks {
		name := tk.SourcePath
		if len(name) > 60 {
			name = "…" + name[len(name)-59:]
		}
		out = append(out, fmt.Sprintf("%d · %s", tk.ID, name))
	}
	return out
}

// ---------- 参数辅助 ----------

func parseTaskID(v string) int64 {
	v = strings.TrimSpace(v)
	if i := strings.Index(v, " · "); i > 0 {
		v = v[:i]
	}
	n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func splitLines(s string) []string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line != "" {
			out = append(out, line)
		}
	}
	if out == nil {
		return []string{}
	}
	return out
}

// parseObjects 解析「每行一条 JSON」的手动对象文本为 mock_objects 数组。
func parseObjects(s string) ([]map[string]any, error) {
	out := []map[string]any{}
	for i, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			return nil, fmt.Errorf("objects 第 %d 行不是合法 JSON: %v", i+1, err)
		}
		out = append(out, m)
	}
	return out, nil
}

func normalizeObjectsJSON(s string) string {
	objs, err := parseObjects(s)
	if err != nil {
		return "[]"
	}
	b, _ := json.Marshal(objs)
	return string(b)
}

func countJSONArray(s string) int {
	var arr []any
	if json.Unmarshal([]byte(s), &arr) != nil {
		return 0
	}
	return len(arr)
}

var (
	_ tool.Tool          = (*Tool)(nil)
	_ tool.Lifecycle     = (*Tool)(nil)
	_ tool.ProfileLoader = (*Tool)(nil)
)

package ipmi

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"it-ops-tookits/internal/appinit"
	"it-ops-tookits/internal/builtin/syslog"
	"it-ops-tookits/internal/model"
	"it-ops-tookits/internal/proc"
	"it-ops-tookits/internal/store"
	"it-ops-tookits/internal/tool"
)

// MockTool 是内置工具「IPMI Mock」：传感器状态机模拟 + 导出 sdr.csv/sensors.json + syslog 告警联动 + 配置档。
type MockTool struct {
	st   *store.Store
	root string

	runMu sync.Mutex
	curP  *proc.Proc
	state string // stopped | starting | running:<pid>
}

// NewMockTool 创建 IPMI Mock 工具。
func NewMockTool(st *store.Store, projectRoot string) *MockTool {
	return &MockTool{st: st, root: projectRoot, state: "stopped"}
}

// 传感器清单文本的默认值（列序：名称 | 类型 | 单位 | 初值 | 策略 | step | range | warn | crit | hysteresis）。
const defaultSensorsText = "CPU0 Temp | temperature | degrees C | 45 | sine | 1 | 38-62 | 60 | 65 | 2\n" +
	"Fan 1 | fan | RPM | 5200 | sine | 1 | 4800-6100 | - | - | 0\n" +
	"PSU1 Temp | temperature | degrees C | 40 | alert-toggle | 5 | 30-60 | 55 | 70 | 2"

func facilityOptions() []string {
	out := make([]string, 0, 24)
	for i := 0; i < 24; i++ {
		out = append(out, fmt.Sprintf("%d · %s", i, syslog.FacilityName(i)))
	}
	return out
}

func severityOptions() []string {
	out := make([]string, 0, 8)
	for i := 0; i < 8; i++ {
		out = append(out, fmt.Sprintf("%d · %s", i, syslog.SeverityName(i)))
	}
	return out
}

// enumInt 解析 "23 · local7" / "23" → 23；非法返回 def。
func enumInt(v string, def int) int {
	v = strings.TrimSpace(v)
	if i := strings.Index(v, " · "); i > 0 {
		v = v[:i]
	}
	if i := strings.IndexAny(v, " ·"); i > 0 {
		v = v[:i]
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return def
	}
	return n
}

// Descriptor 工具描述。
func (t *MockTool) Descriptor() tool.Descriptor {
	return tool.Descriptor{
		ID:    MockToolID,
		Group: tool.GroupMock,
		Name:  "IPMI Mock",
		Icon:  "ipmi",
		Kind:  "builtin",
		Order: 3,
		Pages: []tool.Page{
			{
				ID:    "console",
				Title: "IPMI Mock",
				Views: []tool.ViewSpec{
					{
						ID: "mock-form", Kind: tool.ViewForm, Title: "模拟配置（传感器状态机）",
						Form: &tool.FormSpec{
							Note: "v1 不做 RMCP+/IPMI-over-LAN 协议仿真：按 tick 推进传感器读数（fixed / increment / random / sine / alert-toggle），越限与恢复（仅状态迁移）写实时日志并转发 syslog，同时持续覆盖导出 sdr.csv 与 sensors.json。",
							Fields: []tool.Field{
								{Key: "name", Label: "配置档名称", Kind: "text", Default: "default"},
								{Key: "hostname", Label: "告警主机名（host=）", Kind: "text", Default: "bmc-mock-01"},
								{Key: "tick", Label: "刷新周期 tick（秒）", Kind: "text", Default: "1.0"},
								{Key: "seed", Label: "随机种子（-1 = 不固定）", Kind: "text", Default: "42"},
								{Key: "duration", Label: "持续秒数（0 = 一直运行）", Kind: "text", Default: "0"},
								{Key: "export_dir", Label: "导出目录（相对项目根）", Kind: "text", Default: "exports/ipmi-mock"},
								{Key: "export_csv", Label: "导出 sdr.csv", Kind: "bool", Default: "true"},
								{Key: "export_json", Label: "导出 sensors.json", Kind: "bool", Default: "true"},
								{Key: "syslog_enabled", Label: "越限告警转发 syslog", Kind: "bool", Default: "true"},
								{Key: "syslog_host", Label: "syslog 目标地址", Kind: "text", Default: "127.0.0.1"},
								{Key: "syslog_port", Label: "syslog 目标端口", Kind: "text", Default: "514", Hint: "可填 1514 等非特权端口，并用 syslog_test.py 接收验证"},
								{Key: "syslog_transport", Label: "syslog 传输", Kind: "enum", Options: []string{"udp", "tcp"}, Default: "udp"},
								{Key: "facility", Label: "syslog Facility", Kind: "enum", Options: facilityOptions(), Default: "23 · local7"},
								{Key: "severity", Label: "告警 Severity", Kind: "enum", Options: severityOptions(), Default: "3 · err"},
								{Key: "sensors", Label: "传感器清单（每行：名称 | 类型 | 单位 | 初值 | 策略 | step | range | warn | crit | hysteresis）", Kind: "textarea",
									Default: defaultSensorsText,
									Hint:    "策略可选 fixed / increment / random / sine / alert-toggle；warn、crit 填 - 表示无阈值；range 形如 38-62；后 9 列均可省略（用默认值）"},
							},
							Buttons: []tool.Button{
								{ActionID: "start", Label: "启动模拟", Primary: true},
								{ActionID: "stop", Label: "停止", Danger: true},
								{ActionID: "save_profile", Label: "保存配置档"},
								{ActionID: "delete_profile", Label: "删除配置档"},
								{ActionID: "probe", Label: "自检（跑 1 tick 写导出文件）"},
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
								{ActionID: "probe", Label: "自检", LoadEntry: true},
								{ActionID: "stop", Label: "停止"},
								{ActionID: "delete_profile", Label: "删除", Danger: true},
							},
						},
					},
					{
						ID: "mock-log", Kind: tool.ViewLog, Title: "实时值 / 告警日志",
						Log: &tool.LogSpec{Title: "实时值 / 告警日志"},
					},
				},
			},
		},
	}
}

// Actions 动作清单。
func (t *MockTool) Actions() []tool.Action {
	return []tool.Action{
		{ID: "start", Label: "启动模拟", PageID: "console", LongRunning: true, Run: t.Start},
		{ID: "stop", Label: "停止", PageID: "console", Run: t.actionStop},
		{ID: "save_profile", Label: "保存配置档", PageID: "console", Run: t.actionSaveProfile},
		{ID: "delete_profile", Label: "删除配置档", PageID: "console", Run: t.actionDeleteProfile},
		{ID: "probe", Label: "自检", PageID: "console", Run: t.actionProbe},
	}
}

// ---------- 配置构建 ----------

// parseSensorLine 解析一行传感器清单（10 列，后 9 列可省）。
func parseSensorLine(line string) (map[string]any, error) {
	parts := strings.Split(line, "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	get := func(i int) string {
		if i < len(parts) {
			return parts[i]
		}
		return ""
	}
	name := get(0)
	if name == "" {
		return nil, fmt.Errorf("传感器名称为空")
	}
	spec := map[string]any{
		"name":             name,
		"type":             get(1),
		"units":            get(2),
		"strategy":         "fixed",
		"step":             1,
		"alert_hysteresis": 0.0,
	}
	if v := get(3); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return nil, fmt.Errorf("传感器 %q 初值不是数字: %q", name, v)
		}
		spec["value"] = f
	} else {
		spec["value"] = 0.0
	}
	if st := strings.ToLower(get(4)); st != "" {
		switch st {
		case "fixed", "increment", "random", "sine", "alert-toggle":
			spec["strategy"] = st
		default:
			return nil, fmt.Errorf("传感器 %q 策略非法: %q（可选 fixed/increment/random/sine/alert-toggle）", name, get(4))
		}
	}
	if v := get(5); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return nil, fmt.Errorf("传感器 %q 的 step 需为正整数: %q", name, v)
		}
		spec["step"] = n
	}
	if r := get(6); r != "" && r != "-" {
		segs := strings.SplitN(r, "-", 2)
		if len(segs) == 2 {
			lo, e1 := strconv.ParseFloat(strings.TrimSpace(segs[0]), 64)
			hi, e2 := strconv.ParseFloat(strings.TrimSpace(segs[1]), 64)
			if e1 != nil || e2 != nil || lo >= hi {
				return nil, fmt.Errorf("传感器 %q 的 range 需形如 38-62 且下限 < 上限: %q", name, r)
			}
			spec["range"] = []float64{lo, hi}
		} else {
			return nil, fmt.Errorf("传感器 %q 的 range 需形如 38-62: %q", name, r)
		}
	}
	th := map[string]float64{}
	for i, key := range []string{"warn", "crit"} {
		v := get(7 + i)
		if v == "" || v == "-" || strings.EqualFold(v, "na") {
			continue
		}
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return nil, fmt.Errorf("传感器 %q 的 %s 阈值不是数字: %q", name, key, v)
		}
		th[key] = f
	}
	spec["thresholds"] = th
	if h := get(9); h != "" && h != "-" {
		f, err := strconv.ParseFloat(h, 64)
		if err != nil || f < 0 {
			return nil, fmt.Errorf("传感器 %q 的 hysteresis 需为非负数: %q", name, h)
		}
		spec["alert_hysteresis"] = f
	}
	return spec, nil
}

// parseSensorsText 解析多行传感器清单。
func parseSensorsText(text string) ([]map[string]any, error) {
	out := []map[string]any{}
	for i, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		spec, err := parseSensorLine(line)
		if err != nil {
			return nil, fmt.Errorf("sensors 第 %d 行: %v", i+1, err)
		}
		out = append(out, spec)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("至少需要一个传感器")
	}
	return out, nil
}

// buildMockDoc 把表单参数归一化为完整配置文档 {"hostname", "sim", "syslog", "sensors"}。
func buildMockDoc(params map[string]any) (map[string]any, error) {
	hostname := strings.TrimSpace(tool.ParamString(params, "hostname", "bmc-mock-01"))
	if hostname == "" {
		hostname = "bmc-mock-01"
	}
	tick, err := strconv.ParseFloat(strings.TrimSpace(tool.ParamString(params, "tick", "1.0")), 64)
	if err != nil || tick <= 0 || tick > 3600 {
		return nil, fmt.Errorf("刷新周期 tick 需为 (0, 3600] 之间的秒数")
	}
	seed, err := strconv.Atoi(strings.TrimSpace(tool.ParamString(params, "seed", "42")))
	if err != nil {
		return nil, fmt.Errorf("随机种子需为整数（-1 表示不固定）")
	}
	duration, err := strconv.ParseFloat(strings.TrimSpace(tool.ParamString(params, "duration", "0")), 64)
	if err != nil || duration < 0 {
		return nil, fmt.Errorf("持续秒数需为非负数（0 = 一直运行）")
	}
	exportDir := strings.TrimSpace(tool.ParamString(params, "export_dir", "exports/ipmi-mock"))
	if exportDir == "" {
		exportDir = "exports/ipmi-mock"
	}
	syslogHost := strings.TrimSpace(tool.ParamString(params, "syslog_host", "127.0.0.1"))
	if syslogHost == "" {
		syslogHost = "127.0.0.1"
	}
	syslogPort, err := strconv.Atoi(strings.TrimSpace(tool.ParamString(params, "syslog_port", "514")))
	if err != nil || syslogPort <= 0 || syslogPort > 65535 {
		return nil, fmt.Errorf("syslog 端口需为 1-65535 的整数")
	}
	transport := strings.TrimSpace(tool.ParamString(params, "syslog_transport", "udp"))
	if transport != "udp" && transport != "tcp" {
		transport = "udp"
	}
	facility := enumInt(tool.ParamString(params, "facility", "23"), 23)
	if facility < 0 || facility > 23 {
		return nil, fmt.Errorf("facility 需为 0-23")
	}
	severity := enumInt(tool.ParamString(params, "severity", "3"), 3)
	if severity < 0 || severity > 7 {
		return nil, fmt.Errorf("severity 需为 0-7")
	}
	sensors, err := parseSensorsText(tool.ParamString(params, "sensors", defaultSensorsText))
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"hostname": hostname,
		"sim": map[string]any{
			"tick": tick, "seed": seed, "duration": duration, "export_dir": exportDir,
			"export_csv":  tool.ParamBool(params, "export_csv", true),
			"export_json": tool.ParamBool(params, "export_json", true),
		},
		"syslog": map[string]any{
			"enabled": tool.ParamBool(params, "syslog_enabled", true),
			"host":    syslogHost, "port": syslogPort, "transport": transport,
			"facility": facility, "severity": severity,
		},
		"sensors": sensors,
	}, nil
}

// writeTmpConfig 把 doc 的 sim/syslog/sensors 写入临时 JSON 文件（供 --config-json）。
func writeTmpConfig(doc map[string]any, prefix string) (path string, cleanup func(), err error) {
	cfg := map[string]any{"sim": doc["sim"], "syslog": doc["syslog"], "sensors": doc["sensors"]}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return "", nil, err
	}
	tmp := filepath.Join(os.TempDir(), fmt.Sprintf("%s-%d-%d.json", prefix, os.Getpid(), time.Now().UnixNano()))
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return "", nil, fmt.Errorf("写临时配置失败: %w", err)
	}
	return tmp, func() { _ = os.Remove(tmp) }, nil
}

// ---------- Lifecycle 接口 ----------

// Start 启动 ipmi_mock.py --ndjson（阻塞直到进程退出或被停止）。
func (t *MockTool) Start(ctx context.Context, params map[string]any, sink tool.Sink) error {
	doc, err := buildMockDoc(params)
	if err != nil {
		sink.Log("error", "配置错误: "+err.Error())
		return err
	}
	sim := doc["sim"].(map[string]any)
	sysl := doc["syslog"].(map[string]any)
	sensors := doc["sensors"].([]map[string]any)
	hostname := doc["hostname"].(string)
	// duration 通过 CLI --duration 传入（python 的 run 只读 args.duration）
	tmp, cleanup, err := writeTmpConfig(doc, "itops-ipmi-mock")
	if err != nil {
		return err
	}
	defer cleanup()

	py, err := appinit.ResolvePython(t.st, t.root)
	if err != nil {
		sink.Log("error", err.Error())
		return err
	}
	script := filepath.Join(t.root, "python", "ipmi_mock.py")
	if _, err := os.Stat(script); err != nil {
		return fmt.Errorf("未找到 ipmi_mock.py: %s", script)
	}
	sink.Log("info", fmt.Sprintf("配置：host=%s tick=%vs seed=%v 传感器=%d 个 导出=%v（csv=%v json=%v） syslog联动=%v（%v:%v/%v）",
		hostname, sim["tick"], sim["seed"], len(sensors), sim["export_dir"], sim["export_csv"], sim["export_json"],
		sysl["enabled"], sysl["host"], sysl["port"], sysl["transport"]))

	args := []string{script, "--config-json", tmp, "--ndjson", "--root", t.root, "--hostname", hostname}
	if d, _ := sim["duration"].(float64); d > 0 {
		args = append(args, "--duration", strconv.FormatFloat(d, 'f', -1, 64))
	}

	t.setProc(nil, "starting")
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	snaps, alerts := 0, 0
	lastSnapLog := time.Time{}
	p, err := proc.Start(runCtx, proc.Options{
		Program: py,
		Args:    args,
		Dir:     t.root,
		Env:     []string{"PYTHONIOENCODING=utf-8", "PYTHONUTF8=1"},
	}, func(ev proc.Event) {
		name, _ := ev["event"].(string)
		switch name {
		case "started":
			sink.Status(fmt.Sprintf("运行中 %v 个传感器，导出 %v", ev["sensors"], ev["export_dir"]))
			sink.Log("ok", fmt.Sprintf("IPMI Mock 已启动：%v 个传感器，tick=%vs，导出目录 %v，syslog 联动=%v（%v）",
				ev["sensors"], ev["tick"], ev["export_dir"], ev["syslog"], ev["syslog_target"]))
		case "snapshot":
			snaps++
			// 节流：每 500ms 最多打一行实时值（tick 很快时不刷屏），状态文字每 tick 都更新
			now := time.Now()
			if arr, ok := ev["sensors"].([]any); ok && (lastSnapLog.IsZero() || now.Sub(lastSnapLog) >= 500*time.Millisecond) {
				lastSnapLog = now
				parts := make([]string, 0, len(arr))
				level := "info"
				for _, item := range arr {
					m, ok := item.(map[string]any)
					if !ok {
						continue
					}
					st := anyStr(m["status"])
					units := anyStr(m["units"])
					parts = append(parts, fmt.Sprintf("%s=%s %s %s", anyStr(m["name"]), anyStr(m["value"]), units, st))
					if st != "ok" {
						level = "warn"
					}
				}
				sink.Log(level, fmt.Sprintf("tick=%v | %s", ev["tick"], strings.Join(parts, " | ")))
			}
			sink.Status(fmt.Sprintf("运行中 tick=%v 告警=%d", ev["tick"], alerts))
		case "alert":
			alerts++
			sink.Log("alert", fmt.Sprintf("越限告警 %v：%v → %v（读数 %v，%v） %v",
				ev["sensor"], ev["from"], ev["to"], ev["value"], ev["status"], ev["msg"]))
		case "error":
			sink.Log("error", fmt.Sprint(ev["error"]))
		case "stopped":
			sink.Log("info", fmt.Sprintf("IPMI Mock 结束：reason=%v ticks=%v alerts=%v", ev["reason"], ev["ticks"], ev["alerts"]))
		default:
			if raw, ok := ev["raw"]; ok {
				sink.Log("warn", fmt.Sprintf("非事件输出行: %v", raw))
			} else if b, mErr := json.Marshal(ev); mErr == nil {
				sink.Log("info", string(b))
			}
		}
	})
	if err != nil {
		t.setProc(nil, "stopped")
		sink.Log("error", "启动 IPMI Mock 失败: "+err.Error())
		return err
	}
	t.setProc(p, fmt.Sprintf("running:%d", p.PID()))
	waitErr := p.Wait()
	t.setProc(nil, "stopped")

	if p.Killed() || ctx.Err() != nil {
		sink.Status(fmt.Sprintf("已停止（tick=%d 告警=%d）", snaps, alerts))
		sink.Log("warn", fmt.Sprintf("IPMI Mock 已停止（共 %d 个 tick，%d 次告警）", snaps, alerts))
		sink.Toast("IPMI Mock 已停止", true)
		return nil
	}
	if waitErr != nil {
		msg := fmt.Sprintf("IPMI Mock 进程退出（exit=%d）: %s", p.ExitCode(), proc.TailText(strings.TrimSpace(p.StderrTail()), 300))
		sink.Status("已停止")
		sink.Log("error", msg)
		sink.Toast("IPMI Mock 异常退出", false)
		return fmt.Errorf("%s", msg)
	}
	sink.Status(fmt.Sprintf("已结束（%d 个 tick，%d 次告警）", snaps, alerts))
	sink.Log("ok", fmt.Sprintf("IPMI Mock 正常结束（共 %d 个 tick，%d 次告警）", snaps, alerts))
	sink.Toast(fmt.Sprintf("模拟结束：%d tick / %d 告警", snaps, alerts), true)
	return nil
}

// Stop 停止 ipmi_mock.py 进程树。
func (t *MockTool) Stop() error {
	t.runMu.Lock()
	p := t.curP
	t.runMu.Unlock()
	if p == nil {
		return nil
	}
	return p.Stop()
}

// Status 返回 "running:<pid>" | "stopped" | "starting"。
func (t *MockTool) Status() string {
	t.runMu.Lock()
	defer t.runMu.Unlock()
	return t.state
}

func (t *MockTool) setProc(p *proc.Proc, state string) {
	t.runMu.Lock()
	t.curP = p
	t.state = state
	t.runMu.Unlock()
}

// actionStop 停止动作。
func (t *MockTool) actionStop(ctx context.Context, params map[string]any, sink tool.Sink) error {
	if err := t.Stop(); err != nil {
		return err
	}
	sink.Log("warn", "已请求停止 IPMI Mock")
	return nil
}

// actionSaveProfile 保存配置档（tool_profiles，tool_id=ipmi-mock，同名更新）。
func (t *MockTool) actionSaveProfile(ctx context.Context, params map[string]any, sink tool.Sink) error {
	name := strings.TrimSpace(tool.ParamString(params, "name", ""))
	if name == "" {
		return fmt.Errorf("配置档名称不能为空")
	}
	doc, err := buildMockDoc(params)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	p := &model.ToolProfile{ToolID: MockToolID, Name: name, ConfigJSON: string(raw)}
	existing, err := t.st.ListToolProfiles(MockToolID)
	if err != nil {
		return err
	}
	for i := range existing {
		if existing[i].Name == name {
			p.ID = existing[i].ID
			break
		}
	}
	id, err := t.st.SaveToolProfile(p)
	if err != nil {
		return err
	}
	sink.Log("ok", fmt.Sprintf("配置档「%s」已保存（id=%d）", name, id))
	sink.Toast("配置档已保存", true)
	sink.Refresh()
	return nil
}

// actionDeleteProfile 按名称删除配置档（行内动作优先用 _entry_id）。
func (t *MockTool) actionDeleteProfile(ctx context.Context, params map[string]any, sink tool.Sink) error {
	name := strings.TrimSpace(tool.ParamString(params, "name", ""))
	if name == "" {
		name = strings.TrimSpace(tool.ParamString(params, "_entry_id", ""))
	}
	if name == "" {
		return fmt.Errorf("配置档名称不能为空")
	}
	existing, err := t.st.ListToolProfiles(MockToolID)
	if err != nil {
		return err
	}
	for i := range existing {
		if existing[i].Name == name {
			if err := t.st.DeleteToolProfile(MockToolID, existing[i].ID); err != nil {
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

// actionProbe 自检：ipmi_mock.py --probe（跑 1 个 tick 写导出文件并校验）。
func (t *MockTool) actionProbe(ctx context.Context, params map[string]any, sink tool.Sink) error {
	doc, err := buildMockDoc(params)
	if err != nil {
		return err
	}
	tmp, cleanup, err := writeTmpConfig(doc, "itops-ipmi-probe")
	if err != nil {
		return err
	}
	defer cleanup()
	py, err := appinit.ResolvePython(t.st, t.root)
	if err != nil {
		return err
	}
	script := filepath.Join(t.root, "python", "ipmi_mock.py")
	sink.Log("info", "执行自检：ipmi_mock.py --probe（跑 1 tick 校验导出文件）")
	var last proc.Event
	gotAny := false
	p, err := proc.Start(ctx, proc.Options{
		Program: py,
		Args:    []string{script, "--config-json", tmp, "--probe", "--root", t.root, "--hostname", doc["hostname"].(string)},
		Dir:     t.root,
		Env:     []string{"PYTHONIOENCODING=utf-8", "PYTHONUTF8=1"},
	}, func(ev proc.Event) {
		last = ev
		gotAny = true
	})
	if err != nil {
		return fmt.Errorf("启动自检失败: %w", err)
	}
	_ = p.Wait()
	if !gotAny || last == nil {
		return fmt.Errorf("自检无输出: %s", proc.TailText(strings.TrimSpace(p.StderrTail()), 300))
	}
	if evName, _ := last["event"].(string); evName == "bad_line" {
		return fmt.Errorf("自检输出不是合法 JSON: %v", last["raw"])
	}
	ok := false
	if b, isBool := last["ok"].(bool); isBool {
		ok = b
	}
	pretty, _ := json.MarshalIndent(last, "", "  ")
	if ok {
		sink.Log("ok", fmt.Sprintf("自检通过:\n%s", string(pretty)))
		sink.Toast("IPMI Mock 自检通过", true)
	} else {
		sink.Log("error", fmt.Sprintf("自检失败:\n%s", string(pretty)))
		sink.Toast("IPMI Mock 自检失败", false)
	}
	return nil
}

// ---------- 列表数据源 / 详情回填 ----------

type savedMockDoc struct {
	Hostname string `json:"hostname"`
	Sim      struct {
		Tick       float64 `json:"tick"`
		Seed       int     `json:"seed"`
		Duration   float64 `json:"duration"`
		ExportDir  string  `json:"export_dir"`
		ExportCSV  bool    `json:"export_csv"`
		ExportJSON bool    `json:"export_json"`
	} `json:"sim"`
	Syslog struct {
		Enabled   bool   `json:"enabled"`
		Host      string `json:"host"`
		Port      int    `json:"port"`
		Transport string `json:"transport"`
		Facility  int    `json:"facility"`
		Severity  int    `json:"severity"`
	} `json:"syslog"`
	Sensors []map[string]any `json:"sensors"`
}

func parseSavedMockDoc(cfgJSON string) savedMockDoc {
	var m savedMockDoc
	_ = json.Unmarshal([]byte(cfgJSON), &m)
	return m
}

// sourceProfileEntries 列表卡片数据源：按名称 / 主机名模糊过滤。
func (t *MockTool) sourceProfileEntries(filter string) ([]tool.ProfileEntry, error) {
	profiles, err := t.st.ListToolProfiles(MockToolID)
	if err != nil {
		return nil, err
	}
	needle := strings.ToLower(strings.TrimSpace(filter))
	out := make([]tool.ProfileEntry, 0, len(profiles))
	for _, p := range profiles {
		m := parseSavedMockDoc(p.ConfigJSON)
		if needle != "" && !strings.Contains(strings.ToLower(p.Name), needle) && !strings.Contains(strings.ToLower(m.Hostname), needle) {
			continue
		}
		out = append(out, tool.ProfileEntry{
			ID:     p.Name,
			Title:  p.Name,
			Sub:    m.Hostname,
			Status: "idle",
			Meta: []string{
				fmt.Sprintf("tick %v", m.Sim.Tick),
				fmt.Sprintf("传感器 %d", len(m.Sensors)),
				m.Sim.ExportDir,
			},
		})
	}
	return out, nil
}

// LoadEntry 按配置档名还原表单参数（实现 tool.ProfileLoader）。
func (t *MockTool) LoadEntry(id string) (map[string]any, error) {
	profiles, err := t.st.ListToolProfiles(MockToolID)
	if err != nil {
		return nil, err
	}
	for _, p := range profiles {
		if p.Name != id {
			continue
		}
		m := parseSavedMockDoc(p.ConfigJSON)
		lines := make([]string, 0, len(m.Sensors))
		for _, spec := range m.Sensors {
			lines = append(lines, sensorLineText(spec))
		}
		return map[string]any{
			"name":             p.Name,
			"hostname":         m.Hostname,
			"tick":             formatFloatStr(m.Sim.Tick),
			"seed":             fmt.Sprint(m.Sim.Seed),
			"duration":         formatFloatStr(m.Sim.Duration),
			"export_dir":       m.Sim.ExportDir,
			"export_csv":       m.Sim.ExportCSV,
			"export_json":      m.Sim.ExportJSON,
			"syslog_enabled":   m.Syslog.Enabled,
			"syslog_host":      m.Syslog.Host,
			"syslog_port":      fmt.Sprint(m.Syslog.Port),
			"syslog_transport": m.Syslog.Transport,
			"facility":         fmt.Sprintf("%d · %s", m.Syslog.Facility, syslog.FacilityName(m.Syslog.Facility)),
			"severity":         fmt.Sprintf("%d · %s", m.Syslog.Severity, syslog.SeverityName(m.Syslog.Severity)),
			"sensors":          strings.Join(lines, "\n"),
		}, nil
	}
	return nil, fmt.Errorf("配置档「%s」不存在", id)
}

// sensorLineText 把归一化传感器规格还原为表单的 10 列文本行。
func sensorLineText(spec map[string]any) string {
	get := func(k string) string {
		if v, ok := spec[k]; ok {
			return fmt.Sprint(v)
		}
		return ""
	}
	rng := "-"
	if r, ok := spec["range"].([]any); ok && len(r) == 2 {
		rng = fmt.Sprintf("%v-%v", r[0], r[1])
	}
	warn, crit := "-", "-"
	if th, ok := spec["thresholds"].(map[string]any); ok {
		if v, ok := th["warn"]; ok {
			warn = fmt.Sprint(v)
		}
		if v, ok := th["crit"]; ok {
			crit = fmt.Sprint(v)
		}
	}
	return strings.Join([]string{
		get("name"), get("type"), get("units"), get("value"),
		get("strategy"), get("step"), rng, warn, crit, get("alert_hysteresis"),
	}, " | ")
}

func formatFloatStr(v float64) string {
	if v == 0 {
		return "0"
	}
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", v), "0"), ".")
}

var (
	_ tool.Tool          = (*MockTool)(nil)
	_ tool.Lifecycle     = (*MockTool)(nil)
	_ tool.ProfileLoader = (*MockTool)(nil)
)

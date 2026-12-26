package ipmi

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"it-ops-tookits/internal/store"
	"it-ops-tookits/internal/tool"
)

type memSink struct {
	mu     sync.Mutex
	logs   []string
	toasts []string
	status string
	refres int
}

func (s *memSink) Log(level, line string) {
	s.mu.Lock()
	s.logs = append(s.logs, level+"|"+line)
	s.mu.Unlock()
}
func (s *memSink) Progress(cur, total int)                 {}
func (s *memSink) Table(columns []string, rows [][]string) {}
func (s *memSink) Toast(msg string, ok bool) {
	s.mu.Lock()
	s.toasts = append(s.toasts, msg)
	s.mu.Unlock()
}
func (s *memSink) Refresh() {
	s.mu.Lock()
	s.refres++
	s.mu.Unlock()
}
func (s *memSink) Status(text string) {
	s.mu.Lock()
	s.status = text
	s.mu.Unlock()
}
func (s *memSink) Backfill(params map[string]any) {}
func (s *memSink) allLogs() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.logs, "\n")
}

func projectRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "python", "ipmi_parse.py")); err != nil {
		t.Fatalf("未找到 python/ipmi_parse.py（root=%s）: %v", root, err)
	}
	return root
}

func newTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func actionByID(t *testing.T, acts []tool.Action, id string) tool.Action {
	t.Helper()
	for _, a := range acts {
		if a.ID == id {
			return a
		}
	}
	t.Fatalf("未找到动作 %q", id)
	return tool.Action{}
}

// TestParseFakeSamples 用 --fake-output 跑通四类命令解析（sensor 8 / sel 4 / selinfo 5 / fru 13 = 30 条）。
func TestParseFakeSamples(t *testing.T) {
	root := projectRoot(t)
	st := newTestStore(t)
	tl := NewParseTool(st, root)
	sink := &memSink{}

	act := actionByID(t, tl.Actions(), "start")
	params := map[string]any{"mode": "local", "fake_output": `tests\ipmitool_samples`}
	if err := act.Run(context.Background(), params, sink); err != nil {
		t.Fatalf("actionStart 失败: %v\nlogs:\n%s", err, sink.allLogs())
	}
	runs, n, err := st.ListToolRuns(ParseToolID, 1, 10)
	if err != nil || n != 1 {
		t.Fatalf("期望 1 条运行记录，得到 %d (%v)", n, err)
	}
	r := runs[0]
	if r.Status != "success" || r.Total != 30 || r.Failed != 0 {
		t.Fatalf("运行记录不符: %+v", r)
	}
	logs := sink.allLogs()
	for _, want := range []string{"传感器：8 条", "SEL 事件：4 条", "SEL 信息：5 条", "FRU：13 条", "采集完成"} {
		if !strings.Contains(logs, want) {
			t.Errorf("日志缺少 %q:\n%s", want, logs)
		}
	}

	// 全部：30 行
	rows, total, err := tl.sourceRecords(1, "")
	if err != nil || total != 30 || len(rows) != 30 {
		t.Fatalf("期望 30 行，得到 total=%d rows=%d err=%v", total, len(rows), err)
	}
	// 类型过滤：sensor 8 行
	tl.setQuery(0, KindSensor, "")
	rows, total, _ = tl.sourceRecords(1, "")
	if total != 8 || len(rows) != 8 {
		t.Fatalf("sensor 过滤期望 8 行，得到 total=%d rows=%d", total, len(rows))
	}
	var foundCPU0 bool
	for _, row := range rows {
		if row[0] == "传感器" && row[1] == "CPU0 Temp" && row[2] == "45" && row[3] == "degrees C" && row[4] == "ok" {
			foundCPU0 = true
		}
	}
	if !foundCPU0 {
		t.Errorf("未找到 CPU0 Temp=45 degrees C ok: %v", rows)
	}
	// 关键字过滤：Fan（应命中 Fan 1 / Fan 2 两条传感器；kind 仍为 sensor）
	rows, total, _ = tl.sourceRecords(1, "Fan")
	if total != 2 || len(rows) != 2 {
		t.Fatalf("关键字 Fan 期望 2 行，得到 total=%d rows=%v", total, rows)
	}
	// 全类型 + 关键字 "Power"（SEL 两条 "Power Supply ..." + FRU 一条 "Contoso Power" = 3 行）
	tl.setQuery(0, "全部", "")
	_, total, _ = tl.sourceRecords(1, "Power")
	if total != 3 {
		t.Fatalf("关键字 Power 期望 3 行（SEL×2 + FRU×1），得到 %d", total)
	}
	// 动作「查询」更新查询条件并刷新
	tl.setQuery(0, "全部", "")
	qSink := &memSink{}
	if err := actionByID(t, tl.Actions(), "query").Run(context.Background(), map[string]any{"kind": KindFru, "search": "Board"}, qSink); err != nil {
		t.Fatal(err)
	}
	_, total, _ = tl.sourceRecords(1, "")
	if total != 5 { // fru 中 Board* 记录：Builtin 设备 Board Mfg/Product/Serial 3 条 + PSU1 设备 Board Mfg/Product 2 条
		t.Fatalf("FRU + Board 期望 5 行，得到 %d", total)
	}
}

// TestParseArgsValidation 参数校验：bmc 缺 host、fake-output 目录不存在。
func TestParseArgsValidation(t *testing.T) {
	root := projectRoot(t)
	tl := NewParseTool(newTestStore(t), root)
	if _, _, err := tl.parseArgs(map[string]any{"mode": "bmc"}); err == nil {
		t.Error("bmc 模式缺少 host 应报错")
	}
	if _, _, err := tl.parseArgs(map[string]any{"mode": "local", "fake_output": `no_such_dir_xyz`}); err == nil {
		t.Error("fake_output 目录不存在应报错")
	}
	args, source, err := tl.parseArgs(map[string]any{"mode": "bmc", "host": "10.0.0.5", "user": "admin", "password": "calvin"})
	if err != nil {
		t.Fatalf("合法 bmc 参数不应报错: %v", err)
	}
	if source != "bmc://admin@10.0.0.5" {
		t.Errorf("source 不符: %q", source)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"--mode bmc", "--host 10.0.0.5", "--user admin", "--password calvin"} {
		if !strings.Contains(joined, want) {
			t.Errorf("args 缺少 %q: %s", want, joined)
		}
	}
	// 日志脱敏
	masked := strings.Join(maskArgs(args), " ")
	if strings.Contains(masked, "calvin") || !strings.Contains(masked, "--password ***") {
		t.Errorf("maskArgs 未脱敏密码: %s", masked)
	}
}

// TestParseProbeFake probe 动作在 fake-output 下返回 ok。
func TestParseProbeFake(t *testing.T) {
	root := projectRoot(t)
	tl := NewParseTool(newTestStore(t), root)
	sink := &memSink{}
	if err := tl.actionProbe(context.Background(), map[string]any{"mode": "local", "fake_output": `tests\ipmitool_samples`}, sink); err != nil {
		t.Fatalf("actionProbe 失败: %v\n%s", err, sink.allLogs())
	}
	if !strings.Contains(sink.allLogs(), "探测成功") {
		t.Errorf("期望探测成功日志:\n%s", sink.allLogs())
	}
}

// TestBuildMockDoc 传感器清单解析与校验。
func TestBuildMockDoc(t *testing.T) {
	doc, err := buildMockDoc(map[string]any{
		"name": "p1", "hostname": "bmc-01", "tick": "0.5", "seed": "7", "duration": "2",
		"export_dir": "exports/x", "export_csv": true, "export_json": true,
		"syslog_enabled": false, "syslog_host": "127.0.0.1", "syslog_port": "1514", "syslog_transport": "tcp",
		"facility": "23 · local7", "severity": "3 · err",
		"sensors": "CPU0 Temp | temperature | degrees C | 45 | sine | 1 | 38-62 | 60 | 65 | 2\nFan 1 | fan | RPM | 5200\nMinimal",
	})
	if err != nil {
		t.Fatalf("buildMockDoc: %v", err)
	}
	sensors := doc["sensors"].([]map[string]any)
	if len(sensors) != 3 {
		t.Fatalf("期望 3 个传感器: %+v", sensors)
	}
	s0 := sensors[0]
	if s0["name"] != "CPU0 Temp" || s0["strategy"] != "sine" || s0["step"] != 1 || s0["alert_hysteresis"] != 2.0 {
		t.Errorf("sensor[0] 不符: %+v", s0)
	}
	rng := s0["range"].([]float64)
	if rng[0] != 38 || rng[1] != 62 {
		t.Errorf("sensor[0] range 不符: %v", rng)
	}
	th := s0["thresholds"].(map[string]float64)
	if th["warn"] != 60 || th["crit"] != 65 {
		t.Errorf("sensor[0] thresholds 不符: %v", th)
	}
	s1 := sensors[1]
	if s1["strategy"] != "fixed" || s1["value"] != 5200.0 || len(s1["thresholds"].(map[string]float64)) != 0 {
		t.Errorf("sensor[1] 缺省值不符: %+v", s1)
	}
	if _, hasRange := s2Range(sensors[2]); hasRange {
		t.Errorf("Minimal 传感器不应带 range")
	}
	sim := doc["sim"].(map[string]any)
	if sim["tick"] != 0.5 || sim["seed"] != 7 || sim["duration"] != 2.0 || sim["export_csv"] != true {
		t.Errorf("sim 不符: %+v", sim)
	}
	sysl := doc["syslog"].(map[string]any)
	if sysl["enabled"] != false || sysl["port"] != 1514 || sysl["transport"] != "tcp" || sysl["facility"] != 23 || sysl["severity"] != 3 {
		t.Errorf("syslog 不符: %+v", sysl)
	}

	bad := []map[string]any{
		{"tick": "0", "sensors": "A"},
		{"tick": "abc", "sensors": "A"},
		{"syslog_port": "70000", "sensors": "A"},
		{"sensors": ""},
		{"sensors": " | temperature | C | 1"},
		{"sensors": "A | temperature | C | abc"},
		{"sensors": "A | temperature | C | 1 | bogus"},
		{"sensors": "A | t | C | 1 | sine | 1 | 62-38"},
		{"sensors": "A | t | C | 1 | sine | 0"},
		{"sensors": "A | t | C | 1 | sine | 1 | 30-60 | abc"},
	}
	for i, p := range bad {
		if _, err := buildMockDoc(p); err == nil {
			t.Errorf("bad[%d] 期望报错却通过: %+v", i, p)
		}
	}
}

func s2Range(m map[string]any) (any, bool) {
	v, ok := m["range"]
	return v, ok
}

// TestMockStartShort 启动 ipmi_mock.py 跑 0.4 秒（tick=0.01）→ 出现实时值日志、越限告警、正常结束；导出落到临时目录。
func TestMockStartShort(t *testing.T) {
	root := projectRoot(t)
	st := newTestStore(t)
	tl := NewMockTool(st, root)
	sink := &memSink{}
	expDir := filepath.Join(t.TempDir(), "ipmi-mock-out")
	params := map[string]any{
		"name": "t1", "hostname": "bmc-test", "tick": "0.01", "seed": "42", "duration": "0.5",
		"export_dir": expDir, "export_csv": true, "export_json": true,
		"syslog_enabled": false, "syslog_host": "127.0.0.1", "syslog_port": "1514", "syslog_transport": "udp",
		"facility": "23 · local7", "severity": "3 · err",
		"sensors": "CPU0 Temp | temperature | degrees C | 55 | sine | 1 | 55-66 | 60 | 65 | 2\n" +
			"PSU1 Temp | temperature | degrees C | 40 | alert-toggle | 5 | 30-60 | 55 | 70 | 2",
	}
	if err := tl.Start(context.Background(), params, sink); err != nil {
		t.Fatalf("Start 失败: %v\nlogs:\n%s", err, sink.allLogs())
	}
	logs := sink.allLogs()
	for _, want := range []string{"IPMI Mock 已启动", "tick=1 | CPU0 Temp=", "越限告警", "IPMI Mock 正常结束"} {
		if !strings.Contains(logs, want) {
			t.Errorf("日志缺少 %q:\n%s", want, logs)
		}
	}
	if tl.Status() != "stopped" {
		t.Errorf("结束后状态应为 stopped，得到 %q", tl.Status())
	}
	if _, err := os.Stat(filepath.Join(expDir, "sdr.csv")); err != nil {
		t.Errorf("期望生成 sdr.csv: %v", err)
	}
	if _, err := os.Stat(filepath.Join(expDir, "sensors.json")); err != nil {
		t.Errorf("期望生成 sensors.json: %v", err)
	}

	// 自检 probe
	pSink := &memSink{}
	if err := tl.actionProbe(context.Background(), params, pSink); err != nil {
		t.Fatalf("actionProbe 失败: %v\n%s", err, pSink.allLogs())
	}
	if !strings.Contains(pSink.allLogs(), "自检通过") {
		t.Errorf("期望自检通过日志:\n%s", pSink.allLogs())
	}

	// 配置档保存/更新/列表/回填/删除
	if err := tl.actionSaveProfile(context.Background(), params, pSink); err != nil {
		t.Fatalf("保存配置档失败: %v", err)
	}
	if err := tl.actionSaveProfile(context.Background(), params, pSink); err != nil {
		t.Fatalf("同名更新配置档失败: %v", err)
	}
	entries, err := tl.sourceProfileEntries("")
	if err != nil || len(entries) != 1 {
		t.Fatalf("配置档列表期望 1 条，得到 %d 条 err=%v", len(entries), err)
	}
	e := entries[0]
	if e.Title != "t1" || e.Sub != "bmc-test" {
		t.Errorf("配置档条目不符: %+v", e)
	}
	back, err := tl.LoadEntry("t1")
	if err != nil {
		t.Fatalf("LoadEntry 回填失败: %v", err)
	}
	if back["hostname"] != "bmc-test" || back["tick"] != "0.01" || back["seed"] != "42" {
		t.Errorf("回填参数不符: %+v", back)
	}
	if err := tl.actionDeleteProfile(context.Background(), map[string]any{"name": "t1"}, pSink); err != nil {
		t.Fatalf("删除配置档失败: %v", err)
	}
	if entries, _ := tl.sourceProfileEntries(""); len(entries) != 0 {
		t.Errorf("删除后应为 0 条，得到 %d", len(entries))
	}
}

package syslog

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"it-ops-tookits/internal/store"
	"it-ops-tookits/internal/syslog"
	"it-ops-tookits/internal/tool"
)

// memSink 记录所有 Sink 事件的测试替身。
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

// projectRoot 从包目录（internal/builtin/syslog）回到项目根。
func projectRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("未找到项目根 go.mod（root=%s）: %v", root, err)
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

// TestParseEndToEnd 用 Go 引擎解析 samples/syslog/mixed.log（7 有效 + 3 畸形：2 非 syslog 行 + 1 非法 PRI）→ 落库 → 表格数据源可查。
func TestParseEndToEnd(t *testing.T) {
	root := projectRoot(t)
	st := newTestStore(t)
	tl := NewParseTool(st, root)

	sample := filepath.Join(root, "python", "samples", "syslog", "mixed.log")
	if _, err := os.Stat(sample); err != nil {
		t.Fatalf("样例不存在: %v", err)
	}
	sink := &memSink{}
	acts := tl.Actions()
	if err := acts[0].Run(context.Background(), map[string]any{"source": sample}, sink); err != nil {
		t.Fatalf("actionParse 失败: %v\nlogs:\n%s", err, sink.allLogs())
	}

	// 1) tool_runs 记录
	runs, total, err := st.ListToolRuns(ParseToolID, 1, 10)
	if err != nil || total != 1 {
		t.Fatalf("期望 1 条运行记录，得到 total=%d err=%v", total, err)
	}
	r := runs[0]
	if r.Status != "success" || r.Total != 7 || r.Failed != 3 {
		t.Fatalf("运行记录不符: %+v", r)
	}

	// 2) 表格数据源：第 1 页 7 行
	rows, n, err := tl.sourceEvents(1, "")
	if err != nil {
		t.Fatalf("sourceEvents: %v", err)
	}
	if n != 7 || len(rows) != 7 {
		t.Fatalf("期望 7 行，得到 total=%d rows=%d", n, len(rows))
	}
	validFac := map[string]bool{}
	for _, n := range facilityNames {
		validFac[n] = true
	}
	foundBGP := false
	for _, row := range rows {
		if row[4] == "BGP" && strings.Contains(row[5], "Established") {
			foundBGP = true
		}
		if !validFac[row[2]] {
			t.Errorf("facility 应解码为名称，得到 %q (row=%v)", row[2], row)
		}
	}
	if !foundBGP {
		t.Errorf("未找到 BGP Established 记录: %v", rows)
	}

	// 3) 关键字过滤
	rows, n, _ = tl.sourceEvents(1, "bgpd")
	if n != 1 || len(rows) != 1 || rows[0][1] != "rt-01" {
		t.Fatalf("筛选 bgpd 期望 1 行，得到 n=%d rows=%v", n, rows)
	}
	rows, n, _ = tl.sourceEvents(1, "不存在的关键字xyz")
	if n != 0 || len(rows) != 0 {
		t.Fatalf("无关关键字应为 0 行，得到 %d", n)
	}

	// 4) 严重度过滤（表单查询动作）：severity=err(3) → 0 条（mixed.log 里全是 6/5/7）
	qSink := &memSink{}
	tl.setQuery(0, 3, "")
	for _, a := range tl.Actions() {
		if a.ID == "query" {
			_ = a.Run(context.Background(), map[string]any{"run_id": "0 · 最近一次", "severity": "3 err", "search": ""}, qSink)
		}
	}
	_, n, _ = tl.sourceEvents(1, "")
	if n != 0 {
		t.Fatalf("severity=3 期望 0 行，得到 %d", n)
	}
	tl.setQuery(0, -1, "")
}

// TestParseMissingPath 路径为空 / 不存在时给出明确错误，不产生运行记录。
func TestParseMissingPath(t *testing.T) {
	root := projectRoot(t)
	st := newTestStore(t)
	tl := NewParseTool(st, root)
	sink := &memSink{}
	if err := tl.actionParse(context.Background(), map[string]any{"source": ""}, sink); err == nil {
		t.Fatal("空路径应返回错误")
	}
	if err := tl.actionParse(context.Background(), map[string]any{"source": `Z:\definitely\not\exists.log`}, sink); err == nil {
		t.Fatal("不存在路径应返回错误")
	}
	if _, total, _ := st.ListToolRuns(ParseToolID, 1, 10); total != 0 {
		t.Fatalf("失败时不应创建运行记录，得到 %d", total)
	}
}

// TestTemplateProbeAndValidate 模板工具：单条日志字符串预解析 → 手动模板回解析验证 → 保存配置档。
func TestTemplateProbeAndValidate(t *testing.T) {
	root := projectRoot(t)
	st := newTestStore(t)
	tl := NewTemplateTool(st, root)
	sample := `<190>Dec 22 10:00:04 rt-01 sshd[1234]: Accepted password for admin`
	sink := &memSink{}

	// 1) 预解析：依据这一条字符串推断 RFC3164 标准模板并回填
	if err := tl.actionProbe(context.Background(), map[string]any{"sample": sample}, sink); err != nil {
		t.Fatalf("actionProbe 失败: %v\n%s", err, sink.allLogs())
	}
	tl.mu.Lock()
	rep := tl.report
	tl.mu.Unlock()
	if rep.Format != "rfc3164" || rep.Matched != 1 || rep.Total != 1 {
		t.Fatalf("预解析不符: %+v", rep)
	}
	if rep.Template == "" || rep.Fields == nil || len(rep.Fields) == 0 {
		t.Fatalf("预解析未给出模板/字段: %+v", rep)
	}

	// 2) 用标准模板回解析这条字符串（模拟用户确认模板后的验证动作）
	if err := tl.actionTest(context.Background(), map[string]any{
		"sample":   sample,
		"template": syslog.TemplateRFC3164,
	}, sink); err != nil {
		t.Fatalf("actionTest 失败: %v\n%s", err, sink.allLogs())
	}
	rows, total, err := tl.sourceReportRows(1, "")
	if err != nil || total != 1 || len(rows) != 1 {
		t.Fatalf("验证结果不符: total=%d rows=%d err=%v", total, len(rows), err)
	}
	if rows[0][1] == "" || !strings.Contains(rows[0][2], "host=rt-01") {
		t.Errorf("首行字段映射不符: %v", rows[0])
	}

	// 3) 保存模板配置档 → 列表 → 回填
	psink := &memSink{}
	if err := tl.actionSaveProfile(context.Background(), map[string]any{
		"name": "tpl-3164", "sample": sample, "template": syslog.TemplateRFC3164,
	}, psink); err != nil {
		t.Fatalf("保存模板失败: %v", err)
	}
	entries, err := tl.sourceProfileEntries("")
	if err != nil || len(entries) != 1 {
		t.Fatalf("模板列表期望 1 条，得到 %d err=%v", len(entries), err)
	}
	back, err := tl.LoadEntry(entries[0].ID)
	if err != nil {
		t.Fatalf("LoadEntry 失败: %v", err)
	}
	if back["template"] != syslog.TemplateRFC3164 {
		t.Errorf("回填模板不符: %+v", back)
	}
	if back["sample"] != sample {
		t.Errorf("回填日志字符串不符: %+v", back)
	}
	_ = tl.actionDeleteProfile(context.Background(), map[string]any{"name": "tpl-3164"}, psink)
}

// TestBuildSendConfig 校验表单 → 发送引擎配置的归一化与错误拦截。
func TestBuildSendConfig(t *testing.T) {
	params := map[string]any{
		"host": "127.0.0.1", "port": "1514", "transport": "tcp", "format": "rfc5424",
		"hostname": "rt-01", "facility": "23 · local7", "severity": "6 · info", "tag": "mockd",
		"max_rate": "50", "duration": "1.5",
		"templates":          "link down {ifname} | 3 | 1\nBGP up {ip}",
		"chaos_truncate":     "0.1",
		"chaos_bad_pri":      "0",
		"chaos_non_standard": "0.05",
	}
	cfg, err := buildSendConfig(params)
	if err != nil {
		t.Fatalf("buildSendConfig: %v", err)
	}
	if cfg.Server.Port != 1514 || cfg.Server.Transport != "tcp" || cfg.Server.MaxRate != 50 || cfg.Server.Duration != 1.5 {
		t.Fatalf("server 不符: %+v", cfg.Server)
	}
	if cfg.Message.Format != "rfc5424" || cfg.Message.Facility != 23 || cfg.Message.Severity != 6 {
		t.Fatalf("message 不符: %+v", cfg.Message)
	}
	if len(cfg.Templates) != 2 {
		t.Fatalf("templates 期望 2 条: %+v", cfg.Templates)
	}
	if cfg.Templates[0].Severity != 3 || cfg.Templates[0].Weight != 1.0 {
		t.Fatalf("模板[0] 不符: %+v", cfg.Templates[0])
	}
	// 只写 pattern 的第二条：severity 回落默认 6，weight 1
	if cfg.Templates[1].Severity != 6 || cfg.Templates[1].Pattern != "BGP up {ip}" {
		t.Fatalf("模板[1] 不符: %+v", cfg.Templates[1])
	}

	bad := []map[string]any{
		{"port": "70000", "templates": "x"},
		{"port": "0", "templates": "x"},
		{"templates": ""},
		{"templates": "x | 9 | 1"},                                          // severity 越界
		{"templates": "x", "chaos_truncate": "0.8", "chaos_bad_pri": "0.5"}, // 和 > 1
		{"templates": "x", "max_rate": "0"},
	}
	for i, p := range bad {
		if _, err := buildSendConfig(p); err == nil {
			t.Errorf("bad[%d] 期望报错，却通过: %+v", i, p)
		}
	}
}

// TestSendStartShort 启动 Go 引擎发送 0.5 秒（UDP 到本机高位端口，无需接收端）→ 正常结束。
func TestSendStartShort(t *testing.T) {
	root := projectRoot(t)
	st := newTestStore(t)
	tl := NewSendTool(st, root)
	sink := &memSink{}
	params := map[string]any{
		"name": "t1", "host": "127.0.0.1", "port": "15199", "transport": "udp", "format": "rfc3164",
		"hostname": "rt-01", "facility": "23 · local7", "severity": "6 · info", "tag": "mockd",
		"max_rate": "100", "duration": "0.5",
		"templates":          "hello {seq} | 6 | 1",
		"chaos_truncate":     "0",
		"chaos_bad_pri":      "0",
		"chaos_non_standard": "0",
	}
	if err := tl.Start(context.Background(), params, sink); err != nil {
		t.Fatalf("Start 失败: %v\nlogs:\n%s", err, sink.allLogs())
	}
	logs := sink.allLogs()
	if !strings.Contains(logs, "Syslog 发送已启动") {
		t.Errorf("日志缺少启动事件:\n%s", logs)
	}
	if !strings.Contains(logs, "Syslog 发送正常结束") {
		t.Errorf("日志缺少正常结束事件:\n%s", logs)
	}
	if tl.Status() != "stopped" {
		t.Errorf("结束后状态应为 stopped，得到 %q", tl.Status())
	}

	// 保存配置档 → 列表可见 → 同名再存为更新 → 详情回填
	psink := &memSink{}
	if err := tl.actionSaveProfile(context.Background(), params, psink); err != nil {
		t.Fatalf("保存配置档失败: %v", err)
	}
	params["max_rate"] = "30"
	if err := tl.actionSaveProfile(context.Background(), params, psink); err != nil {
		t.Fatalf("更新配置档失败: %v", err)
	}
	entries, err := tl.sourceProfileEntries("")
	if err != nil || len(entries) != 1 {
		t.Fatalf("配置档列表期望 1 条，得到 %d 条 err=%v", len(entries), err)
	}
	e := entries[0]
	if e.Title != "t1" || !strings.Contains(e.Sub, "127.0.0.1:15199") {
		t.Errorf("配置档条目不符: %+v", e)
	}
	back, err := tl.LoadEntry("t1")
	if err != nil {
		t.Fatalf("LoadEntry 回填失败: %v", err)
	}
	if back["max_rate"] != "30" || back["hostname"] != "rt-01" {
		t.Errorf("回填参数不符: %+v", back)
	}
	if err := tl.actionDeleteProfile(context.Background(), map[string]any{"name": "t1"}, psink); err != nil {
		t.Fatalf("删除配置档失败: %v", err)
	}
	if entries, _ := tl.sourceProfileEntries(""); len(entries) != 0 {
		t.Errorf("删除后应为 0 条，得到 %d", len(entries))
	}
	_ = tool.ParamString(nil, "x", "y")
}

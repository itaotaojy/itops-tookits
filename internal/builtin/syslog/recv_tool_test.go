package syslog

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"it-ops-tookits/internal/syslog"
)

// TestRecvStartShort 启动接收引擎监听本机临时 UDP 端口 → 正常停止；校验状态与配置档保存/回填/删除。
func TestRecvStartShort(t *testing.T) {
	root := projectRoot(t)
	st := newTestStore(t)
	tl := NewRecvTool(st, root)
	sink := &memSink{}

	// 先取一个空闲端口：启动接收端时 Port=0 由内核分配，这里直接用 0 验证临时端口路径。
	params := map[string]any{
		"name":       "recv-1",
		"host":       "127.0.0.1",
		"port":       "0",
		"transport":  "udp",
		"max_events": "100",
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_ = tl.Start(ctx, params, sink)
		close(done)
	}()
	// 等待监听起来。
	time.Sleep(200 * time.Millisecond)
	if tl.Status() != "running" {
		t.Fatalf("启动后状态应为 running，得到 %q", tl.Status())
	}

	// 主动发一条标准报文到接收端地址。
	addr := recvLocalAddr(t, tl)
	if addr == "" {
		t.Fatal("接收端未拿到监听地址")
	}
	conn, err := net.Dial("udp", addr)
	if err != nil {
		t.Fatalf("Dial UDP: %v", err)
	}
	defer conn.Close()
	_, _ = conn.Write([]byte("<190>Dec 22 10:00:01 rt-01 BGP: neighbor 10.0.0.2 went to Established\n"))
	time.Sleep(200 * time.Millisecond)

	events, stats := tl.snapshot()
	if stats.Total != 1 || stats.Parsed != 1 {
		t.Fatalf("期望收到 1 条可解析报文，得到 total=%d parsed=%d", stats.Total, stats.Parsed)
	}
	if len(events) != 1 || events[0].Host != "rt-01" || events[0].Tag != "BGP" {
		t.Fatalf("报文字段不符: %+v", events)
	}

	// 停止
	cancel()
	<-done
	if tl.Status() != "stopped" {
		t.Errorf("停止后状态应为 stopped，得到 %q", tl.Status())
	}
	logs := sink.allLogs()
	if !strings.Contains(logs, "Syslog 接收已启动") {
		t.Errorf("日志缺少启动事件:\n%s", logs)
	}

	// 保存配置档 → 列表 → 回填 → 删除
	psink := &memSink{}
	if err := tl.actionSaveProfile(context.Background(), params, psink); err != nil {
		t.Fatalf("保存配置档失败: %v", err)
	}
	entries, err := tl.sourceProfileEntries("")
	if err != nil || len(entries) != 1 {
		t.Fatalf("配置档列表期望 1 条，得到 %d err=%v", len(entries), err)
	}
	if entries[0].Title != "recv-1" || !strings.Contains(entries[0].Sub, "127.0.0.1") {
		t.Errorf("配置档条目不符: %+v", entries[0])
	}
	back, err := tl.LoadEntry("recv-1")
	if err != nil {
		t.Fatalf("LoadEntry 回填失败: %v", err)
	}
	if back["transport"] != "udp" || back["max_events"] != "100" {
		t.Errorf("回填参数不符: %+v", back)
	}
	if err := tl.actionDeleteProfile(context.Background(), map[string]any{"name": "recv-1"}, psink); err != nil {
		t.Fatalf("删除配置档失败: %v", err)
	}
	if entries, _ := tl.sourceProfileEntries(""); len(entries) != 0 {
		t.Errorf("删除后应为 0 条，得到 %d", len(entries))
	}
}

// TestRecvConfigValidation 表单配置归一化与错误拦截。
func TestRecvConfigValidation(t *testing.T) {
	good := map[string]any{
		"host": "0.0.0.0", "port": "1514", "transport": "tcp", "max_events": "500",
	}
	cfg, err := buildRecvConfig(good)
	if err != nil {
		t.Fatalf("good 配置应通过: %v", err)
	}
	if cfg.Port != 1514 || cfg.Transport != "tcp" || cfg.MaxEvents != 500 || cfg.Host != "0.0.0.0" {
		t.Fatalf("配置不符: %+v", cfg)
	}

	bad := []map[string]any{
		{"port": "70000"},
		{"port": "-1"},
		{"port": "abc"},
		{"max_events": "0"},
		{"max_events": "-5"},
	}
	for i, p := range bad {
		if _, err := buildRecvConfig(p); err == nil {
			t.Errorf("bad[%d] 期望报错，却通过: %+v", i, p)
		}
	}
}

// TestRecvClear 清空动作把快照与统计归零。
func TestRecvClear(t *testing.T) {
	root := projectRoot(t)
	st := newTestStore(t)
	tl := NewRecvTool(st, root)
	sink := &memSink{}
	params := map[string]any{"name": "c", "host": "127.0.0.1", "port": "0", "transport": "udp", "max_events": "50"}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_ = tl.Start(ctx, params, sink)
		close(done)
	}()
	time.Sleep(200 * time.Millisecond)

	addr := recvLocalAddr(t, tl)
	conn, _ := net.Dial("udp", addr)
	defer conn.Close()
	_, _ = conn.Write([]byte("<190>Dec 22 10:00:01 rt-01 app: hi\n"))
	time.Sleep(150 * time.Millisecond)

	if _, stats := tl.snapshot(); stats.Total != 1 {
		t.Fatalf("清空前 total 应为 1，得到 %+v", stats)
	}
	if err := tl.actionClear(context.Background(), map[string]any{}, sink); err != nil {
		t.Fatalf("actionClear: %v", err)
	}
	events, stats := tl.snapshot()
	if stats.Total != 0 || len(events) != 0 {
		t.Fatalf("清空后应为空: events=%d stats=%+v", len(events), stats)
	}
	cancel()
	<-done
}

// TestRecvProfileRenameAndExportedSnapshot 配置档原地改名（_old_name）、同名冲突拦截，以及导出的快照/监听地址访问器。
func TestRecvProfileRenameAndExportedSnapshot(t *testing.T) {
	root := projectRoot(t)
	st := newTestStore(t)
	tl := NewRecvTool(st, root)
	sink := &memSink{}
	ctx := context.Background()

	base := map[string]any{"name": "本机回环", "host": "127.0.0.1", "port": "0", "transport": "udp", "max_events": "100"}
	if err := tl.actionSaveProfile(ctx, base, sink); err != nil {
		t.Fatalf("save base: %v", err)
	}
	rename := map[string]any{"name": "回环-改名", "_old_name": "本机回环", "host": "127.0.0.1", "port": "0", "transport": "udp", "max_events": "100"}
	if err := tl.actionSaveProfile(ctx, rename, sink); err != nil {
		t.Fatalf("rename: %v", err)
	}
	entries, err := tl.sourceProfileEntries("")
	if err != nil || len(entries) != 1 || entries[0].Title != "回环-改名" {
		t.Fatalf("改名后应只剩新名称一条，得到 %+v err=%v", entries, err)
	}
	// 改名后再用旧名作为 _old_name 不应误建第二条
	rename2 := map[string]any{"name": "回环-改名", "_old_name": "本机回环", "host": "127.0.0.1", "port": "0", "transport": "udp", "max_events": "100"}
	if err := tl.actionSaveProfile(ctx, rename2, sink); err != nil {
		t.Fatalf("rename2: %v", err)
	}
	if entries, _ := tl.sourceProfileEntries(""); len(entries) != 1 {
		t.Fatalf("同配置档二次保存不应新增条目，得到 %d", len(entries))
	}
	// 占用冲突：新增「占用」后尝试把「回环-改名」改成「占用」
	if err := tl.actionSaveProfile(ctx, map[string]any{"name": "占用", "host": "127.0.0.1", "port": "0", "transport": "udp", "max_events": "100"}, sink); err != nil {
		t.Fatalf("save occupied: %v", err)
	}
	if err := tl.actionSaveProfile(ctx, map[string]any{"name": "占用", "_old_name": "回环-改名", "host": "127.0.0.1", "port": "0", "transport": "udp", "max_events": "100"}, sink); err == nil {
		t.Fatalf("改名为已占用的名称应报错")
	}

	// 导出访问器：未监听时为空串；监听后 ListenAddr 非空，Snapshot 可读。
	if tl.ListenAddr() != "" {
		t.Errorf("未监听时 ListenAddr 应为空，得到 %q", tl.ListenAddr())
	}
	start := map[string]any{"name": "s", "host": "127.0.0.1", "port": "0", "transport": "udp", "max_events": "10"}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		_ = tl.Start(runCtx, start, sink)
		close(done)
	}()
	deadline := time.Now().Add(2 * time.Second)
	addr := ""
	for time.Now().Before(deadline) {
		if addr = tl.ListenAddr(); addr != "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if addr == "" {
		t.Fatal("监听后 ListenAddr 不应为空")
	}
	if _, stats := tl.Snapshot(); stats.Total != 0 {
		t.Errorf("初始 Snapshot.Total 应为 0，得到 %d", stats.Total)
	}
	cancel()
	<-done
}

// recvLocalAddr 取接收端当前监听地址（通过引擎快照路径不可见地址，这里用反射外的方式：
// 引擎未暴露地址访问器，故从运行日志的 started 事件里解析；测试环境下回环监听必然已绑定）。
func recvLocalAddr(t *testing.T, tl *RecvTool) string {
	t.Helper()
	tl.runMu.Lock()
	rcv := tl.rcv
	tl.runMu.Unlock()
	if rcv == nil {
		return ""
	}
	return rcv.LocalAddr()
}

// 保证 syslog 包被引用（类型断言留痕）。
var _ = syslog.Receiver{}

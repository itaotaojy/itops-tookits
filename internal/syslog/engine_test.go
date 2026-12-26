package syslog

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"
)

func TestParseLineRFC3164(t *testing.T) {
	line := "<190>Dec 22 10:00:01 rt-01 BGP: neighbor 10.0.0.2 went to Established"
	ev, ok := ParseLine(line, 2026)
	if !ok {
		t.Fatal("应命中 RFC3164")
	}
	if ev.Facility != 23 || ev.Severity != 6 {
		t.Errorf("PRI 解码不符: facility=%d severity=%d", ev.Facility, ev.Severity)
	}
	if ev.Host != "rt-01" || ev.Tag != "BGP" || ev.Format != "rfc3164" {
		t.Errorf("字段不符: %+v", ev)
	}
	if ev.Content != "neighbor 10.0.0.2 went to Established" {
		t.Errorf("正文不符: %q", ev.Content)
	}
}

func TestParseLineRFC5424(t *testing.T) {
	line := "<165>1 2026-12-22T10:00:03.000Z rt-01 bgpd 1234 BGP - neighbor 10.0.0.3 up"
	ev, ok := ParseLine(line, 2026)
	if !ok {
		t.Fatal("应命中 RFC5424")
	}
	if ev.Facility != 20 || ev.Severity != 5 {
		t.Errorf("PRI 解码不符: facility=%d severity=%d", ev.Facility, ev.Severity)
	}
	if ev.Tag != "bgpd" || ev.Format != "rfc5424" {
		t.Errorf("字段不符: %+v", ev)
	}

	sdLine := `<134>1 2026-12-22T10:00:03Z sw-core-01 snmpd - - [exampleSDID@32473 iut="3"] trap sent`
	if ev2, ok := ParseLine(sdLine, 2026); !ok || ev2.Tag != "snmpd" {
		t.Errorf("带 SD 的 5424 行解析不符: %+v", ev2)
	}
}

func TestParseLineBad(t *testing.T) {
	year := 2026
	bad := []string{
		"<999>Dec 22 10:00:04 rt-01 IF: interface Gi0/2 link down", // PRI 越界
		"this is not a syslog line at all",
		"garbage without pri",
	}
	for _, ln := range bad {
		if ev, ok := ParseLine(ln, year); ok {
			t.Errorf("畸形行不应命中: %q → %+v", ln, ev)
		}
	}
}

func TestProbeDetectsFormat(t *testing.T) {
	lines3164 := []string{
		"<190>Dec 22 10:00:01 rt-01 BGP: neighbor 10.0.0.2 went to Established",
		"<190>Dec 22 10:00:04 rt-01 sshd[1234]: Accepted password for admin",
	}
	r := Probe(lines3164)
	if r.Format != "rfc3164" || r.Matched != 2 {
		t.Errorf("3164 预解析不符: %+v", r)
	}

	lines5424 := []string{
		"<165>1 2026-12-22T10:00:01.000Z rt-01 bgpd 1234 BGP - neighbor 10.0.0.2 up",
	}
	r = Probe(lines5424)
	if r.Format != "rfc5424" || r.Template == "" {
		t.Errorf("5424 预解析不符: %+v", r)
	}

	r = Probe([]string{"plain text without header"})
	if r.Format != "unknown" {
		t.Errorf("未知格式应为 unknown: %+v", r)
	}
}

func TestTemplateCompileAndTest(t *testing.T) {
	tpl, err := Compile(TemplateRFC3164)
	if err != nil {
		t.Fatalf("编译标准模板失败: %v", err)
	}
	line := "<190>Dec 22 10:00:01 rt-01 BGP: neighbor 10.0.0.2 went to Established"
	vals, ok := tpl.Match(line)
	if !ok {
		t.Fatal("标准模板应匹配 3164 行")
	}
	if vals["host"] != "rt-01" || vals["tag"] != "BGP" {
		t.Errorf("字段映射不符: %v", vals)
	}

	rep, err := Test(TemplateRFC3164, []string{line, "garbage"})
	if err != nil {
		t.Fatalf("Test 失败: %v", err)
	}
	if rep.Matched != 1 || rep.Total != 2 || len(rep.Results) != 2 {
		t.Errorf("验证汇总不符: %+v", rep)
	}
	if rep.Results[1].Matched || rep.Results[1].Error == "" {
		t.Errorf("未匹配行应带错误: %+v", rep.Results[1])
	}

	// 非法模板：未配对花括号
	if _, err := Compile("host {bad"); err == nil {
		t.Error("未配对花括号应报错")
	}
}

func TestTemplateRFC5424MicrosecondChineseHost(t *testing.T) {
	// 6 位微秒、本地时区偏移、中文主机名 / 应用名（防火墙厂商报文变体）。
	line := `<134>1 2024-09-10T19:14:55.000002+08:00 出口防火墙 出口防火墙 9828 - - devid="3" dname="出口防火墙"`
	if Detect(line) != "rfc5424" {
		t.Fatalf("应识别为 RFC5424: %q", Detect(line))
	}
	rep, err := Test(TemplateRFC5424, []string{line})
	if err != nil {
		t.Fatalf("标准 5424 模板编译失败: %v", err)
	}
	if rep.Matched != 1 || rep.Total != 1 {
		t.Fatalf("标准模板应命中 1 行: %+v", rep)
	}
	vals := map[string]string{}
	for _, f := range rep.Results[0].Fields {
		vals[f.Name] = f.Value
	}
	want := map[string]string{
		"pri": "134", "ver": "1",
		"ts":     "2024-09-10T19:14:55.000002+08:00",
		"host":   "出口防火墙",
		"app":    "出口防火墙",
		"procid": "9828",
		"msgid":  "-",
		"sd":     "-",
	}
	for k, w := range want {
		if vals[k] != w {
			t.Errorf("字段 %s 不符: 期望 %q 实际 %q", k, w, vals[k])
		}
	}
	if vals["msg"] == "" || !strings.Contains(vals["msg"], `devid="3"`) {
		t.Errorf("正文提取不符: %q", vals["msg"])
	}
}

func TestSelfProbe(t *testing.T) {
	cfg := Config{
		Server:    ServerConfig{Host: "127.0.0.1", Port: 0, Transport: "udp", MaxRate: 10},
		Message:   MessageConfig{Format: "rfc3164", Hostname: "rt-01", Facility: 23, Severity: 6, Tag: "mockd"},
		Templates: []TemplateConfig{{Pattern: "hello {seq}", Severity: 6, Weight: 1}},
	}
	res := SelfProbe(cfg)
	if !res.OK {
		t.Fatalf("自检应通过: %+v", res)
	}
	if res.Sent == "" || res.Received != res.Sent {
		t.Errorf("收发内容不符: sent=%q received=%q", res.Sent, res.Received)
	}
}

// TestUDPSenderToListener 回归：UDP 已连接套接字必须走 Write（不能 WriteToUDP），
// 发送器打到本地监听套接字应成功发出报文且不产生 error 事件。
func TestUDPSenderToListener(t *testing.T) {
	ln, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	_ = ln.SetReadDeadline(time.Now().Add(3 * time.Second))

	cfg := Config{
		Server:    ServerConfig{Host: "127.0.0.1", Port: ln.LocalAddr().(*net.UDPAddr).Port, Transport: "udp", MaxRate: 10, Duration: 0.2},
		Message:   MessageConfig{Format: "rfc3164", Hostname: "rt-01", Facility: 23, Severity: 6, Tag: "mockd"},
		Templates: []TemplateConfig{{Pattern: "hello {seq} {ifname}", Severity: 6, Weight: 1}},
	}

	var events []SendEvent
	sender := NewSender(cfg)
	if err := sender.Run(context.Background(), func(ev SendEvent) { events = append(events, ev) }); err != nil {
		t.Fatalf("Run 失败: %v", err)
	}

	started, sent, hasError := false, 0, false
	for _, ev := range events {
		switch ev["event"] {
		case "started":
			started = true
		case "sent":
			sent++
		case "sent_batch":
			sent += anyToInt(ev["count"])
		case "error":
			hasError = true
		}
	}
	if !started || sent == 0 {
		t.Errorf("缺少 started/sent 事件: %+v", events)
	}
	if hasError {
		t.Errorf("不应出现 error 事件: %+v", events)
	}

	buf := make([]byte, 65535)
	n, _, err := ln.ReadFromUDP(buf)
	if err != nil {
		t.Fatalf("接收端未读到报文: %v", err)
	}
	got := strings.TrimRight(string(buf[:n]), "\r\n")
	if !strings.HasPrefix(got, "<190>") || !strings.Contains(got, "rt-01") {
		t.Errorf("报文内容不符: %q", got)
	}
}

func anyToInt(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case float64:
		return int(n)
	case int64:
		return int(n)
	}
	return 0
}

func TestEncoderFormats(t *testing.T) {
	msg := MessageConfig{Format: "rfc3164", Hostname: "h", Facility: 3, Severity: 4, Tag: "app", ProcID: "-"}
	e3164, _ := EncoderFor("rfc3164")
	if got := e3164.Encode(msg, 1, nil, "body"); got == "" || got[0] != '<' {
		t.Errorf("3164 编码异常: %q", got)
	}
	e5424, _ := EncoderFor("rfc5424")
	if got := e5424.Encode(msg, 1, nil, "body"); got == "" {
		t.Errorf("5424 编码为空")
	}
	if _, err := EncoderFor("cefx"); err == nil {
		t.Error("未注册格式应报错")
	}
}

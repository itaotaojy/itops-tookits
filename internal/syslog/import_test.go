package syslog

import (
	"strings"
	"testing"
)

func TestParseSample5424Firewall(t *testing.T) {
	line := "<134>1 2024-09-10T19:14:55.000002+08:00 出口防火墙 出口防火墙 9828 - - " +
		"\ufeffdevid=\"3\" dname=\"出口防火墙\" type=\"dns\" module=\"dns\" severity=\"info\" " +
		"addr_src=\"10.0.0.2\" dns_domain=\"self.events.data.microsoft.com\" dns_len=\"48\" " +
		"time=\"1725966895\""

	ps := ParseSample(line)
	if ps.Format != "rfc5424" {
		t.Fatalf("格式应为 rfc5424，得到 %q（warnings=%v）", ps.Format, ps.Warnings)
	}
	if ps.Facility != 16 || ps.Severity != 6 {
		t.Fatalf("PRI 解码错误: fac=%d sev=%d", ps.Facility, ps.Severity)
	}
	if ps.Hostname != "出口防火墙" || ps.App != "出口防火墙" {
		t.Fatalf("主机/应用错误: host=%q app=%q", ps.Hostname, ps.App)
	}
	if ps.ProcID != "9828" {
		t.Fatalf("PROCID 应为 9828，得到 %q", ps.ProcID)
	}
	if ps.MsgID != "" || ps.SD != "" {
		t.Fatalf("NILVALUE 应归一为空: msgid=%q sd=%q", ps.MsgID, ps.SD)
	}
	if !ps.BOM {
		t.Fatal("应检测到正文 BOM")
	}
	if ps.BodyKind != "kv" || ps.FieldCount < 8 {
		t.Fatalf("正文应识别为较多 KV 字段: kind=%q count=%d", ps.BodyKind, ps.FieldCount)
	}
	if ps.KV["dns_domain"] != "self.events.data.microsoft.com" {
		t.Fatalf("dns_domain 提取错误: %q", ps.KV["dns_domain"])
	}
	if !strings.Contains(ps.Biz, "DNS") {
		t.Fatalf("业务类型应识别为 DNS，得到 %q", ps.Biz)
	}
	if !strings.Contains(ps.Body, "dns_len=\"48\"") {
		t.Fatalf("正文应完整保留: %q", ps.Body)
	}
}

func TestParseSample3164WithPID(t *testing.T) {
	line := "<134>Sep 10 19:14:55 edge01 mockd[9828]: hello world"
	ps := ParseSample(line)
	if ps.Format != "rfc3164" {
		t.Fatalf("格式应为 rfc3164，得到 %q", ps.Format)
	}
	if ps.Hostname != "edge01" || ps.App != "mockd" || ps.PID != "9828" {
		t.Fatalf("3164 头解析错误: %+v", ps)
	}
	if ps.Body != "hello world" {
		t.Fatalf("正文错误: %q", ps.Body)
	}
}

func TestParseSampleRawFallback(t *testing.T) {
	ps := ParseSample("this is not a syslog line")
	if ps.Format != "raw" {
		t.Fatalf("无法识别时应退化为 raw，得到 %q", ps.Format)
	}
	if ps.Body != "this is not a syslog line" {
		t.Fatalf("raw 正文错误: %q", ps.Body)
	}
	if len(ps.Warnings) == 0 {
		t.Fatal("退化时应给出提示")
	}
}

func TestParseSampleBadPRI(t *testing.T) {
	ps := ParseSample("<abc>1 something")
	if ps.Format != "raw" {
		t.Fatalf("非法 PRI 应退化为 raw，得到 %q", ps.Format)
	}
}

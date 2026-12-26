package syslog

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"
)

func fixedMsg(format string) MessageConfig {
	return MessageConfig{
		Format: format, Hostname: "h", Tag: "app", Facility: 16, Severity: 6,
		Timestamp: time.Date(2024, 9, 10, 19, 14, 55, 2000, time.FixedZone("CST", 8*3600)),
	}
}

func TestEncoderRawAndBOM(t *testing.T) {
	msg := fixedMsg("raw")
	out := encoderRaw{}.Encode(msg, 1, nil, "body")
	if out != "body" {
		t.Fatalf("raw 不应含 syslog 头: %q", out)
	}
	msg.BOM = true
	out = encoderRaw{}.Encode(msg, 1, nil, "body")
	if !strings.HasPrefix(out, utf8BOM+"body") {
		t.Fatalf("BOM 前缀错误: %q", out)
	}
}

func TestEncoderTemplateTokens(t *testing.T) {
	msg := fixedMsg("template")
	msg.HeaderTemplate = "{pri}|{ts3164}|{hostname}|{app}|{procid}|{body}"
	msg.ProcID = "9828"
	out := encoderTemplate{}.Encode(msg, 1, nil, "kv=\"a|b\"")
	want := "134|Sep 10 19:14:55|h|app|9828|kv=\"a|b\""
	if out != want {
		t.Fatalf("自定义模板渲染错误:\n got=%q\nwant=%q", out, want)
	}
}

func TestEncoder5424NilValues(t *testing.T) {
	msg := fixedMsg("rfc5424")
	out := encoder5424{}.Encode(msg, 1, nil, "hello")
	// <134>1 TS h app PROCID MSGID SD BODY；procid/msgid/sd 空均为 "-"。
	if !strings.Contains(out, " h app - - - hello") {
		t.Fatalf("5424 NILVALUE 顺序错误: %q", out)
	}
	if !strings.HasPrefix(out, "<134>1 2024-09-10T19:14:55.000002+08:00") {
		t.Fatalf("5424 时间戳错误: %q", out)
	}
}

func TestResolveTimestampBody(t *testing.T) {
	body := `time="1725966895" type="dns"`
	got := resolveTimestamp(MessageConfig{TimeSource: "body"}, 1, body)
	if got.Unix() != 1725966895 {
		t.Fatalf("body 时间解析错误: %v", got)
	}
	got2 := resolveTimestamp(MessageConfig{TimeSource: "body"}, 3, body)
	if got2.Unix() != 1725966897 {
		t.Fatalf("序号递增应为 +2s，得到 %d", got2.Unix())
	}
	// 13 位毫秒时间戳不应被当作 10 位秒。
	ms := `timestamp="1725966895948"`
	if !resolveTimestamp(MessageConfig{TimeSource: "body"}, 1, ms).IsZero() {
		t.Fatal("13 位毫秒不应匹配为秒级 time")
	}
}

func TestSenderStopsAtMaxCount(t *testing.T) {
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	go func() {
		buf := make([]byte, 65535)
		for {
			if _, _, err := conn.ReadFromUDP(buf); err != nil {
				return
			}
		}
	}()

	cfg := Config{
		Server: ServerConfig{
			Host: "127.0.0.1", Port: conn.LocalAddr().(*net.UDPAddr).Port,
			Transport: "udp", MaxRate: 10000, MaxCount: 3,
		},
		Message:   MessageConfig{Format: "raw"},
		Templates: []TemplateConfig{{Pattern: "x"}},
	}
	s := NewSender(cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	reason := ""
	_ = s.Run(ctx, func(ev SendEvent) {
		if ev["event"] == "stopped" {
			reason, _ = ev["reason"].(string)
		}
	})
	if reason != "count" {
		t.Fatalf("应按总条数停止 reason=count，得到 %q", reason)
	}
	if s.sent != 3 {
		t.Fatalf("应成功发送 3 条，实际 %d", s.sent)
	}
}

func TestPreviewDoesNotMutateSendCount(t *testing.T) {
	cfg := Config{
		Message:   MessageConfig{Format: "raw"},
		Templates: []TemplateConfig{{Pattern: "seq={seq}"}},
	}
	items, err := Preview(cfg, 5)
	if err != nil || len(items) != 5 {
		t.Fatalf("Preview 应生成 5 条: %v len=%d", err, len(items))
	}
	if items[0].Seq != 1 || !strings.Contains(items[0].Line, "seq=1") {
		t.Fatalf("预览序号/内容错误: %+v", items[0])
	}
}

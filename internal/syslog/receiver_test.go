package syslog

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"
)

// TestReceiverUDPReceive 启动 UDP 接收端，发送两条标准报文 + 一条畸形行，校验统计与解析字段。
func TestReceiverUDPReceive(t *testing.T) {
	rcv := NewReceiver(ReceiverConfig{Host: "127.0.0.1", Port: 0, Transport: "udp", MaxEvents: 100})
	if err := rcv.Listen(); err != nil {
		t.Fatalf("Listen: %v", err)
	}
	addr := rcv.LocalAddr()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = rcv.Run(ctx, nil) }()
	time.Sleep(100 * time.Millisecond)

	conn, err := net.Dial("udp", addr)
	if err != nil {
		t.Fatalf("Dial UDP: %v", err)
	}
	defer conn.Close()

	lines := []string{
		"<190>Dec 22 10:00:01 rt-01 BGP: neighbor 10.0.0.2 went to Established",
		"<165>1 2026-12-22T10:00:03.000Z rt-01 bgpd 1234 BGP - neighbor 10.0.0.3 up",
		"this is not a syslog line",
	}
	for _, ln := range lines {
		if _, err := conn.Write([]byte(ln + "\n")); err != nil {
			t.Fatalf("Write: %v", err)
		}
		time.Sleep(30 * time.Millisecond)
	}

	// 等待统计落定。
	deadline := time.Now().Add(2 * time.Second)
	for {
		events, stats := rcv.Snapshot()
		if stats.Total == 3 {
			if stats.Parsed != 2 || stats.Failed != 1 {
				t.Fatalf("统计不符: %+v", stats)
			}
			if len(events) != 3 {
				t.Fatalf("事件数不符: %d", len(events))
			}
			first := events[0]
			if first.Host != "rt-01" || first.Tag != "BGP" || first.Facility != 23 || first.Severity != 6 {
				t.Errorf("首条字段不符: %+v", first)
			}
			third := events[2]
			if third.Parsed || third.Facility != -1 || third.Severity != -1 {
				t.Errorf("畸形行应标记未解析: %+v", third)
			}
			if stats.Facility[23] != 1 || stats.Facility[20] != 1 {
				t.Errorf("facility 分布不符: %+v", stats.Facility)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("等待接收报文超时，当前 total=%d", stats.Total)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestReceiverTCPReceive 用 TCP 连接发送两条 LF 分隔报文，校验按行切分与解析。
func TestReceiverTCPReceive(t *testing.T) {
	rcv := NewReceiver(ReceiverConfig{Host: "127.0.0.1", Port: 0, Transport: "tcp", MaxEvents: 100})
	if err := rcv.Listen(); err != nil {
		t.Fatalf("Listen: %v", err)
	}
	addr := rcv.LocalAddr()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = rcv.Run(ctx, nil) }()
	time.Sleep(100 * time.Millisecond)

	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("Dial TCP: %v", err)
	}
	defer conn.Close()

	payload := "<190>Dec 22 10:00:01 rt-01 IF: interface Gi0/2 link down\n" +
		"<190>Dec 22 10:00:02 rt-01 sshd[1234]: Accepted password for admin\n"
	if _, err := conn.Write([]byte(payload)); err != nil {
		t.Fatalf("Write: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		_, stats := rcv.Snapshot()
		if stats.Total == 2 {
			if stats.Parsed != 2 || stats.Failed != 0 {
				t.Fatalf("TCP 统计不符: %+v", stats)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("等待 TCP 报文超时，total=%d", stats.Total)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestReceiverRingBuffer 超过 MaxEvents 后丢弃最旧报文。
func TestReceiverRingBuffer(t *testing.T) {
	rcv := NewReceiver(ReceiverConfig{Host: "127.0.0.1", Port: 0, Transport: "udp", MaxEvents: 3})
	if err := rcv.Listen(); err != nil {
		t.Fatalf("Listen: %v", err)
	}
	addr := rcv.LocalAddr()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = rcv.Run(ctx, nil) }()
	time.Sleep(100 * time.Millisecond)

	conn, err := net.Dial("udp", addr)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()
	for i := 0; i < 5; i++ {
		ln := "<190>Dec 22 10:00:01 rt-01 app: msg seq " + itoa(i)
		if _, err := conn.Write([]byte(ln)); err != nil {
			t.Fatalf("Write: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		events, stats := rcv.Snapshot()
		if stats.Total == 5 {
			if len(events) != 3 {
				t.Fatalf("环形缓冲应保留 3 条，得到 %d", len(events))
			}
			// 最旧的 seq 0/1 应被丢弃，首条应为 seq 2。
			if !strings.Contains(events[0].Raw, "seq 2") {
				t.Errorf("首条应为 seq 2: %q", events[0].Raw)
			}
			if !strings.Contains(events[2].Raw, "seq 4") {
				t.Errorf("末条应为 seq 4: %q", events[2].Raw)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("等待超时 total=%d", stats.Total)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestReceiverReset 清空事件与统计后可重新计数。
func TestReceiverReset(t *testing.T) {
	rcv := NewReceiver(ReceiverConfig{Host: "127.0.0.1", Port: 0, Transport: "udp", MaxEvents: 100})
	if err := rcv.Listen(); err != nil {
		t.Fatalf("Listen: %v", err)
	}
	addr := rcv.LocalAddr()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = rcv.Run(ctx, nil) }()
	time.Sleep(100 * time.Millisecond)

	conn, err := net.Dial("udp", addr)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()
	_, _ = conn.Write([]byte("<190>Dec 22 10:00:01 rt-01 app: hello\n"))
	time.Sleep(100 * time.Millisecond)

	if _, stats := rcv.Snapshot(); stats.Total != 1 {
		t.Fatalf("重置前 total 应为 1，得到 %+v", stats)
	}
	rcv.Reset()
	events, stats := rcv.Snapshot()
	if stats.Total != 0 || stats.Parsed != 0 || len(events) != 0 {
		t.Fatalf("重置后应为空: events=%d stats=%+v", len(events), stats)
	}
}

package main

import (
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
)

// TestDecodeOutputGBK 中文 Windows 的 ping 输出是 GBK/cp936（「时间<1ms」的字节不是合法 UTF-8）：
// 转码后应能被 rttRe 匹配，否则真实桌面环境会误判为不可达。
func TestDecodeOutputGBK(t *testing.T) {
	text := "来自 127.0.0.1 的回复: 字节=32 时间<1ms TTL=128\r\n"
	gbk, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	decoded := decodeOutput(gbk)
	m := rttRe.FindAllStringSubmatch(decoded, -1)
	if len(m) != 1 || m[0][1] != "1" {
		t.Fatalf("GBK 输出未解析出 RTT: %q → %q", string(gbk), decoded)
	}
}

// TestDecodeOutputEnglish 英文 Windows 输出（UTF-8/ASCII）保持原样可解析。
func TestDecodeOutputEnglish(t *testing.T) {
	out := decodeOutput([]byte("Reply from 127.0.0.1: bytes=32 time=12ms TTL=128\r\n"))
	m := rttRe.FindAllStringSubmatch(out, -1)
	if len(m) != 1 || m[0][1] != "12" {
		t.Fatalf("英文输出未解析出 RTT: %q", out)
	}
}

// TestTableRowOnline 有回包采样时应输出「在线」与统计列。
func TestTableRowOnline(t *testing.T) {
	row := tableRow(pingResult{Host: "127.0.0.1", Sent: 1, Recv: 1, Samples: []float64{1}})
	if len(row) != 6 || row[0] != "127.0.0.1" || row[1] != "在线" || row[5] != "0%" {
		t.Fatalf("表格行不符: %v", row)
	}
}

// TestTableRowUnreachable 无回包且无执行错误时应输出「不可达」与 100% 丢包。
func TestTableRowUnreachable(t *testing.T) {
	row := tableRow(pingResult{Host: "10.255.255.1", Sent: 2})
	if row[1] != "不可达" || row[5] != "100%" {
		t.Fatalf("表格行不符: %v", row)
	}
}

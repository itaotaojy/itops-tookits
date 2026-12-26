// syslog-recv —— 无头命令行 Syslog 接收验证器（不拉起 GUI）。
//
// 用途：在 Linux 服务器（或任意主机）上直接监听 UDP/TCP/TLS 端口，接收并解析 syslog 报文，
// 实时打印每条报文与汇总统计，用于验证发送端是否真的把报文送达、报文内容是否正确。
//
// 示例：
//
//	./syslog-recv --host 0.0.0.0 --port 1514 --udp
//	./syslog-recv --port 1515 --tcp --count 20 --timeout 10
//	./syslog-recv --port 1516 --tls --json
//	./syslog-recv --self-test          # 本机回环自发自收，验证接收程序本身正常后退出
//
// 退出码：收到 ≥ --count 条且全部可解析（count>0）→ 0；否则 1。
// 排查外部收不到时：先 --self-test 确认本机 UDP 栈正常，再用 tcpdump 抓包判断是否被
// 安全组/主机防火墙在网卡前丢弃。
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"sort"
	"strings"
	"time"

	"it-ops-tookits/internal/syslog"
)

func main() {
	var (
		host      = flag.String("host", "0.0.0.0", "监听地址")
		port      = flag.Int("port", 1514, "监听端口")
		udpMode   = flag.Bool("udp", false, "UDP 模式（默认）")
		tcpMode   = flag.Bool("tcp", false, "TCP 模式")
		tlsMode   = flag.Bool("tls", false, "TLS 模式")
		count     = flag.Int("count", 0, "期望收到条数（0 = 不设目标，按 Ctrl+C 停止）")
		timeout   = flag.Float64("timeout", 0, "无新报文多少秒后退出（0 = 不自动退出）")
		maxEvents = flag.Int("max-events", 1000, "内存保留条数")
		asJSON    = flag.Bool("json", false, "汇总以 JSON 输出（默认人类可读）")
		selfTest  = flag.Bool("self-test", false, "本机回环自检：起临时 UDP 端口自发自收一条，验证接收程序本身正常后退出")
	)
	flag.Parse()

	if *selfTest {
		runSelfTest()
		return
	}

	transport := "udp"
	switch {
	case *tlsMode:
		transport = "tls"
	case *tcpMode:
		transport = "tcp"
	case *udpMode:
		transport = "udp"
	}

	rcv := syslog.NewReceiver(syslog.ReceiverConfig{
		Host: *host, Port: *port, Transport: transport, MaxEvents: *maxEvents,
	})
	if err := rcv.Listen(); err != nil {
		fmt.Fprintf(os.Stderr, "监听失败: %v\n", err)
		os.Exit(1)
	}

	ctx, cancel := context.WithCancel(context.Background())
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt)
	go func() {
		<-sigCh
		cancel()
	}()

	lastSeen := time.Now()
	received := 0
	onEvent := func(ev syslog.RecvEvent) {
		switch fmt.Sprint(ev["event"]) {
		case "started":
			fmt.Fprintf(os.Stderr, "监听中：%s/%s，等待报文…\n", ev["addr"], ev["transport"])
		case "received":
			received++
			lastSeen = time.Now()
			parsed, _ := ev["parsed"].(bool)
			if parsed {
				fmt.Printf("#%v [%s/%s] %s %s: %s\n",
					ev["seq"], syslog.FacilityName(intFromAny(ev["facility"])),
					syslog.SeverityName(intFromAny(ev["severity"])), ev["host"], ev["tag"], ev["content"])
			} else {
				fmt.Printf("#%v [未解析] %s: %s\n", ev["seq"], ev["peer"], ev["raw"])
			}
		case "error":
			fmt.Fprintf(os.Stderr, "接收错误: %v\n", ev["error"])
		}
	}

	runErr := make(chan error, 1)
	go func() { runErr <- rcv.Run(ctx, onEvent) }()

	// 超时无新报文自动退出。
	if *timeout > 0 {
		go func() {
			ticker := time.NewTicker(500 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					if time.Since(lastSeen) >= time.Duration(*timeout*float64(time.Second)) && received > 0 {
						cancel()
						return
					}
				}
			}
		}()
	}

	<-runErr
	events, stats := rcv.Snapshot()

	ok := true
	if *count > 0 {
		ok = stats.Total >= *count && stats.Failed == 0
	} else if stats.Total > 0 {
		ok = true
	}

	if *asJSON {
		summary := map[string]any{
			"ok": ok, "transport": transport, "addr": rcv.LocalAddr(),
			"total": stats.Total, "parsed": stats.Parsed, "failed": stats.Failed,
			"facility": stats.Facility, "severity": stats.Severity,
			"samples": sampleLines(events), "uptime_s": stats.UptimeS,
		}
		b, _ := json.MarshalIndent(summary, "", "  ")
		fmt.Println(string(b))
	} else {
		fmt.Println(strings.Repeat("-", 48))
		fmt.Printf("总计 %d 条，可解析 %d 条，未解析 %d 条\n", stats.Total, stats.Parsed, stats.Failed)
		if len(stats.Facility) > 0 {
			fmt.Println("Facility 分布:", kvLine(stats.Facility, syslog.FacilityName))
		}
		if len(stats.Severity) > 0 {
			fmt.Println("Severity 分布:", kvLine(stats.Severity, syslog.SeverityName))
		}
		if ok {
			fmt.Println("结果: 接收正常")
		} else {
			fmt.Println("结果: 接收异常")
		}
	}

	if !ok {
		os.Exit(1)
	}
}

// runSelfTest 本机回环自检：起一个临时 UDP 端口，自发自收一条标准 RFC3164 报文，
// 用来区分"接收程序本身是否正常"和"外部网络/防火墙是否放行"。
func runSelfTest() {
	rcv := syslog.NewReceiver(syslog.ReceiverConfig{
		Host: "127.0.0.1", Port: 0, Transport: "udp", MaxEvents: 100,
	})
	if err := rcv.Listen(); err != nil {
		fmt.Fprintf(os.Stderr, "自检监听失败: %v\n", err)
		os.Exit(1)
	}
	addr := rcv.LocalAddr()
	fmt.Fprintf(os.Stderr, "自检监听：%s（临时端口），回环发送一条…\n", addr)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = rcv.Run(ctx, nil) }()
	time.Sleep(150 * time.Millisecond)

	udpAddr, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "自检地址解析失败: %v\n", err)
		os.Exit(1)
	}
	conn, err := net.DialUDP("udp", nil, udpAddr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "自检连接失败: %v\n", err)
		os.Exit(1)
	}
	defer conn.Close()

	line := "<190>Dec 22 10:00:01 self-test router-01 BGP: loopback probe message"
	if _, err := conn.Write([]byte(line)); err != nil {
		fmt.Fprintf(os.Stderr, "自检发送失败: %v\n", err)
		os.Exit(1)
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		events, stats := rcv.Snapshot()
		if stats.Total >= 1 {
			if stats.Parsed == 1 {
				fmt.Printf("自检通过 ✔ 收到 %d 条，已解析：%s %s: %s\n",
					stats.Total, events[0].Host, events[0].Tag, events[0].Content)
				return
			}
			fmt.Fprintf(os.Stderr, "自检异常：收到 %d 条但解析失败：%q\n", stats.Total, events[0].Raw)
			os.Exit(1)
		}
		if time.Now().After(deadline) {
			fmt.Fprintln(os.Stderr, "自检失败：回环 2 秒内未收到报文（本机 UDP 栈/防火墙异常）")
			os.Exit(1)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func intFromAny(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	}
	return 0
}

func kvLine(m map[int]int, nameOf func(int) string) string {
	keys := make([]int, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%d", nameOf(k), m[k]))
	}
	return strings.Join(parts, ", ")
}

func sampleLines(events []syslog.RecvMsg) []string {
	out := make([]string, 0, len(events))
	for _, e := range events {
		out = append(out, e.Raw)
	}
	return out
}

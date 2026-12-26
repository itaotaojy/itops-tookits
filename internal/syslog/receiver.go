package syslog

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"
)

// ReceiverConfig 接收端监听配置（与发送端 ServerConfig 字段对齐，便于配置档互转）。
type ReceiverConfig struct {
	Host      string `json:"host"`      // 监听地址，0.0.0.0 = 所有网卡
	Port      int    `json:"port"`      // 监听端口；0 = 由内核分配临时端口
	Transport string `json:"transport"` // udp | tcp | tls
	// MaxEvents 内存环形缓冲上限（超出后丢弃最旧的已接收事件），0 = 1000。
	MaxEvents int `json:"max_events"`
}

// RecvMsg 一条已接收报文（解析失败时 Facility/Severity 为 -1，Raw 保留原文）。
type RecvMsg struct {
	Seq      int64  `json:"seq"`
	Received string `json:"received"` // 本机接收时间 RFC3339
	Peer     string `json:"peer"`     // 对端地址
	Ts       string `json:"ts"`
	Host     string `json:"host"`
	Facility int    `json:"facility"`
	Severity int    `json:"severity"`
	Tag      string `json:"tag"`
	Content  string `json:"content"`
	Raw      string `json:"raw"`
	Parsed   bool   `json:"parsed"`
}

// RecvStats 接收统计（由 Receiver 单 goroutine 聚合，读快照加锁）。
type RecvStats struct {
	Total     int         `json:"total"`
	Parsed    int         `json:"parsed"`
	Failed    int         `json:"failed"`
	Facility  map[int]int `json:"facility"`
	Severity  map[int]int `json:"severity"`
	StartedAt string      `json:"started_at"`
	UptimeS   float64     `json:"uptime_s"`
}

// RecvEvent 接收过程事件（与 SendEvent 同构，便于工具层翻译到 Sink）。
type RecvEvent = map[string]any

// Receiver 是 syslog 接收端：在本机监听 UDP/TCP/TLS 端口，收集报文并解析。
// 用途：在 Linux 服务器本机（或任意主机）验证「发送端是否真的把报文送达、报文内容是否正确」。
type Receiver struct {
	cfg ReceiverConfig

	mu      sync.Mutex
	events  []RecvMsg
	stats   RecvStats
	ln      net.Listener // tcp / tls
	udpLn   *net.UDPConn
	running bool
}

// NewReceiver 创建接收端（不立即监听；Listen 后 Run）。
func NewReceiver(cfg ReceiverConfig) *Receiver {
	if cfg.Transport == "" {
		cfg.Transport = "udp"
	}
	if cfg.Host == "" {
		cfg.Host = "0.0.0.0"
	}
	if cfg.MaxEvents <= 0 {
		cfg.MaxEvents = 1000
	}
	return &Receiver{cfg: cfg, stats: RecvStats{Facility: map[int]int{}, Severity: map[int]int{}}}
}

// Listen 绑定监听端口（UDP 套接字 / TCP/TLS 监听器）。
// 成功后 LocalAddr 可拿到实际监听地址（Port=0 时内核分配）。
func (r *Receiver) Listen() error {
	switch r.cfg.Transport {
	case "udp":
		network, laddr, err := resolveUDPAddr(r.cfg.Host, r.cfg.Port)
		if err != nil {
			return err
		}
		ln, err := net.ListenUDP(network, laddr)
		if err != nil {
			return err
		}
		r.udpLn = ln
	case "tcp":
		ln, err := net.Listen("tcp", fmt.Sprintf("%s:%d", r.cfg.Host, r.cfg.Port))
		if err != nil {
			return err
		}
		r.ln = ln
	case "tls":
		// 自检 / Mock 场景：接收端自签证书由 Runner 注入；这里先按空配置尝试，
		// 实际 TLS 测试在调用方提供证书时使用 ListenTLS。
		ln, err := tls.Listen("tcp", fmt.Sprintf("%s:%d", r.cfg.Host, r.cfg.Port), &tls.Config{InsecureSkipVerify: true})
		if err != nil {
			return err
		}
		r.ln = ln
	default:
		return fmt.Errorf("未支持的传输方式: %q", r.cfg.Transport)
	}
	return nil
}

// ListenTLS 以指定 TLS 配置监听（生产接收端可替换为真实证书）。
func (r *Receiver) ListenTLS(conf *tls.Config) error {
	if r.cfg.Transport != "tls" {
		return fmt.Errorf("ListenTLS 仅适用于 tls 传输，当前为 %q", r.cfg.Transport)
	}
	ln, err := tls.Listen("tcp", fmt.Sprintf("%s:%d", r.cfg.Host, r.cfg.Port), conf)
	if err != nil {
		return err
	}
	r.ln = ln
	return nil
}

// resolveUDPAddr 按监听地址显式选定 IPv4/IPv6 协议族，避免 Go 把 "0.0.0.0" 解析成
// 未指定地址后落到 IPv6 通配 socket（在 v6only 内核上会丢弃 IPv4 报文）。
func resolveUDPAddr(host string, port int) (network string, laddr *net.UDPAddr, err error) {
	switch strings.TrimSpace(host) {
	case "", "0.0.0.0", "*":
		return "udp4", &net.UDPAddr{IP: net.IPv4zero, Port: port}, nil
	case "::":
		return "udp6", &net.UDPAddr{IP: net.IPv6unspecified, Port: port}, nil
	}
	ip := net.ParseIP(strings.TrimSpace(host))
	if ip == nil {
		return "", nil, fmt.Errorf("无效的监听地址: %q", host)
	}
	if ip.To4() != nil {
		return "udp4", &net.UDPAddr{IP: ip, Port: port}, nil
	}
	return "udp6", &net.UDPAddr{IP: ip, Port: port}, nil
}

// LocalAddr 返回实际监听地址；未监听返回空串。
func (r *Receiver) LocalAddr() string {
	if r.udpLn != nil {
		return r.udpLn.LocalAddr().String()
	}
	if r.ln != nil {
		return r.ln.Addr().String()
	}
	return ""
}

// Close 关闭监听与活动连接。
func (r *Receiver) Close() error {
	var err error
	if r.udpLn != nil {
		err = r.udpLn.Close()
	}
	if r.ln != nil {
		if e := r.ln.Close(); e != nil && err == nil {
			err = e
		}
	}
	r.mu.Lock()
	r.running = false
	r.mu.Unlock()
	return err
}

// Run 阻塞运行直到 ctx 取消；onEvent 回调 started / received / stats / error 事件。
func (r *Receiver) Run(ctx context.Context, onEvent func(RecvEvent)) error {
	r.mu.Lock()
	r.running = true
	r.stats.StartedAt = time.Now().Format(time.RFC3339)
	r.mu.Unlock()
	defer r.Close()

	emit := func(ev RecvEvent) {
		if onEvent != nil {
			onEvent(ev)
		}
	}

	emit(RecvEvent{
		"event": "started", "host": r.cfg.Host, "port": r.listenPort(),
		"transport": r.cfg.Transport, "addr": r.LocalAddr(),
	})

	if r.cfg.Transport == "udp" {
		return r.runUDP(ctx, emit)
	}
	return r.runTCP(ctx, emit)
}

func (r *Receiver) listenPort() int {
	addr := r.LocalAddr()
	if addr == "" {
		return r.cfg.Port
	}
	if _, port, err := net.SplitHostPort(addr); err == nil {
		var p int
		_, _ = fmt.Sscanf(port, "%d", &p)
		return p
	}
	return r.cfg.Port
}

// runUDP 循环读 UDP 报文；每个数据报一行 syslog。
func (r *Receiver) runUDP(ctx context.Context, emit func(RecvEvent)) error {
	buf := make([]byte, 65535)
	for {
		select {
		case <-ctx.Done():
			emit(RecvEvent{"event": "stopped", "reason": "interrupted"})
			return nil
		default:
		}
		_ = r.udpLn.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		n, peer, err := r.udpLn.ReadFromUDP(buf)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			// 上下文取消 / 套接字关闭属于正常退出。
			select {
			case <-ctx.Done():
				emit(RecvEvent{"event": "stopped", "reason": "interrupted"})
				return nil
			default:
			}
			emit(RecvEvent{"event": "error", "error": err.Error()})
			return err
		}
		r.record(string(buf[:n]), peer.String(), emit)
	}
}

// runTCP 接受连接，按换行（RFC6587  octet-framed 之外的 LF 分隔）切分报文。
func (r *Receiver) runTCP(ctx context.Context, emit func(RecvEvent)) error {
	for {
		select {
		case <-ctx.Done():
			emit(RecvEvent{"event": "stopped", "reason": "interrupted"})
			return nil
		default:
		}
		conn, err := r.ln.Accept()
		if err != nil {
			select {
			case <-ctx.Done():
				emit(RecvEvent{"event": "stopped", "reason": "interrupted"})
				return nil
			default:
			}
			// TLS 握手失败等偶发错误不致命；连接被关闭后继续接受。
			if ne, ok := err.(net.Error); ok && ne.Temporary() {
				time.Sleep(100 * time.Millisecond)
				continue
			}
			emit(RecvEvent{"event": "error", "error": err.Error()})
			return err
		}
		go r.handleConn(conn, emit)
	}
}

// handleConn 读取一条 TCP/TLS 连接上的全部报文（换行分隔）。
func (r *Receiver) handleConn(conn net.Conn, emit func(RecvEvent)) {
	defer conn.Close()
	peer := conn.RemoteAddr().String()
	_ = conn.SetReadDeadline(time.Now().Add(0)) // 非阻塞由下方超时控制
	buf := make([]byte, 0, 65535)
	chunk := make([]byte, 65535)
	for {
		_ = conn.SetReadDeadline(time.Now().Add(30 * time.Second))
		n, err := conn.Read(chunk)
		if n > 0 {
			buf = append(buf, chunk[:n]...)
			for {
				idx := strings.IndexByte(string(buf), '\n')
				if idx < 0 {
					break
				}
				line := string(buf[:idx])
				buf = buf[idx+1:]
				line = strings.TrimRight(line, "\r")
				if strings.TrimSpace(line) != "" {
					r.record(line, peer, emit)
				}
			}
		}
		if err != nil {
			return
		}
	}
}

// record 解析一条报文，更新环形缓冲与统计，并回调 received 事件。
func (r *Receiver) record(line, peer string, emit func(RecvEvent)) {
	line = strings.TrimRight(line, "\r\n")
	year := time.Now().Year()
	ev := RecvMsg{
		Seq:      r.nextSeq(),
		Received: time.Now().Format(time.RFC3339),
		Peer:     peer,
		Raw:      line,
		Facility: -1,
		Severity: -1,
	}
	parsed := false
	if pe, ok := ParseLine(line, year); ok {
		parsed = true
		ev.Parsed = true
		ev.Ts = pe.Ts
		ev.Host = pe.Host
		ev.Facility = pe.Facility
		ev.Severity = pe.Severity
		ev.Tag = pe.Tag
		ev.Content = pe.Content
	}
	event := RecvEvent{
		"event": "received", "seq": ev.Seq, "peer": peer, "parsed": parsed,
		"ts": ev.Ts, "host": ev.Host, "facility": ev.Facility, "severity": ev.Severity,
		"tag": ev.Tag, "content": ev.Content, "raw": ev.Raw,
	}

	r.mu.Lock()
	r.stats.Total++
	if parsed {
		r.stats.Parsed++
		r.stats.Facility[ev.Facility]++
		r.stats.Severity[ev.Severity]++
	} else {
		r.stats.Failed++
	}
	r.events = append(r.events, ev)
	if len(r.events) > r.cfg.MaxEvents {
		drop := len(r.events) - r.cfg.MaxEvents
		r.events = append([]RecvMsg(nil), r.events[drop:]...)
	}
	snap := r.snapshotLocked()
	r.mu.Unlock()

	emit(event)
	emit(RecvEvent{"event": "stats", "total": snap.Total, "parsed": snap.Parsed, "failed": snap.Failed,
		"facility": snap.Facility, "severity": snap.Severity})
}

// nextSeq 取递增序号（调用方需持锁）。
func (r *Receiver) nextSeq() int64 {
	return int64(r.stats.Total) + 1
}

// Snapshot 返回当前事件列表与统计的只读快照。
func (r *Receiver) Snapshot() ([]RecvMsg, RecvStats) {
	r.mu.Lock()
	defer r.mu.Unlock()
	events := make([]RecvMsg, len(r.events))
	copy(events, r.events)
	return events, r.snapshotLocked()
}

// snapshotLocked 复制统计快照（调用方需持锁）。
func (r *Receiver) snapshotLocked() RecvStats {
	fac := make(map[int]int, len(r.stats.Facility))
	for k, v := range r.stats.Facility {
		fac[k] = v
	}
	sev := make(map[int]int, len(r.stats.Severity))
	for k, v := range r.stats.Severity {
		sev[k] = v
	}
	uptime := 0.0
	if r.stats.StartedAt != "" {
		if start, err := time.Parse(time.RFC3339, r.stats.StartedAt); err == nil {
			uptime = round3(time.Since(start).Seconds())
		}
	}
	return RecvStats{
		Total: r.stats.Total, Parsed: r.stats.Parsed, Failed: r.stats.Failed,
		Facility: fac, Severity: sev, StartedAt: r.stats.StartedAt, UptimeS: uptime,
	}
}

// Reset 清空已接收事件与统计（监听保持不变）。
func (r *Receiver) Reset() {
	r.mu.Lock()
	r.events = nil
	r.stats = RecvStats{Facility: map[int]int{}, Severity: map[int]int{}, StartedAt: time.Now().Format(time.RFC3339)}
	r.mu.Unlock()
}

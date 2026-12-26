package syslog

import (
	"context"
	"fmt"
	"math/rand"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// SendEvent 发送过程事件（与原 NDJSON 事件同构，便于工具层翻译到 Sink）。
type SendEvent = map[string]any

// Sender 发送/Mock 引擎：模板池加权随机、变量填充、限速、故障注入、断线重连。
type Sender struct {
	cfg Config
	rnd *rand.Rand

	// 运行统计（由 Run 内单 goroutine 读写，对外仅经事件暴露）。
	sent int
	seq  int
}

// NewSender 创建发送器（不立即连接；连接在 Run 内建立，失败由事件上报）。
func NewSender(cfg Config) *Sender {
	return &Sender{cfg: cfg, rnd: rand.New(rand.NewSource(time.Now().UnixNano()))}
}

// Run 阻塞运行直到 ctx 取消、持续时长到达或连续出错；onEvent 回调发送过程事件。
func (s *Sender) Run(ctx context.Context, onEvent func(SendEvent)) error {
	cfg := s.cfg
	transport := cfg.Server.Transport
	if transport == "" {
		transport = "udp"
	}
	tr, err := NewTransport(transport, cfg.Server.Host, cfg.Server.Port)
	if err != nil {
		return err
	}
	defer func() { _ = tr.Close() }()

	maxRate := cfg.Server.MaxRate
	if maxRate <= 0 {
		maxRate = 100
	}
	duration := cfg.Server.Duration
	maxCount := cfg.Server.MaxCount
	aggregate := maxRate > 200

	emit(SendEvent{
		"event": "started", "host": cfg.Server.Host, "port": cfg.Server.Port,
		"transport": transport, "templates": len(cfg.Templates), "max_rate": maxRate,
	}, onEvent)

	interval := time.Second / time.Duration(maxRate)
	start := time.Now()
	consecutive := 0
	// TCP/TLS 连续 3 次出错即判定断线；UDP 无连接，放宽到 20 次避免偶发丢包误杀，
	// 但远端彻底不可达（ICMP 不可达）时也不会无限刷错误日志。
	maxConsecutive := 3
	if transport == "udp" {
		maxConsecutive = 20
	}
	reason := "normal"
	batchCount := 0
	lastBatch := start

	// 逐条发送结果（pulse）：非聚合模式随 "sent" 事件逐条上报（带报文原文）；
	// 聚合模式（>200 条/s）按 100ms 批次上报 "pulse_batch"（含条数、末条序号与末条样本），避免事件洪水。
	pulseCount, pulseFirst, pulseLastSeq, pulseLastSize := 0, 0, 0, 0
	pulseLastText := ""
	lastPulse := start
	flushPulse := func() {
		if pulseCount == 0 {
			return
		}
		emit(SendEvent{
			"event": "pulse_batch", "count": pulseCount, "first_seq": pulseFirst,
			"seq": pulseLastSeq, "size": pulseLastSize, "text": pulseLastText,
		}, onEvent)
		pulseCount, pulseFirst = 0, 0
	}

loop:
	for {
		select {
		case <-ctx.Done():
			reason = "interrupted"
			break loop
		default:
		}
		if duration > 0 && time.Since(start) >= time.Duration(duration*float64(time.Second)) {
			break
		}
		if maxCount > 0 && s.sent >= maxCount {
			reason = "count"
			break
		}
		s.seq++
		_, severity, data, perr := s.build(s.seq, true)
		if perr != nil {
			emit(SendEvent{"event": "error", "error": perr.Error(), "seq": s.seq}, onEvent)
			_ = tr.Close()
			consecutive++
			if consecutive >= maxConsecutive {
				reason = "error"
				break
			}
			time.Sleep(200 * time.Millisecond)
			tr, err = NewTransport(transport, cfg.Server.Host, cfg.Server.Port)
			if err != nil {
				emit(SendEvent{"event": "error", "error": err.Error()}, onEvent)
				continue
			}
			continue
		}
		if err := tr.Send(data); err != nil {
			emit(SendEvent{"event": "error", "error": err.Error(), "seq": s.seq, "size": len(data), "text": string(data)}, onEvent)
			_ = tr.Close()
			consecutive++
			if consecutive >= maxConsecutive {
				reason = "error"
				break
			}
			time.Sleep(200 * time.Millisecond)
			tr, err = NewTransport(transport, cfg.Server.Host, cfg.Server.Port)
			if err != nil {
				emit(SendEvent{"event": "error", "error": err.Error()}, onEvent)
				continue
			}
			continue
		}
		consecutive = 0
		s.sent++

		if aggregate {
			if pulseCount == 0 {
				pulseFirst = s.seq
			}
			pulseCount++
			pulseLastSeq, pulseLastSize, pulseLastText = s.seq, len(data), string(data)
			if time.Since(lastPulse) >= 100*time.Millisecond {
				flushPulse()
				lastPulse = time.Now()
			}
			batchCount++
			if time.Since(lastBatch) >= 500*time.Millisecond {
				emit(SendEvent{"event": "sent_batch", "count": batchCount, "last_seq": s.seq, "sent_total": s.sent}, onEvent)
				batchCount = 0
				lastBatch = time.Now()
			}
		} else {
			emit(SendEvent{"event": "sent", "seq": s.seq, "severity": severity, "size": len(data), "text": string(data)}, onEvent)
		}

		// 按开始时间对齐限速，避免累计漂移。
		target := start.Add(time.Duration(s.seq) * interval)
		if sleep := time.Until(target); sleep > 0 {
			select {
			case <-ctx.Done():
				reason = "interrupted"
				break loop
			case <-time.After(sleep):
			}
		}
	}

	if aggregate && batchCount > 0 {
		emit(SendEvent{"event": "sent_batch", "count": batchCount, "last_seq": s.seq, "sent_total": s.sent}, onEvent)
	}
	flushPulse()
	emit(SendEvent{
		"event": "stopped", "reason": reason, "sent_total": s.sent,
		"duration_s": round3(time.Since(start).Seconds()),
	}, onEvent)
	if reason == "error" {
		return fmt.Errorf("发送连续出错，已停止")
	}
	return nil
}

// build 组装一条报文（含模板选择、变量填充、编码、故障注入）。
func (s *Sender) build(seq int, doChaos bool) (line string, severity int, data []byte, err error) {
	cfg := s.cfg
	// 原样字节模式：不选模板、不渲染变量、不重新编码，字节与粘贴内容完全一致。
	if cfg.Message.Verbatim != "" {
		severity = cfg.Message.Severity
		line = cfg.Message.Verbatim
		if doChaos {
			line = applyChaos(line, cfg.Chaos, s.rnd, seq)
		}
		return line, severity, []byte(line), nil
	}
	tmpl := s.pickTemplate()
	severity = cfg.Message.Severity
	if tmpl.Severity >= 0 {
		severity = tmpl.Severity
	}
	vars := s.makeVars(seq)
	body := render(tmpl.Pattern, vars)
	enc, err := EncoderFor(cfg.Message.Format)
	if err != nil {
		return "", 0, nil, err
	}
	msg := cfg.Message
	msg.Severity = severity
	msg.Timestamp = resolveTimestamp(cfg.Message, seq, body)
	line = enc.Encode(msg, seq, vars, body)
	if doChaos {
		line = applyChaos(line, cfg.Chaos, s.rnd, seq)
	}
	return line, severity, []byte(line), nil
}

// pickTemplate 按权重加权随机选一条模板；权重和为 0 时均匀取第一条。
func (s *Sender) pickTemplate() TemplateConfig {
	tmpls := s.cfg.Templates
	if len(tmpls) == 1 {
		return tmpls[0]
	}
	total := 0.0
	for _, t := range tmpls {
		w := t.Weight
		if w < 0 {
			w = 0
		}
		total += w
	}
	if total <= 0 {
		return tmpls[s.rnd.Intn(len(tmpls))]
	}
	r := s.rnd.Float64() * total
	for _, t := range tmpls {
		w := t.Weight
		if w < 0 {
			w = 0
		}
		r -= w
		if r <= 0 {
			return t
		}
	}
	return tmpls[len(tmpls)-1]
}

var varRe = regexp.MustCompile(`\{(\w+)\}`)

// render 模板变量替换；未知变量原样保留。
func render(pattern string, vars map[string]string) string {
	return varRe.ReplaceAllStringFunc(pattern, func(m string) string {
		name := m[1 : len(m)-1]
		if v, ok := vars[name]; ok {
			return v
		}
		return m
	})
}

// bodyTimeRe 匹配防火墙正文里的 time="Unix秒"（10 位）；
// 13 位毫秒 timestamp 因词边界不匹配而被排除。
var bodyTimeRe = regexp.MustCompile(`(?:^|\s)time="?(\d{10})"?\b`)

// resolveTimestamp 按时间来源计算第 seq 条报文的头时间：
//   - body：取正文 time=Unix 秒，按序号逐秒递增；解析失败回落当前时间；
//   - fixed：取配置的固定起始时间，按序号逐秒递增；
//   - 其他（now/空）：返回零值，由编码器取 time.Now()。
func resolveTimestamp(msg MessageConfig, seq int, body string) time.Time {
	offset := time.Duration(seq-1) * time.Second
	switch msg.TimeSource {
	case "body":
		if m := bodyTimeRe.FindStringSubmatch(body); m != nil {
			if sec, err := strconv.ParseInt(m[1], 10, 64); err == nil {
				return time.Unix(sec, 0).Add(offset)
			}
		}
	case "fixed":
		raw := strings.TrimSpace(msg.FixedTime)
		if raw != "" {
			for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05"} {
				if t, err := time.ParseInLocation(layout, raw, time.Local); err == nil {
					return t.Add(offset)
				}
			}
		}
	}
	return time.Time{}
}

// PreviewItem 是一条不发送的预览报文。
type PreviewItem struct {
	Seq      int     `json:"seq"`
	Severity int     `json:"severity"`
	Weight   float64 `json:"weight"`
	Line     string  `json:"line"`
	Bytes    int     `json:"bytes"`
}

// PreviewTemplates 按消息内容逐条生成预览：每条模板（每行消息）生成 1 条、保持书写顺序，
// 不再按固定条数随机凑数；原样字节模式或没有模板时回退为生成 1 条。
// 返回的 Severity / Weight 为该模板实际生效的级别与权重，供预览界面一并展示。
func PreviewTemplates(cfg Config) ([]PreviewItem, error) {
	if cfg.Message.Verbatim != "" || len(cfg.Templates) == 0 {
		items, err := Preview(cfg, 1)
		if err != nil {
			return nil, err
		}
		for i := range items {
			if len(cfg.Templates) == 1 {
				items[i].Weight = cfg.Templates[0].Weight
			} else if items[i].Weight == 0 {
				items[i].Weight = 1
			}
		}
		return items, nil
	}
	items := make([]PreviewItem, 0, len(cfg.Templates))
	for i, tpl := range cfg.Templates {
		one := cfg
		one.Templates = []TemplateConfig{tpl}
		s := NewSender(one)
		line, severity, data, err := s.build(1, false)
		if err != nil {
			return nil, err
		}
		items = append(items, PreviewItem{Seq: i + 1, Severity: severity, Weight: tpl.Weight, Line: line, Bytes: len(data)})
	}
	return items, nil
}

// Preview 复用真实模板/变量/编码逻辑生成最多 n 条报文，不发送、不注入故障。
// n 超出 [1,100] 时收敛到默认/上限，避免一次性生成过多内容。
func Preview(cfg Config, n int) ([]PreviewItem, error) {
	if n <= 0 {
		n = 5
	}
	if n > 100 {
		n = 100
	}
	s := NewSender(cfg)
	items := make([]PreviewItem, 0, n)
	for i := 1; i <= n; i++ {
		line, severity, data, err := s.build(i, false)
		if err != nil {
			return nil, err
		}
		items = append(items, PreviewItem{Seq: i, Severity: severity, Line: line, Bytes: len(data)})
	}
	return items, nil
}

// applyChaos 按比例注入故障：非标准行 / 非法 PRI / 尾部截断。
func applyChaos(line string, c ChaosConfig, rnd *rand.Rand, seq int) string {
	r := rnd.Float64()
	if r < c.NonStandard {
		return fmt.Sprintf("non-standard syslog garbage seq=%d", seq)
	}
	if r < c.NonStandard+c.BadPri {
		return badPriRe.ReplaceAllString(line, "<abc>")
	}
	if cutBound := c.NonStandard + c.BadPri + c.Truncate; r < cutBound {
		raw := []byte(line)
		maxCut := len(raw) / 4
		if maxCut > 20 {
			maxCut = 20
		}
		if maxCut < 1 {
			return line
		}
		cut := 1 + rnd.Intn(maxCut)
		if cut >= len(raw) {
			cut = len(raw) - 1
		}
		return strings.ReplaceAll(string(raw[:len(raw)-cut]), "\r", "")
	}
	return line
}

// ---------- 变量池 ----------

var (
	ifNames  = append(prefix("eth-", 0, 32), prefix("Gi0/", 1, 24)...)
	ports    = []int{1, 2, 10, 24, 48}
	bgpState = []string{"Established", "Idle", "Connect", "Active"}
	internal = [][4]int{{10, 0, 0, 0}, {172, 16, 0, 0}, {192, 168, 0, 0}}
	domains  = []string{
		"self.events.data.microsoft.com", "www.baidu.com", "mail.google.com",
		"cdn.jsdelivr.net", "api.weixin.qq.com", "dns.google", "github.com",
		"update.microsoft.com", "www.bing.com", "npmjs.io",
	}
	zones     = []string{"trust", "untrust", "dmz"}
	locales   = []string{"美国", "中国", "日本", "德国", "新加坡", "韩国", "英国"}
	actions   = []string{"permit", "deny"}
	dnsTypes  = []string{"A", "AAAA", "CNAME"}
	dnsRCodes = []string{"0", "3", "5"}
)

func prefix(p string, start, end int) []string {
	out := make([]string, 0, end-start)
	for i := start; i < end; i++ {
		out = fmtAppend(out, p+fmt.Sprint(i))
	}
	return out
}

func fmtAppend(s []string, v string) []string { return append(s, v) }

func (s *Sender) makeVars(seq int) map[string]string {
	r := s.rnd
	now := time.Now()
	v := map[string]string{
		"seq":          fmt.Sprint(seq),
		"ts":           now.Format("2006-01-02T15:04:05"),
		"ifname":       ifNames[r.Intn(len(ifNames))],
		"port":         fmt.Sprint(ports[r.Intn(len(ports))]),
		"ip":           randIP(r, false),
		"bgpstate":     bgpState[r.Intn(len(bgpState))],
		"hostname":     s.cfg.Message.Hostname,
		"ip_src":       randIP(r, true),
		"ip_dst":       randIP(r, false),
		"port_src":     fmt.Sprint(1024 + r.Intn(64512)),
		"session_id":   fmt.Sprint(1000000 + r.Intn(9000000)),
		"serial":       fmt.Sprintf("x%06d", r.Intn(1000000)),
		"domain":       domains[r.Intn(len(domains))],
		"dns_host":     randIP(r, false),
		"dns_type":     dnsTypes[r.Intn(len(dnsTypes))],
		"dns_rcode":    dnsRCodes[r.Intn(len(dnsRCodes))],
		"dns_trans_id": fmt.Sprint(1 + r.Intn(65535)),
		"dns_ttl":      fmt.Sprint([]int{0, 5, 10, 30, 60}[r.Intn(4)]),
		"dns_len":      fmt.Sprint(24 + r.Intn(233)),
		"unixtime":     fmt.Sprint(now.Unix()),
		"unixtime_ms":  fmt.Sprint(now.UnixMilli()),
		"session_time": fmt.Sprint(r.Intn(3601)),
		"sess_nth":     fmt.Sprint(1 + r.Intn(9)),
		"duration":     fmt.Sprint(r.Intn(6)),
		"action":       actions[r.Intn(len(actions))],
		"zone_src":     zones[r.Intn(len(zones))],
		"zone_dst":     zones[r.Intn(len(zones))],
		"locale_dst":   locales[r.Intn(len(locales))],
		"app_risk":     fmt.Sprint(1 + r.Intn(5)),
	}
	return v
}

func randIP(r *rand.Rand, internalNet bool) string {
	if internalNet {
		n := internal[r.Intn(len(internal))]
		return fmt.Sprintf("%d.%d.%d.%d", n[0], n[1], r.Intn(256), 1+r.Intn(254))
	}
	return fmt.Sprintf("%d.%d.%d.%d", 1+r.Intn(223), r.Intn(256), r.Intn(256), 1+r.Intn(254))
}

// ---------- 自检 ----------

// ProbeResult 自检结果。
type ProbeResult struct {
	OK        bool    `json:"ok"`
	Sent      string  `json:"sent,omitempty"`
	Received  string  `json:"received,omitempty"`
	LatencyMS float64 `json:"latency_ms,omitempty"`
	Error     string  `json:"error,omitempty"`
}

// SelfProbe 本地 UDP 自发自收一条报文并比对（不注入故障）。
func SelfProbe(cfg Config) ProbeResult {
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		return ProbeResult{OK: false, Error: err.Error()}
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))

	s := NewSender(cfg)
	line, _, data, err := s.build(1, false)
	if err != nil {
		return ProbeResult{OK: false, Error: err.Error()}
	}
	addr := conn.LocalAddr().(*net.UDPAddr)
	t0 := time.Now()
	if _, err := conn.WriteToUDP(data, addr); err != nil {
		return ProbeResult{OK: false, Error: err.Error()}
	}
	buf := make([]byte, 65535)
	n, _, err := conn.ReadFromUDP(buf)
	if err != nil {
		return ProbeResult{OK: false, Error: "本机 UDP 自发自收超时（防火墙或 socket 异常）"}
	}
	received := strings.TrimRight(string(buf[:n]), "\r\n")
	return ProbeResult{
		OK:        received == line,
		Sent:      line,
		Received:  received,
		LatencyMS: round3(float64(time.Since(t0).Microseconds()) / 1000),
	}
}

func emit(ev SendEvent, onEvent func(SendEvent)) {
	if onEvent != nil {
		onEvent(ev)
	}
}

func round3(v float64) float64 {
	return float64(int(v*1000+0.5)) / 1000
}

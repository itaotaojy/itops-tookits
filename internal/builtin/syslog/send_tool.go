package syslog

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"strconv"
	"strings"
	"sync"
	"time"

	"it-ops-tookits/internal/model"
	"it-ops-tookits/internal/store"
	"it-ops-tookits/internal/syslog"
	"it-ops-tookits/internal/tool"
)

// evText 把事件字段转成字符串（缺失或 nil → ""）。
func evText(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

// pulseDigest 报文指纹：FNV-1A 32 位，8 位十六进制大写（与界面「指纹 FNV」一致）。
func pulseDigest(text string) string {
	if text == "" {
		return ""
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(text))
	return fmt.Sprintf("%08X", h.Sum32())
}

// SendTool 是内置工具「Syslog 发送（mock）」：配置档（tool_profiles 表）+ 启停 Go 发送引擎 + 自检 probe。
type SendTool struct {
	st   *store.Store
	root string

	runMu  sync.Mutex
	cancel context.CancelFunc
	sender *syslog.Sender
	state  string // stopped | starting | running
}

// NewSendTool 创建 Syslog 发送工具。
func NewSendTool(st *store.Store, projectRoot string) *SendTool {
	return &SendTool{st: st, root: projectRoot, state: "stopped"}
}

// ---------- 界面枚举文案（同时作为表单提交值，Visible 联动按这些字面量匹配） ----------

const (
	fmt5424 = "RFC 5424（推荐）"
	fmt3164 = "RFC 3164（传统格式）"
	fmtRaw  = "纯正文 Raw（无 syslog 头）"
	fmtTpl  = "自定义整行模板"

	stopCont  = "持续发送，直到手动停止"
	stopCount = "按总条数停止"
	stopDur   = "按时长停止"

	tsNow   = "使用发送时的当前时间"
	tsBody  = "按正文 time 字段回放"
	tsFixed = "使用固定起始时间"
)

func formatOptions() []string { return []string{fmt5424, fmt3164, fmtRaw, fmtTpl} }
func stopOptions() []string   { return []string{stopCont, stopCount, stopDur} }
func timeOptions() []string   { return []string{tsNow, tsBody, tsFixed} }

// normalizeFormat 把界面文案或内部格式 token 归一化为 rfc5424/rfc3164/raw/template。
func normalizeFormat(v string) string {
	s := strings.ToLower(strings.TrimSpace(v))
	switch {
	case strings.Contains(s, "5424"):
		return "rfc5424"
	case strings.Contains(s, "3164"):
		return "rfc3164"
	case strings.Contains(s, "raw") || strings.Contains(s, "纯正文"):
		return "raw"
	case strings.Contains(s, "自定义") || strings.Contains(s, "template") || strings.Contains(s, "custom"):
		return "template"
	}
	return "rfc5424"
}

// formatLabel 内部 token → 界面选项文案（用于配置档回填）。
func formatLabel(token string) string {
	switch token {
	case "rfc3164":
		return fmt3164
	case "raw":
		return fmtRaw
	case "template":
		return fmtTpl
	default:
		return fmt5424
	}
}

func normalizeStop(v string) string {
	switch {
	case strings.Contains(v, "条数") || strings.EqualFold(v, "count"):
		return "count"
	case strings.Contains(v, "时长") || strings.EqualFold(v, "duration"):
		return "duration"
	default:
		return "continuous"
	}
}

func stopLabel(mode string) string {
	switch mode {
	case "count":
		return stopCount
	case "duration":
		return stopDur
	default:
		return stopCont
	}
}

func normalizeTime(v string) string {
	switch {
	case strings.Contains(v, "正文") || strings.EqualFold(v, "body"):
		return "body"
	case strings.Contains(v, "固定") || strings.EqualFold(v, "fixed"):
		return "fixed"
	default:
		return "now"
	}
}

func timeLabel(mode string) string {
	switch mode {
	case "body":
		return tsBody
	case "fixed":
		return tsFixed
	default:
		return tsNow
	}
}

func facilityOptions() []string {
	out := make([]string, 0, len(facilityNames))
	for i, n := range facilityNames {
		out = append(out, fmt.Sprintf("%d · %s", i, n))
	}
	return out
}

func severityEnumOptions() []string {
	out := make([]string, 0, len(severityNames))
	for i, n := range severityNames {
		out = append(out, fmt.Sprintf("%d · %s", i, n))
	}
	return out
}

// enumInt 解析 "23 · local7" / "23" → 23；非法返回 def。
func enumInt(v string, def int) int {
	v = strings.TrimSpace(v)
	if i := strings.Index(v, " · "); i > 0 {
		v = v[:i]
	}
	if i := strings.IndexAny(v, " ·"); i > 0 {
		v = v[:i]
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return def
	}
	return n
}

func dashOrEmpty(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return "-"
	}
	return v
}

// Descriptor 工具描述。
func (t *SendTool) Descriptor() tool.Descriptor {
	return tool.Descriptor{
		ID:    SendToolID,
		Group: tool.GroupMock,
		Name:  "Syslog 发送",
		Icon:  "send",
		Kind:  "builtin",
		Order: 2,
		Pages: []tool.Page{
			{
				ID:    "console",
				Title: "Syslog 发送",
				Views: []tool.ViewSpec{
					{
						ID: "send-form", Kind: tool.ViewForm, Title: "发送配置",
						Form: &tool.FormSpec{
							Note: "粘贴一条现场报文可自动填充；确认目标地址与消息内容后即可发送。",
							Fields: []tool.Field{
								// 1) 配置名称置顶
								{Key: "name", Label: "配置名称", Kind: "text", Section: "配置", Default: "default", Placeholder: "例如：出口防火墙-DNS 回放"},

								// 2) 现场示例一键解析（按钮紧贴输入框下方，由「解析并填充」动作回填）
								{Key: "sample_raw", Label: "用一条真实报文自动填充（可选）", Kind: "textarea", Section: "从现场报文开始", Height: 78,
									Placeholder: "把设备导出的一整行 syslog 粘贴到这里，然后点击下方「解析并填充」",
									Hint:        "自动识别 RFC3164/5424 头、主机、级别、进程号与正文 KV 字段；不会自动发送。",
									InlineActions: []tool.FieldAction{
										{ActionID: "import_sample", Label: "解析并填充", Primary: true},
									}},

								// 3) 发送目标
								{Key: "host", Label: "目标地址", Kind: "text", Section: "发送目标", Row: "target", Default: "127.0.0.1", Placeholder: "IP 或域名"},
								{Key: "port", Label: "端口", Kind: "text", Row: "target", Width: 120, Default: "1514", Hint: "建议 1514；514 为特权端口"},
								{Key: "transport", Label: "传输协议", Kind: "enum", Row: "target", Width: 120, Options: []string{"udp", "tcp", "tls"}, Default: "udp"},

								// 4) 报文格式与头部（按格式联动显隐）
								{Key: "format", Label: "报文格式", Kind: "enum", Section: "报文格式与头部", Default: fmt5424, Options: formatOptions(),
									Hint: "标准设备一般为 RFC5424 或 RFC3164；只发正文选 Raw；需要完全自定义头部选整行模板。"},
								{Key: "facility", Label: "Facility", Kind: "enum", Row: "pri", Width: 200, Default: "23 · local7", Options: facilityOptions(),
									Visible: map[string][]string{"format": {fmt5424, fmt3164, fmtTpl}}},
								{Key: "severity", Label: "默认级别", Kind: "enum", Row: "pri", Width: 200, Default: "6 · info", Options: severityEnumOptions(),
									Visible: map[string][]string{"format": {fmt5424, fmt3164, fmtTpl}}},
								{Key: "hostname", Label: "主机 HOSTNAME", Kind: "text", Row: "ident", Default: "mock-router-01",
									Visible: map[string][]string{"format": {fmt5424, fmt3164, fmtTpl}}},
								{Key: "tag", Label: "应用 TAG / APP-NAME", Kind: "text", Row: "ident", Default: "mockd",
									Visible: map[string][]string{"format": {fmt5424, fmt3164, fmtTpl}}},
								{Key: "procid", Label: "PROCID", Kind: "text", Row: "ident5424", Width: 150, Default: "-", Placeholder: "-",
									Visible: map[string][]string{"format": {fmt5424, fmtTpl}}},
								{Key: "msgid", Label: "MSGID", Kind: "text", Row: "ident5424", Width: 150, Default: "-", Placeholder: "-",
									Visible: map[string][]string{"format": {fmt5424, fmtTpl}}},
								{Key: "sd", Label: "STRUCTURED-DATA", Kind: "text", Row: "ident5424", Width: 200, Default: "-", Placeholder: "-",
									Visible: map[string][]string{"format": {fmt5424, fmtTpl}}},
								{Key: "pid3164", Label: "进程号 PID（显示为 TAG[pid]）", Kind: "text", Width: 220,
									Visible: map[string][]string{"format": {fmt3164}}},
								{Key: "header_template", Label: "整行模板", Kind: "textarea", Height: 64,
									Default: "<{pri}>1 {ts} {hostname} {app} {procid} {msgid} {sd} {body}",
									Hint:    "可用占位：{pri} {ts} {ts3164} {hostname} {app} {procid} {pid} {msgid} {sd} {body}；正文变量仍可写在消息内容里。",
									Visible: map[string][]string{"format": {fmtTpl}}},

								// 5) 消息正文
								{Key: "templates", Label: "消息内容（每行一条，发送时随机选取）", Kind: "textarea", Section: "消息内容", Height: 168,
									Default:     "interface {ifname} link down, port {port} | 3 | 1\nBGP neighbor {ip} went to {bgpstate} | 6 | 3",
									Placeholder: "可直接写普通文本；也可点下方变量插入动态值",
									Presets: []tool.TemplatePreset{
										{Label: "接口 Up/Down", Value: "interface {ifname} link down, line protocol down (port {port}) | 3\ninterface {ifname} link up, line protocol up (port {port}) | 6"},
										{Label: "BGP 邻居状态", Value: "BGP neighbor {ip} changed state to {bgpstate} | 4"},
										{Label: "登录认证失败", Value: "sshd: authentication failed for user admin from {ip_src} port {port_src} | 4"},
										{Label: "防火墙拒绝", Value: "%FW-4-DENY: {action} {zone_src}->{zone_dst} src={ip_src}:{port_src} dst={ip_dst}:{port} | 4"},
										{Label: "DNS 查询", Value: "dns query {domain} type {dns_type} from {ip_src} rcode={dns_rcode} | 6"},
										{Label: "设备心跳", Value: "device {hostname} seq={seq} health check ok at {ts} | 6"},
									},
									VarGroups: []tool.VarGroup{
										{Label: "接口 / 设备", Tokens: []string{"{ifname}", "{port}", "{hostname}", "{seq}"}},
										{Label: "网络 / 安全", Tokens: []string{"{ip}", "{ip_src}", "{ip_dst}", "{port_src}", "{action}", "{zone_src}", "{zone_dst}"}},
										{Label: "服务 / 时间", Tokens: []string{"{bgpstate}", "{domain}", "{ts}", "{session_id}"}},
									},
									Samples: map[string]string{
										"ifname": "Gi0/1", "port": "24", "hostname": "mock-router-01", "seq": "42",
										"ip": "203.0.113.9", "ip_src": "10.0.0.15", "ip_dst": "203.0.113.9", "port_src": "51820",
										"action": "deny", "zone_src": "untrust", "zone_dst": "trust", "bgpstate": "Established",
										"domain": "www.example.com", "ts": "2026-12-23T10:00:00", "session_id": "1048576",
									},
									Help: "每行一条消息，发送时从多条中按权重随机选取；只写普通文本也可以。\n用 {变量} 插入动态值（如 {ip}、{ifname}），点击下方变量标签即可追加。\n行尾可追加「 | 级别 | 权重」：级别为 0–7，数字越小越严重；权重是该条被选中的相对概率。\n示例：interface {ifname} link down | 3 | 2\n不写级别时使用上方「默认级别」；权重省略时为 1。",
									InlineActions: []tool.FieldAction{
										{ActionID: "preview", Label: "预览报文"},
									}},

								// 6) 发送节奏：停止方式 + 速率
								{Key: "stop_mode", Label: "停止方式", Kind: "enum", Section: "发送节奏", Width: 260, Default: stopCont, Options: stopOptions()},
								{Key: "max_rate", Label: "速率（条/秒）", Kind: "text", Row: "pace", Width: 150, Default: "20", Hint: ">200 时发送事件自动聚合"},
								{Key: "max_count", Label: "总条数", Kind: "text", Row: "pace", Width: 150, Default: "100",
									Visible: map[string][]string{"stop_mode": {stopCount}}},
								{Key: "duration", Label: "时长（秒）", Kind: "text", Row: "pace", Width: 150, Default: "60",
									Visible: map[string][]string{"stop_mode": {stopDur}}},

								// 7) 高级：时间来源 / BOM / 故障注入（预览条数由消息内容行数决定，不再单独配置）
								{Key: "time_source", Label: "报文头时间来源", Kind: "enum", Advanced: true, Section: "时间与编码", Default: tsNow, Options: timeOptions()},
								{Key: "fixed_time", Label: "固定起始时间", Kind: "text", Advanced: true, Width: 220, Placeholder: "2024-09-10T19:14:55+08:00",
									Visible: map[string][]string{"time_source": {tsFixed}}},
								{Key: "bom", Label: "消息体前加 UTF-8 BOM（部分防火墙会带）", Kind: "bool", Advanced: true, Default: "false"},
								{Key: "chaos_truncate", Label: "异常测试：随机截断比例（0-1）", Kind: "text", Advanced: true, Row: "chaos", Width: 210, Default: "0"},
								{Key: "chaos_bad_pri", Label: "非法 PRI 比例（0-1）", Kind: "text", Advanced: true, Row: "chaos", Width: 180, Default: "0"},
								{Key: "chaos_non_standard", Label: "非标准行比例（0-1）", Kind: "text", Advanced: true, Row: "chaos", Width: 180, Default: "0"},
							},
							Buttons: []tool.Button{
								{ActionID: "start", Label: "开始发送", Primary: true},
								{ActionID: "stop", Label: "停止", Danger: true},
								{ActionID: "save_profile", Label: "保存配置档"},
								{ActionID: "delete_profile", Label: "删除配置档", Danger: true},
								{ActionID: "probe", Label: "自检"},
							},
						},
					},
					{
						ID: "profiles", Kind: tool.ViewProfiles, Title: "配置档",
						Profiles: &tool.ProfilesSpec{
							Source:   t.sourceProfileEntries,
							Empty:    "（暂无配置档；点击「新建配置」填写并保存）",
							NewLabel: "新建配置",
							Actions: []tool.ProfileAction{
								{ActionID: "start", Label: "启动", Primary: true, LoadEntry: true},
								{ActionID: "probe", Label: "自检", LoadEntry: true},
								{ActionID: "stop", Label: "停止"},
								{ActionID: "delete_profile", Label: "删除", Danger: true},
							},
						},
					},
					{
						ID: "send-log", Kind: tool.ViewLog, Title: "运行 / 发送日志",
						Log: &tool.LogSpec{Title: "运行 / 发送日志"},
					},
				},
			},
		},
	}
}

// Actions 动作清单。
func (t *SendTool) Actions() []tool.Action {
	return []tool.Action{
		{ID: "start", Label: "启动发送", PageID: "console", LongRunning: true, Run: t.Start},
		{ID: "stop", Label: "停止", PageID: "console", Run: t.actionStop},
		{ID: "preview", Label: "预览报文", PageID: "console", Run: t.actionPreview},
		{ID: "import_sample", Label: "解析并填充", PageID: "console", Run: t.actionImportSample},
		{ID: "save_profile", Label: "保存配置档", PageID: "console", Run: t.actionSaveProfile},
		{ID: "delete_profile", Label: "删除配置档", PageID: "console", Run: t.actionDeleteProfile},
		{ID: "probe", Label: "自检", PageID: "console", Run: t.actionProbe},
	}
}

// ---------- 配置构建 ----------

// isIntToken 判断片段是否为整数（不限制范围，用于识别“位置正确但越界”的级别）。
func isIntToken(s string) bool {
	_, err := strconv.Atoi(strings.TrimSpace(s))
	return err == nil
}

// isWeightToken 判断片段是否为非负权重数字。
func isWeightToken(s string) bool {
	w, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return err == nil && w >= 0
}

// parseTemplates 解析多行消息。行尾可选「| severity」或「| severity | weight」；
// 只有末尾片段确实落在控制后缀的数字位置时才按后缀解析（并校验取值），
// 否则整行（含 |）都作为正文，避免误切防火墙 KV 或普通文本中的竖线。
func parseTemplates(s string, defaultSeverity int) ([]syslog.TemplateConfig, error) {
	out := []syslog.TemplateConfig{}
	for i, raw := range strings.Split(s, "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if line == "" {
			continue
		}
		parts := strings.Split(line, "|")
		n := len(parts)
		item := syslog.TemplateConfig{Pattern: line, Severity: defaultSeverity, Weight: 1.0}

		switch {
		case n >= 3 && isWeightToken(parts[n-1]) && isIntToken(parts[n-2]):
			// 形如「正文 | severity | weight」；severity 越界需明确报错而非吞进正文。
			sev, _ := strconv.Atoi(strings.TrimSpace(parts[n-2]))
			if sev < 0 || sev > 7 {
				return nil, fmt.Errorf("templates 第 %d 行 severity 需为 0-7 的整数: %q", i+1, strings.TrimSpace(parts[n-2]))
			}
			w, _ := strconv.ParseFloat(strings.TrimSpace(parts[n-1]), 64)
			item.Pattern = strings.TrimSpace(strings.Join(parts[:n-2], "|"))
			item.Severity, item.Weight = sev, w
		case n >= 2 && isIntToken(parts[n-1]):
			// 形如「正文 | severity」。
			sev, _ := strconv.Atoi(strings.TrimSpace(parts[n-1]))
			if sev < 0 || sev > 7 {
				return nil, fmt.Errorf("templates 第 %d 行 severity 需为 0-7 的整数: %q", i+1, strings.TrimSpace(parts[n-1]))
			}
			item.Pattern = strings.TrimSpace(strings.Join(parts[:n-1], "|"))
			item.Severity = sev
		}

		if item.Pattern == "" {
			return nil, fmt.Errorf("templates 第 %d 行缺少消息内容", i+1)
		}
		out = append(out, item)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("至少需要一条消息内容")
	}
	return out, nil
}

// buildSendConfig 把表单参数归一化为发送引擎配置。
func buildSendConfig(params map[string]any) (syslog.Config, error) {
	host := strings.TrimSpace(tool.ParamString(params, "host", "127.0.0.1"))
	if host == "" {
		host = "127.0.0.1"
	}
	port, err := strconv.Atoi(strings.TrimSpace(tool.ParamString(params, "port", "1514")))
	if err != nil || port <= 0 || port > 65535 {
		return syslog.Config{}, fmt.Errorf("端口需为 1-65535 的整数")
	}
	transport := strings.TrimSpace(tool.ParamString(params, "transport", "udp"))
	if transport != "udp" && transport != "tcp" && transport != "tls" {
		transport = "udp"
	}

	format := normalizeFormat(tool.ParamString(params, "format", fmt5424))
	hostname := strings.TrimSpace(tool.ParamString(params, "hostname", "mock-router-01"))
	if hostname == "" {
		hostname = "mock-router-01"
	}
	tag := strings.TrimSpace(tool.ParamString(params, "tag", "mockd"))
	if tag == "" {
		tag = "mockd"
	}
	facility := enumInt(tool.ParamString(params, "facility", "23"), 23)
	if facility < 0 || facility > 23 {
		return syslog.Config{}, fmt.Errorf("facility 需为 0-23")
	}
	severity := enumInt(tool.ParamString(params, "severity", "6"), 6)
	if severity < 0 || severity > 7 {
		return syslog.Config{}, fmt.Errorf("severity 需为 0-7")
	}

	maxRate, err := strconv.Atoi(strings.TrimSpace(tool.ParamString(params, "max_rate", "20")))
	if err != nil || maxRate <= 0 {
		return syslog.Config{}, fmt.Errorf("速率上限需为正整数")
	}

	// 停止方式：持续 / 总条数 / 时长。
	// 先宽松解析两个数值；stop_mode 显式存在时严格按模式取用（持续模式下清空隐藏字段残留），
	// 缺省时（旧调用/历史测试）按 duration > max_count 自动推断，保持向后兼容。
	duration, err := strconv.ParseFloat(strings.TrimSpace(tool.ParamString(params, "duration", "0")), 64)
	if err != nil || duration < 0 {
		return syslog.Config{}, fmt.Errorf("持续秒数需为非负数（0 = 一直发送）")
	}
	maxCount, err := strconv.Atoi(strings.TrimSpace(tool.ParamString(params, "max_count", "0")))
	if err != nil || maxCount < 0 {
		return syslog.Config{}, fmt.Errorf("总条数需为非负整数")
	}
	if rawMode, hasMode := params["stop_mode"]; hasMode && strings.TrimSpace(fmt.Sprint(rawMode)) != "" {
		switch normalizeStop(fmt.Sprint(rawMode)) {
		case "count":
			if maxCount <= 0 {
				return syslog.Config{}, fmt.Errorf("按总条数停止时需填写正整数条数")
			}
			duration = 0
		case "duration":
			if duration <= 0 {
				return syslog.Config{}, fmt.Errorf("按时长停止时需填写正数秒数")
			}
			maxCount = 0
		default: // continuous
			duration, maxCount = 0, 0
		}
	} else if duration > 0 {
		maxCount = 0
	} else if maxCount > 0 {
		duration = 0
	}

	// 原样字节模式（send_mode=raw）：跳过模板解析（不需要消息内容），把 sample_raw 逐字节原样发出。
	// 仅剥掉复制/粘贴带来的单个行尾换行（CR/LF），其余头、BOM、空格一律不动。
	// 注意：raw 必须在 parseTemplates 之前分流——raw 配置档不保存 templates，重新载入后再保存不能因「缺消息内容」失败。
	var templates []syslog.TemplateConfig
	verbatim := ""
	if strings.EqualFold(strings.TrimSpace(tool.ParamString(params, "send_mode", "")), "raw") {
		raw := tool.ParamString(params, "sample_raw", "")
		raw = strings.TrimSuffix(raw, "\n")
		raw = strings.TrimSuffix(raw, "\r")
		if strings.TrimSpace(raw) == "" {
			return syslog.Config{}, fmt.Errorf("原样字节模式需要先在「原始报文源」粘贴一条现场报文")
		}
		verbatim = raw
	} else {
		var err error
		templates, err = parseTemplates(tool.ParamString(params, "templates", ""), severity)
		if err != nil {
			return syslog.Config{}, err
		}
	}

	// 时间来源与固定时间校验。
	timeSource := normalizeTime(tool.ParamString(params, "time_source", tsNow))
	fixedTime := strings.TrimSpace(tool.ParamString(params, "fixed_time", ""))
	if timeSource == "fixed" {
		if fixedTime == "" {
			return syslog.Config{}, fmt.Errorf("使用固定起始时间时需填写时间（如 2024-09-10T19:14:55+08:00）")
		}
		if _, err := parseFlexibleTime(fixedTime); err != nil {
			return syslog.Config{}, fmt.Errorf("固定时间格式无法识别：%s", fixedTime)
		}
	}

	chaos := syslog.ChaosConfig{}
	sum := 0.0
	for _, k := range []struct {
		key string
		dst *float64
	}{
		{"truncate", &chaos.Truncate}, {"bad_pri", &chaos.BadPri}, {"non_standard", &chaos.NonStandard},
	} {
		v, err := strconv.ParseFloat(strings.TrimSpace(tool.ParamString(params, "chaos_"+k.key, "0")), 64)
		if err != nil || v < 0 || v > 1 {
			return syslog.Config{}, fmt.Errorf("异常比例 chaos_%s 需为 0-1 之间的小数", k.key)
		}
		*k.dst = v
		sum += v
	}
	if sum > 1 {
		return syslog.Config{}, fmt.Errorf("异常比例之和需 ≤ 1（当前 %.2f）", sum)
	}

	return syslog.Config{
		Server: syslog.ServerConfig{
			Host: host, Port: port, Transport: transport, MaxRate: maxRate,
			Duration: duration, MaxCount: maxCount,
		},
		Message: syslog.MessageConfig{
			Format:         format,
			Hostname:       hostname,
			Facility:       facility,
			Severity:       severity,
			Tag:            tag,
			ProcID:         dashOrEmpty(tool.ParamString(params, "procid", "-")),
			PID:            strings.TrimSpace(tool.ParamString(params, "pid3164", "")),
			MsgID:          dashOrEmpty(tool.ParamString(params, "msgid", "-")),
			SD:             dashOrEmpty(tool.ParamString(params, "sd", "-")),
			BOM:            tool.ParamBool(params, "bom", false),
			TimeSource:     timeSource,
			FixedTime:      fixedTime,
			HeaderTemplate: tool.ParamString(params, "header_template", ""),
			Verbatim:       verbatim,
		},
		Templates: templates,
		Chaos:     chaos,
	}, nil
}

// BuildSendConfig 把表单参数归一化为发送引擎配置。
// 供界面层复用来生成「最终报文」实时预览（与实际发送走同一套编码逻辑）。
func BuildSendConfig(params map[string]any) (syslog.Config, error) {
	return buildSendConfig(params)
}

// parseFlexibleTime 解析固定时间，支持 RFC3339 与常见本地格式。
func parseFlexibleTime(s string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("bad time: %s", s)
}

// ---------- Lifecycle 接口 ----------

// Start 启动 Go 发送引擎（阻塞直到退出或被停止）。
func (t *SendTool) Start(ctx context.Context, params map[string]any, sink tool.Sink) error {
	cfg, err := buildSendConfig(params)
	if err != nil {
		sink.Log("error", "配置错误: "+err.Error())
		return err
	}
	srv, msg := cfg.Server, cfg.Message
	stopDesc := "持续"
	switch {
	case srv.MaxCount > 0:
		stopDesc = fmt.Sprintf("总条数=%d", srv.MaxCount)
	case srv.Duration > 0:
		stopDesc = fmt.Sprintf("时长=%vs", srv.Duration)
	}
	sink.Log("info", fmt.Sprintf("配置：目标 %v:%v/%v 格式=%v hostname=%v 级别=%v 速率≤%v/s 停止=%s 模板=%d 条",
		srv.Host, srv.Port, srv.Transport, msg.Format, msg.Hostname, msg.Severity,
		srv.MaxRate, stopDesc, len(cfg.Templates)))

	runCtx, cancel := context.WithCancel(ctx)
	t.setProc(nil, cancel, "starting")
	sender := syslog.NewSender(cfg)
	t.setSender(sender)

	sent := 0
	lastLog := time.Now()
	var lastSeq, lastSev int

	onEvent := func(ev syslog.SendEvent) {
		// 逐条发送结果（发送记录圆点 / 发送日志）：Sink 实现可选扩展，未实现时忽略。
		ps, _ := sink.(tool.PulseSink)
		switch fmt.Sprint(ev["event"]) {
		case "started":
			addr := fmt.Sprintf("%v:%v", ev["host"], ev["port"])
			tstr := fmt.Sprint(ev["transport"])
			sink.Status(fmt.Sprintf("运行中 %s/%s 已发送 %d 条", addr, tstr, sent))
			sink.Log("ok", fmt.Sprintf("Syslog 发送已启动：%s/%s，模板 %v 条，速率上限 %v 条/秒", addr, tstr, ev["templates"], ev["max_rate"]))
		case "sent":
			sent++
			lastSeq = intFromAny(ev["seq"])
			lastSev = intFromAny(ev["severity"])
			if ps != nil {
				text := evText(ev["text"])
				ps.Pulse(tool.Pulse{Seq: lastSeq, OK: true, Count: 1, Size: intFromAny(ev["size"]), Digest: pulseDigest(text), Text: text})
			}
			if time.Since(lastLog) >= time.Second {
				sink.Log("info", fmt.Sprintf("已发送 %d 条（seq=%d，最近 severity=%s，报文 %v 字节）", sent, lastSeq, SeverityName(lastSev), ev["size"]))
				sink.Status(fmt.Sprintf("运行中 已发送 %d 条", sent))
				lastLog = time.Now()
			}
		case "pulse_batch":
			// 高码率（>200 条/s）聚合批次：一批一个点，列表里显示为「成功 ×N」。
			if ps != nil {
				cnt := intFromAny(ev["count"])
				if cnt < 1 {
					cnt = 1
				}
				text := evText(ev["text"])
				ps.Pulse(tool.Pulse{Seq: intFromAny(ev["seq"]), OK: true, Count: cnt, Size: intFromAny(ev["size"]), Digest: pulseDigest(text), Text: text})
			}
		case "sent_batch":
			sent = intFromAny(ev["sent_total"])
			lastSeq = intFromAny(ev["last_seq"])
			sink.Log("info", fmt.Sprintf("已发送 %d 条（本批 %v 条，最新 seq=%d）", sent, ev["count"], lastSeq))
			sink.Status(fmt.Sprintf("运行中 已发送 %d 条", sent))
			lastLog = time.Now()
		case "error":
			// 带 seq 的错误 = 某一条报文写入失败（一个红点）；不带 seq 的是传输层重建失败，只记系统日志。
			if ps != nil {
				if seq := intFromAny(ev["seq"]); seq > 0 {
					text := evText(ev["text"])
					ps.Pulse(tool.Pulse{Seq: seq, OK: false, Count: 1, Size: intFromAny(ev["size"]), Digest: pulseDigest(text), Text: text, Err: evText(ev["error"])})
				}
			}
			sink.Log("error", fmt.Sprintf("发送错误: %v", ev["error"]))
		case "stopped":
			sink.Log("info", fmt.Sprintf("发送结束：reason=%v，共发送 %v 条，耗时 %vs", ev["reason"], ev["sent_total"], ev["duration_s"]))
		default:
			if b, err := json.Marshal(ev); err == nil {
				sink.Log("info", string(b))
			}
		}
	}

	runErr := sender.Run(runCtx, onEvent)
	t.setProc(nil, nil, "stopped")

	switch {
	case runCtx.Err() != nil:
		sink.Status(fmt.Sprintf("已停止（已发送 %d 条）", sent))
		sink.Log("warn", fmt.Sprintf("Syslog 发送已停止（共发送 %d 条）", sent))
		sink.Toast("Syslog 发送已停止", true)
		return nil
	case runErr != nil:
		sink.Status("已停止")
		sink.Log("error", "Syslog 发送异常退出: "+runErr.Error())
		sink.Toast("Syslog 发送异常退出", false)
		return runErr
	}
	sink.Status(fmt.Sprintf("已结束（共发送 %d 条）", sent))
	sink.Log("ok", fmt.Sprintf("Syslog 发送正常结束（共发送 %d 条）", sent))
	sink.Toast(fmt.Sprintf("发送结束：%d 条", sent), true)
	return nil
}

// Stop 停止发送引擎。
func (t *SendTool) Stop() error {
	t.runMu.Lock()
	cancel := t.cancel
	t.runMu.Unlock()
	if cancel != nil {
		cancel()
	}
	return nil
}

// Status 返回 "running" | "stopped" | "starting"。
func (t *SendTool) Status() string {
	t.runMu.Lock()
	defer t.runMu.Unlock()
	return t.state
}

func (t *SendTool) setProc(sender *syslog.Sender, cancel context.CancelFunc, state string) {
	t.runMu.Lock()
	t.sender = sender
	t.cancel = cancel
	t.state = state
	t.runMu.Unlock()
}

func (t *SendTool) setSender(s *syslog.Sender) {
	t.runMu.Lock()
	t.sender = s
	t.runMu.Unlock()
}

// actionStop 停止动作。
func (t *SendTool) actionStop(ctx context.Context, params map[string]any, sink tool.Sink) error {
	if err := t.Stop(); err != nil {
		return err
	}
	sink.Log("warn", "已请求停止 Syslog 发送")
	return nil
}

// actionPreview 复用真实编码按消息内容逐条生成报文写入日志（不发送、不注入异常）：
// 每条消息（每行模板）生成 1 条，两行就是两条；原样字节模式生成 1 条。
func (t *SendTool) actionPreview(ctx context.Context, params map[string]any, sink tool.Sink) error {
	cfg, err := buildSendConfig(params)
	if err != nil {
		return err
	}
	items, err := syslog.PreviewTemplates(cfg)
	if err != nil {
		return err
	}
	sink.Log("info", fmt.Sprintf("===== 报文预览：共 %d 条（按消息内容逐条生成，仅生成、不会发送）=====", len(items)))
	for _, it := range items {
		sink.Log("info", fmt.Sprintf("#%d [级别 %s(%d) · 权重 %s · %d 字节] %s",
			it.Seq, SeverityName(it.Severity), it.Severity, formatFloat(it.Weight), it.Bytes, it.Line))
	}
	sink.Log("info", "===== 预览结束 =====")
	sink.Toast(fmt.Sprintf("已生成 %d 条预览，见日志区", len(items)), true)
	return nil
}

// actionImportSample 解析粘贴的现场报文并通过 Backfill 回填表单。
func (t *SendTool) actionImportSample(ctx context.Context, params map[string]any, sink tool.Sink) error {
	raw := tool.ParamString(params, "sample_raw", "")
	if strings.TrimSpace(raw) == "" {
		return fmt.Errorf("请先粘贴一条现场报文")
	}
	ps := syslog.ParseSample(raw)

	fill := map[string]any{
		"templates": ps.Body,
		"bom":       ps.BOM,
	}
	if ps.Format != "raw" {
		fill["format"] = formatLabel(ps.Format)
		fill["hostname"] = ps.Hostname
		fill["tag"] = ps.App
		fill["facility"] = fmt.Sprintf("%d · %s", ps.Facility, FacilityName(ps.Facility))
		fill["severity"] = fmt.Sprintf("%d · %s", ps.Severity, SeverityName(ps.Severity))
		switch ps.Format {
		case "rfc5424":
			fill["procid"] = dashOrEmpty(ps.ProcID)
			fill["msgid"] = dashOrEmpty(ps.MsgID)
			fill["sd"] = dashOrEmpty(ps.SD)
		case "rfc3164":
			fill["pid3164"] = ps.PID
		}
	}
	sink.Backfill(fill)

	kindName := map[string]string{
		"kv": "键值对(KV)", "json": "JSON", "cef": "CEF", "leef": "LEEF", "text": "纯文本",
	}[ps.BodyKind]
	head := fmt.Sprintf("已识别为 %s 报文", strings.ToUpper(ps.Format))
	if ps.Format != "raw" {
		head += fmt.Sprintf("，主机=%s 应用=%s 级别=%s", ps.Hostname, ps.App, SeverityName(ps.Severity))
	}
	if kindName != "" {
		head += fmt.Sprintf("；正文为%s", kindName)
		if ps.FieldCount > 0 {
			head += fmt.Sprintf("（约 %d 个字段）", ps.FieldCount)
		}
	}
	if ps.Biz != "" {
		head += "；业务类型：" + ps.Biz
	}
	sink.Log("ok", head)
	for _, w := range ps.Warnings {
		sink.Log("warn", w)
	}
	// 不弹全局 toast：填充成功的确认由页面在「原始报文源」面板内就地给出（状态条 + 按钮短暂确认态），
	// 避免暖色仪器台上突兀出现一块浮层提示。
	return nil
}

// actionSaveProfile 保存配置档（tool_profiles，tool_id=syslog-send，同名更新）。
// 传入 _old_name（当前表单原来对应的配置档名）且与 name 不同 → 原地重命名该配置档：
// 保留原 id 与创建时间，不再另存一份；新名称已被其他配置档占用时报错，避免静默覆盖。
func (t *SendTool) actionSaveProfile(ctx context.Context, params map[string]any, sink tool.Sink) error {
	name := strings.TrimSpace(tool.ParamString(params, "name", ""))
	if name == "" {
		return fmt.Errorf("配置名称不能为空")
	}
	old := strings.TrimSpace(tool.ParamString(params, "_old_name", ""))
	cfg, err := buildSendConfig(params)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	p := &model.ToolProfile{ToolID: SendToolID, Name: name, ConfigJSON: string(raw)}
	existing, err := t.st.ListToolProfiles(SendToolID)
	if err != nil {
		return err
	}
	var named, prev *model.ToolProfile
	for i := range existing {
		if existing[i].Name == name {
			named = &existing[i]
		}
		if old != "" && existing[i].Name == old {
			prev = &existing[i]
		}
	}
	renamedFrom := ""
	switch {
	case old != "" && old != name && prev != nil:
		// 改名：原地更新旧配置档（保留 id / created_at）
		if named != nil && named.ID != prev.ID {
			return fmt.Errorf("配置名称「%s」已被占用，请换一个名称", name)
		}
		p.ID = prev.ID
		renamedFrom = old
	case named != nil:
		p.ID = named.ID
	}
	id, err := t.st.SaveToolProfile(p)
	if err != nil {
		return err
	}
	if renamedFrom != "" {
		sink.Log("ok", fmt.Sprintf("配置档「%s」已重命名为「%s」（id=%d）", renamedFrom, name, id))
		sink.Toast("配置档已重命名并保存", true)
	} else {
		sink.Log("ok", fmt.Sprintf("配置档「%s」已保存（id=%d）", name, id))
		sink.Toast("配置档已保存", true)
	}
	sink.Refresh()
	return nil
}

// actionDeleteProfile 按名称删除配置档（行内动作优先用 _entry_id）。
func (t *SendTool) actionDeleteProfile(ctx context.Context, params map[string]any, sink tool.Sink) error {
	name := strings.TrimSpace(tool.ParamString(params, "name", ""))
	if name == "" {
		name = strings.TrimSpace(tool.ParamString(params, "_entry_id", ""))
	}
	if name == "" {
		return fmt.Errorf("配置名称不能为空")
	}
	existing, err := t.st.ListToolProfiles(SendToolID)
	if err != nil {
		return err
	}
	for i := range existing {
		if existing[i].Name == name {
			if err := t.st.DeleteToolProfile(SendToolID, existing[i].ID); err != nil {
				return err
			}
			sink.Log("ok", fmt.Sprintf("配置档「%s」已删除", name))
			sink.Toast("配置档已删除", true)
			sink.Refresh()
			return nil
		}
	}
	return fmt.Errorf("配置档「%s」不存在", name)
}

// actionProbe 本地 UDP 自发自收自检。
func (t *SendTool) actionProbe(ctx context.Context, params map[string]any, sink tool.Sink) error {
	cfg, err := buildSendConfig(params)
	if err != nil {
		return err
	}
	sink.Log("info", "执行自检：本地 UDP 自发自收")
	res := syslog.SelfProbe(cfg)
	pretty, _ := json.MarshalIndent(res, "", "  ")
	if res.OK {
		sink.Log("ok", fmt.Sprintf("自检通过:\n%s", string(pretty)))
		sink.Toast("自检通过", true)
	} else {
		sink.Log("error", fmt.Sprintf("自检失败:\n%s", string(pretty)))
		sink.Toast("自检失败", false)
	}
	if !res.OK {
		return fmt.Errorf("%s", res.Error)
	}
	return nil
}

// ---------- 列表数据源 / 详情回填 ----------

// sourceProfileEntries 列表卡片数据源：按名称 / 目标地址模糊过滤。
func (t *SendTool) sourceProfileEntries(filter string) ([]tool.ProfileEntry, error) {
	profiles, err := t.st.ListToolProfiles(SendToolID)
	if err != nil {
		return nil, err
	}
	needle := strings.ToLower(strings.TrimSpace(filter))
	out := make([]tool.ProfileEntry, 0, len(profiles))
	for _, p := range profiles {
		var cfg syslog.Config
		_ = json.Unmarshal([]byte(p.ConfigJSON), &cfg)
		target := fmt.Sprintf("%s:%d", cfg.Server.Host, cfg.Server.Port)
		if needle != "" && !strings.Contains(strings.ToLower(p.Name), needle) && !strings.Contains(strings.ToLower(target), needle) {
			continue
		}
		stop := "持续"
		if cfg.Server.MaxCount > 0 {
			stop = fmt.Sprintf("%d 条", cfg.Server.MaxCount)
		} else if cfg.Server.Duration > 0 {
			stop = fmt.Sprintf("%ss", formatFloat(cfg.Server.Duration))
		}
		out = append(out, tool.ProfileEntry{
			ID:     p.Name,
			Title:  p.Name,
			Sub:    target,
			Status: "idle",
			Meta: []string{
				cfg.Server.Transport, cfg.Message.Format,
				fmt.Sprintf("%d/秒", cfg.Server.MaxRate), stop,
			},
		})
	}
	return out, nil
}

// LoadEntry 按配置档名还原表单参数（实现 tool.ProfileLoader）。
func (t *SendTool) LoadEntry(id string) (map[string]any, error) {
	profiles, err := t.st.ListToolProfiles(SendToolID)
	if err != nil {
		return nil, err
	}
	for _, p := range profiles {
		if p.Name != id {
			continue
		}
		var cfg syslog.Config
		_ = json.Unmarshal([]byte(p.ConfigJSON), &cfg)

		stopMode := "continuous"
		if cfg.Server.MaxCount > 0 {
			stopMode = "count"
		} else if cfg.Server.Duration > 0 {
			stopMode = "duration"
		}
		timeSource := cfg.Message.TimeSource
		if timeSource == "" {
			timeSource = "now"
		}

		templates := make([]string, 0, len(cfg.Templates))
		for _, tpl := range cfg.Templates {
			if tpl.Weight != 1.0 {
				templates = append(templates, fmt.Sprintf("%s | %d | %v", tpl.Pattern, tpl.Severity, tpl.Weight))
			} else {
				templates = append(templates, fmt.Sprintf("%s | %d", tpl.Pattern, tpl.Severity))
			}
		}
		return map[string]any{
			"name":               p.Name,
			"host":               cfg.Server.Host,
			"port":               fmt.Sprint(cfg.Server.Port),
			"transport":          cfg.Server.Transport,
			"format":             formatLabel(cfg.Message.Format),
			"hostname":           cfg.Message.Hostname,
			"tag":                cfg.Message.Tag,
			"procid":             dashOrEmpty(cfg.Message.ProcID),
			"msgid":              dashOrEmpty(cfg.Message.MsgID),
			"sd":                 dashOrEmpty(cfg.Message.SD),
			"pid3164":            cfg.Message.PID,
			"header_template":    cfg.Message.HeaderTemplate,
			"facility":           fmt.Sprintf("%d · %s", cfg.Message.Facility, FacilityName(cfg.Message.Facility)),
			"severity":           fmt.Sprintf("%d · %s", cfg.Message.Severity, SeverityName(cfg.Message.Severity)),
			"templates":          strings.Join(templates, "\n"),
			"stop_mode":          stopLabel(stopMode),
			"max_rate":           fmt.Sprint(cfg.Server.MaxRate),
			"max_count":          intOr(cfg.Server.MaxCount, 100),
			"duration":           formatFloat(cfg.Server.Duration),
			"time_source":        timeLabel(timeSource),
			"fixed_time":         cfg.Message.FixedTime,
			"bom":                cfg.Message.BOM,
			"chaos_truncate":     formatFloat(cfg.Chaos.Truncate),
			"chaos_bad_pri":      formatFloat(cfg.Chaos.BadPri),
			"chaos_non_standard": formatFloat(cfg.Chaos.NonStandard),
			"send_mode":          sendModeLabel(cfg.Message.Verbatim != ""),
			"sample_raw":         cfg.Message.Verbatim,
		}, nil
	}
	return nil, fmt.Errorf("配置档「%s」不存在", id)
}

func intOr(v int, def int) string {
	if v <= 0 {
		return fmt.Sprint(def)
	}
	return fmt.Sprint(v)
}

func formatFloat(v float64) string {
	if v == 0 {
		return "0"
	}
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", v), "0"), ".")
}

// sendModeLabel 配置档 → 界面发送语义：有逐字节原文为 raw，否则 regen。
func sendModeLabel(raw bool) string {
	if raw {
		return "raw"
	}
	return "regen"
}

var (
	_ tool.Tool          = (*SendTool)(nil)
	_ tool.Lifecycle     = (*SendTool)(nil)
	_ tool.ProfileLoader = (*SendTool)(nil)
)

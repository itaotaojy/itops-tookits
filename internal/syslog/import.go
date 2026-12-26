package syslog

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ParsedSample 是一条现场报文的解析结果，用于「粘贴示例 → 自动填充」。
type ParsedSample struct {
	Format    string // rfc5424 | rfc3164 | raw
	Facility  int
	Severity  int
	Timestamp string
	Hostname  string
	App       string
	ProcID    string // RFC5424 PROCID
	MsgID     string // RFC5424 MSGID
	SD        string // RFC5424 STRUCTURED-DATA
	PID       string // RFC3164 TAG[pid]
	Body      string
	BOM       bool

	// 正文识别：kv | json | cef | leef | text
	BodyKind   string
	FieldCount int
	Biz        string // 业务类型启发式标签（可空）
	KV         map[string]string

	Warnings []string
}

var (
	kvRe  = regexp.MustCompile(`([A-Za-z_][\w.-]*)\s*=\s*(?:"([^"]*)"|'([^']*)'|(\S+))`)
	priRe = regexp.MustCompile(`^\s*<(\d{1,3})>`)
)

// ParseSample 解析一条粘贴的现场报文。无法识别 syslog 头时退化为 raw，
// 正文仍会做 KV/JSON/CEF 分析，保证「至少把消息体填进去」。
func ParseSample(line string) ParsedSample {
	raw := strings.TrimRight(line, "\r\n")
	ps := ParsedSample{KV: map[string]string{}}

	// 先尝试 RFC5424（现场防火墙主流）。
	if m := rfc5424Re.FindStringSubmatch(raw); m != nil {
		if fac, sev, ok := decodePRIAt(m[1]); ok {
			ps.Format = "rfc5424"
			ps.Facility, ps.Severity = fac, sev
			ps.Timestamp = m[idx5424("ts")]
			ps.Hostname = m[idx5424("host")]
			ps.App = m[idx5424("app")]
			ps.ProcID = dashEmpty(m[idx5424("procid")])
			ps.MsgID = dashEmpty(m[idx5424("msgid")])
			ps.SD = dashEmpty(m[idx5424("sd")])
			ps.setBody(m[idx5424("msg")])
			ps.analyze()
			ps.headerWarnings()
			return ps
		}
	}

	// 再尝试 RFC3164。
	if m := rfc3164Re.FindStringSubmatch(raw); m != nil {
		if fac, sev, ok := decodePRIAt(m[1]); ok {
			ps.Format = "rfc3164"
			ps.Facility, ps.Severity = fac, sev
			ps.Timestamp = normalizeBSDTS(m[idx3164("ts")], time.Now().Year())
			ps.Hostname = m[idx3164("host")]
			ps.App = m[idx3164("tag")]
			ps.PID = m[idx3164("pid")]
			ps.setBody(m[idx3164("msg")])
			ps.analyze()
			ps.headerWarnings()
			return ps
		}
	}

	// 退化：仅正文。
	ps.Format = "raw"
	body := raw
	if loc := priRe.FindStringIndex(raw); loc != nil {
		if _, _, ok := decodePRIAt(raw[loc[0]+1 : loc[1]-1]); !ok {
			ps.Warnings = append(ps.Warnings, "PRI 数值非法或 facility/severity 越界，已按纯正文填充")
		}
	} else if strings.HasPrefix(strings.TrimSpace(raw), "<") {
		ps.Warnings = append(ps.Warnings, "存在无法解析的 PRI 前缀，已按纯正文填充")
	} else {
		ps.Warnings = append(ps.Warnings, "未识别到 RFC3164/5424 报文头，已按「仅正文（Raw）」填充")
	}
	ps.setBody(body)
	ps.analyze()
	return ps
}

func (ps *ParsedSample) setBody(msg string) {
	if strings.HasPrefix(msg, utf8BOM) {
		ps.BOM = true
		msg = strings.TrimPrefix(msg, utf8BOM)
	}
	ps.Body = strings.TrimSpace(msg)
}

// analyze 识别正文结构、提取 KV 并给出业务类型提示。
func (ps *ParsedSample) analyze() {
	body := strings.TrimSpace(ps.Body)
	if body == "" {
		ps.BodyKind = "text"
		return
	}

	switch {
	case strings.HasPrefix(body, "{") && json.Valid([]byte(body)):
		ps.BodyKind = "json"
		var obj map[string]any
		if err := json.Unmarshal([]byte(body), &obj); err == nil {
			ps.FieldCount = len(obj)
			for k, v := range obj {
				ps.KV[k] = anyToKV(v)
			}
		}
	case strings.HasPrefix(body, "CEF:") || strings.Contains(body, "|CEF:"):
		ps.BodyKind = "cef"
		ps.FieldCount = strings.Count(body, "=")
	case strings.HasPrefix(body, "LEEF:"):
		ps.BodyKind = "leef"
		ps.FieldCount = strings.Count(body, "=")
	default:
		matches := kvRe.FindAllStringSubmatch(body, -1)
		if len(matches) >= 3 {
			ps.BodyKind = "kv"
			ps.FieldCount = len(matches)
			for _, m := range matches {
				key := m[1]
				val := m[2]
				if val == "" {
					val = m[3]
				}
				if val == "" {
					val = m[4]
				}
				ps.KV[key] = val
			}
		} else {
			ps.BodyKind = "text"
		}
	}

	ps.Biz = inferBiz(ps.KV, body)

	if ps.BOM {
		ps.Warnings = append(ps.Warnings, "正文前检测到 UTF-8 BOM，已为你开启 BOM 选项")
	}
	if bodyTimeRe.MatchString(ps.Body) {
		ps.Warnings = append(ps.Warnings, "正文含 time=Unix 秒，可在「时间来源」选择「按正文时间回放」")
	}
	if sev, ok := ps.KV["severity"]; ok {
		if n, err := strconv.Atoi(sev); err == nil && ps.Severity >= 0 && n != ps.Severity {
			ps.Warnings = append(ps.Warnings,
				"PRI 中的级别与正文 severity 字段不一致（以 PRI 为准，可手动调整）")
		}
	}
}

func (ps *ParsedSample) headerWarnings() {
	if ps.Format == "rfc5424" {
		if ps.ProcID == "" || ps.ProcID == "-" {
			ps.Warnings = append(ps.Warnings, "PROCID 为占位值「-」，可能是设备未上报进程号")
		}
	}
}

// inferBiz 根据常见防火墙字段推断业务日志类型。
func inferBiz(kv map[string]string, body string) string {
	has := func(keys ...string) bool {
		for _, k := range keys {
			if v, ok := kv[k]; ok && v != "" {
				return true
			}
		}
		return false
	}
	switch {
	case has("dns_domain", "dns_type", "dns_rcode") || strings.Contains(body, "module=\"dns\""):
		return "DNS 日志"
	case has("virus", "threat", "attack", "ips_name") || strings.Contains(body, "module=\"ips\""):
		return "威胁防护"
	case has("session_id") && has("proto", "addr_src"):
		return "会话/流量日志"
	case has("rule") && has("action") && has("addr_src"):
		return "访问控制日志"
	case has("auth_user", "login_user") || strings.Contains(body, "module=\"auth\""):
		return "认证日志"
	case has("url", "http_method"):
		return "URL 过滤日志"
	}
	return ""
}

func anyToKV(v any) string {
	switch n := v.(type) {
	case string:
		return n
	case float64:
		return strconv.FormatFloat(n, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(n)
	case nil:
		return ""
	default:
		b, _ := json.Marshal(n)
		return string(b)
	}
}

func dashEmpty(s string) string {
	s = strings.TrimSpace(s)
	if s == "-" {
		return ""
	}
	return s
}

func decodePRIAt(s string) (int, int, bool) {
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, 0, false
	}
	return DecodePRI(n)
}

func idx5424(name string) int { return rfc5424Re.SubexpIndex(name) }
func idx3164(name string) int { return rfc3164Re.SubexpIndex(name) }

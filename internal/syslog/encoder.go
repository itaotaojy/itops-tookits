package syslog

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
)

// utf8BOM 是部分防火墙导出报文在消息体前携带的 UTF-8 BOM。
const utf8BOM = "\ufeff"

// Encoder 是报文编码 SPI：新格式（厂商头、CEF/LEEF 封装等）实现本接口并
// RegisterEncoder 注册后，发送器可按 MessageConfig.Format 选择。
type Encoder interface {
	Format() string
	// Encode 组装一条完整报文；vars 为模板变量表，body 为已渲染的消息正文。
	Encode(msg MessageConfig, seq int, vars map[string]string, body string) string
}

var encoderMu = sync.RWMutex{}
var encoders = map[string]Encoder{}

// RegisterEncoder 注册报文编码器。
func RegisterEncoder(e Encoder) {
	if e == nil {
		return
	}
	encoderMu.Lock()
	defer encoderMu.Unlock()
	encoders[e.Format()] = e
}

// EncoderFor 按格式名取编码器；未注册返回错误。
func EncoderFor(format string) (Encoder, error) {
	encoderMu.RLock()
	defer encoderMu.RUnlock()
	if e, ok := encoders[format]; ok {
		return e, nil
	}
	return nil, fmt.Errorf("未注册的报文格式: %q", format)
}

func priValue(msg MessageConfig) int { return msg.Facility*8 + msg.Severity }

// bodyPrefix 按配置在正文前补 BOM。
func bodyWithBOM(msg MessageConfig, body string) string {
	if msg.BOM {
		return utf8BOM + body
	}
	return body
}

func nilOrDash(v string) string {
	if strings.TrimSpace(v) == "" {
		return "-"
	}
	return v
}

// ---------- RFC 3164（BSD 传统格式） ----------

type encoder3164 struct{}

func (encoder3164) Format() string { return "rfc3164" }

func (encoder3164) Encode(msg MessageConfig, _ int, _ map[string]string, body string) string {
	pri := priValue(msg)
	ts := msg.Clock().Format("Jan 02 15:04:05")
	tag := msg.Tag
	if strings.TrimSpace(msg.PID) != "" {
		tag = fmt.Sprintf("%s[%s]", msg.Tag, msg.PID)
	}
	return fmt.Sprintf("<%d>%s %s %s: %s", pri, ts, msg.Hostname, tag, bodyWithBOM(msg, body))
}

// ---------- RFC 5424 ----------

type encoder5424 struct{}

func (encoder5424) Format() string { return "rfc5424" }

func (encoder5424) Encode(msg MessageConfig, _ int, _ map[string]string, body string) string {
	pri := priValue(msg)
	now := msg.Clock()
	ts := now.Format("2006-01-02T15:04:05.000000") + now.Format("-07:00")
	procid := nilOrDash(msg.ProcID)
	msgid := nilOrDash(msg.MsgID)
	sd := nilOrDash(msg.SD)
	return fmt.Sprintf("<%d>1 %s %s %s %s %s %s %s",
		pri, ts, msg.Hostname, msg.Tag, procid, msgid, sd, bodyWithBOM(msg, body))
}

// ---------- Raw（无 syslog 头，仅正文） ----------

type encoderRaw struct{}

func (encoderRaw) Format() string { return "raw" }

func (encoderRaw) Encode(msg MessageConfig, _ int, _ map[string]string, body string) string {
	return bodyWithBOM(msg, body)
}

// ---------- 自定义整行模板 ----------

// customTokenRe 匹配头部占位符；正文变量 {xxx} 已在渲染阶段处理，
// 这里只替换白名单内的头部字段，未知花括号保持原样。
var customTokenRe = regexp.MustCompile(`\{(pri|ver|ts|ts3164|hostname|app|procid|pid|msgid|sd|body)\}`)

type encoderTemplate struct{}

func (encoderTemplate) Format() string { return "template" }

func (encoderTemplate) Encode(msg MessageConfig, seq int, _ map[string]string, body string) string {
	tpl := msg.HeaderTemplate
	if strings.TrimSpace(tpl) == "" {
		// 未填写模板时退化为 RFC5424，避免发出空行。
		return encoder5424{}.Encode(msg, seq, nil, body)
	}
	now := msg.Clock()
	ts5424 := now.Format("2006-01-02T15:04:05.000000") + now.Format("-07:00")
	ts3164 := now.Format("Jan 02 15:04:05")
	repl := map[string]string{
		"pri":      fmt.Sprintf("%d", priValue(msg)),
		"ver":      "1",
		"ts":       ts5424,
		"ts3164":   ts3164,
		"hostname": msg.Hostname,
		"app":      msg.Tag,
		"procid":   nilOrDash(msg.ProcID),
		"pid":      msg.PID,
		"msgid":    nilOrDash(msg.MsgID),
		"sd":       nilOrDash(msg.SD),
		"body":     bodyWithBOM(msg, body),
	}
	return customTokenRe.ReplaceAllStringFunc(tpl, func(m string) string {
		name := m[1 : len(m)-1]
		if v, ok := repl[name]; ok {
			return v
		}
		return m
	})
}

var badPriRe = regexp.MustCompile(`^<\d+>`)

func init() {
	RegisterEncoder(encoder3164{})
	RegisterEncoder(encoder5424{})
	RegisterEncoder(encoderRaw{})
	RegisterEncoder(encoderTemplate{})
}

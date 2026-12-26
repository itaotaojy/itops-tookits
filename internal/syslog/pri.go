package syslog

// FacilityNames 0-23  facility 名称（与传统 syslog 约定一致）。
var FacilityNames = []string{
	"kern", "user", "mail", "daemon", "auth", "syslog", "lpr", "news", "uucp", "cron", "authpriv", "ftp",
	"ntp", "audit", "alert", "clock", "local0", "local1", "local2", "local3", "local4", "local5", "local6", "local7",
}

// SeverityNames 0-7 severity 名称。
var SeverityNames = []string{"emerg", "alert", "crit", "err", "warning", "notice", "info", "debug"}

// FacilityName facility 数值 → 名称；越界返回数字字符串。
func FacilityName(n int) string {
	if n >= 0 && n < len(FacilityNames) {
		return FacilityNames[n]
	}
	return itoa(n)
}

// SeverityName severity 数值 → 名称；越界返回数字字符串。
func SeverityName(n int) string {
	if n >= 0 && n < len(SeverityNames) {
		return SeverityNames[n]
	}
	return itoa(n)
}

// DecodePRI 把 PRI（0-191）解码为 (facility, severity)；越界返回 ok=false。
func DecodePRI(pri int) (facility, severity int, ok bool) {
	if pri < 0 || pri > 191 {
		return 0, 0, false
	}
	return pri / 8, pri % 8, true
}

// Event 一条解析出的 syslog 事件（与落库模型解耦）。
type Event struct {
	Ts       string `json:"ts"`
	Host     string `json:"host"`
	Facility int    `json:"facility"`
	Severity int    `json:"severity"`
	Tag      string `json:"tag"`
	Content  string `json:"content"`
	Raw      string `json:"raw"`
	// Pid 仅 RFC3164 带 [pid] 时记录，可选。
	Pid string `json:"pid,omitempty"`
	// Format 命中的线格式：rfc3164 | rfc5424。
	Format string `json:"format,omitempty"`
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

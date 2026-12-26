package syslog

import "time"

// ServerConfig 发送目标与运行参数。
type ServerConfig struct {
	Host      string  `json:"host"`
	Port      int     `json:"port"`
	Transport string  `json:"transport"` // udp | tcp | tls
	MaxRate   int     `json:"max_rate"`  // 每秒条数上限
	Duration  float64 `json:"duration"`  // 持续秒数；0 = 不按时长停止
	MaxCount  int     `json:"max_count"` // 成功发送总条数上限；0 = 不按条数停止
}

// MessageConfig 报文公共头。
type MessageConfig struct {
	Format   string `json:"format"` // rfc3164 | rfc5424 | raw | template
	Hostname string `json:"hostname"`
	Facility int    `json:"facility"`
	Severity int    `json:"severity"`
	Tag      string `json:"tag"`
	ProcID   string `json:"procid"`          // RFC5424 PROCID
	PID      string `json:"pid,omitempty"`   // RFC3164 TAG[pid] 中的进程号
	MsgID    string `json:"msgid,omitempty"` // RFC5424 MSGID，缺省 "-"
	SD       string `json:"sd,omitempty"`    // RFC5424 STRUCTURED-DATA，缺省 "-"

	// BOM 在消息体前加 UTF-8 BOM（部分防火墙/导出文件会带 EF BB BF）。
	BOM bool `json:"bom,omitempty"`
	// TimeSource 控制 syslog 头时间来源：now（默认）| body（取正文 time="Unix秒"）| fixed。
	TimeSource string `json:"time_source,omitempty"`
	// FixedTime TimeSource=fixed 时的起始时间（RFC3339）。
	FixedTime string `json:"fixed_time,omitempty"`
	// HeaderTemplate Format=template 时的整行模板，支持 {pri}{ts}{hostname}{app}{procid}{body} 等占位。
	HeaderTemplate string `json:"header_template,omitempty"`
	// Verbatim 非空时进入「原样字节」模式：发送器不做变量替换、不重新编码、不加 BOM / 换行，
	// 直接把这段内容逐字节发出（除目标地址与端口外不做任何改写）。
	Verbatim string `json:"verbatim,omitempty"`

	// Timestamp 为本次编码使用的头时间（由发送器按 TimeSource 计算）；
	// 不参与配置持久化，零值时编码器回退为 time.Now()。
	Timestamp time.Time `json:"-"`
}

// Clock 返回本次报文头时间：Timestamp 非零用它，否则取当前时间。
func (m MessageConfig) Clock() time.Time {
	if !m.Timestamp.IsZero() {
		return m.Timestamp
	}
	return time.Now()
}

// TemplateConfig 消息模板池条目。
type TemplateConfig struct {
	Pattern  string  `json:"pattern"`
	Severity int     `json:"severity"` // 覆盖默认 severity；-1 表示回落默认
	Weight   float64 `json:"weight"`
}

// ChaosConfig 故障注入比例（和 ≤ 1）。
type ChaosConfig struct {
	Truncate    float64 `json:"truncate"`
	BadPri      float64 `json:"bad_pri"`
	NonStandard float64 `json:"non_standard"`
}

// Config 发送器完整配置（与工具层保存的配置档 JSON 同构）。
type Config struct {
	Server    ServerConfig     `json:"server"`
	Message   MessageConfig    `json:"message"`
	Templates []TemplateConfig `json:"templates"`
	Chaos     ChaosConfig      `json:"chaos"`
}

// Package syslog 提供三个内置工具，协议细节均委托 internal/syslog Go 引擎：
//   - ParseTool（syslog-parse）：解析 RFC3164/RFC5424 日志 → 写 syslog_events 表 → 表格分页/筛选/导出
//   - TemplateTool（syslog-template）：样例预解析初步模板 → 手动编辑 → 模板回解析验证
//   - SendTool（syslog-send）：发送 Syslog（UDP/TCP/TLS，模板池、限速、故障注入），配置档存 tool_profiles
package syslog

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"it-ops-tookits/internal/model"
)

// ParseToolID / SendToolID 工具标识（落库 tool_runs.tool_id / tool_profiles.tool_id）。
const (
	ParseToolID = "syslog-parse"
	SendToolID  = "syslog-send"
)

var facilityNames = []string{
	"kern", "user", "mail", "daemon", "auth", "syslog", "lpr", "news", "uucp", "cron", "authpriv", "ftp",
	"ntp", "audit", "alert", "clock", "local0", "local1", "local2", "local3", "local4", "local5", "local6", "local7",
}

var severityNames = []string{"emerg", "alert", "crit", "err", "warning", "notice", "info", "debug"}

// FacilityName 把 facility 数值转成名称（越界返回数字字符串）。
func FacilityName(n int) string {
	if n >= 0 && n < len(facilityNames) {
		return facilityNames[n]
	}
	return fmt.Sprintf("%d", n)
}

// SeverityName 把 severity 数值转成名称（越界返回数字字符串）。
func SeverityName(n int) string {
	if n >= 0 && n < len(severityNames) {
		return severityNames[n]
	}
	return fmt.Sprintf("%d", n)
}

// SeverityLevel 把 severity 级别映射为日志视图着色级别。
func SeverityLevel(sev int) string {
	switch {
	case sev <= 3:
		return "error"
	case sev <= 4:
		return "warn"
	case sev == 5:
		return "alert"
	default:
		return "info"
	}
}

// parseTaskID 从 "12 · xxx" 形式的选项文本中取出前导整数；失败返回 0。
func parseTaskID(v string) int64 {
	v = strings.TrimSpace(v)
	if i := strings.Index(v, " · "); i > 0 {
		v = v[:i]
	}
	n, err := parseInt64(strings.TrimSpace(v))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func parseInt64(s string) (int64, error) {
	var n int64
	if s == "" {
		return 0, fmt.Errorf("empty")
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("not a number")
		}
		n = n*10 + int64(c-'0')
	}
	return n, nil
}

// writeSyslogCSV 导出 CSV（UTF-8 BOM，Excel 直接打开不乱码）。
func writeSyslogCSV(path string, events []model.SyslogEvent) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Write([]byte{0xEF, 0xBB, 0xBF}); err != nil {
		return err
	}
	w := csv.NewWriter(f)
	_ = w.Write([]string{"ID", "运行ID", "时间", "主机", "Facility", "Severity", "标签", "内容", "原始报文"})
	for _, e := range events {
		_ = w.Write([]string{
			fmt.Sprint(e.ID), fmt.Sprint(e.RunID), e.Ts, e.Host,
			fmt.Sprintf("%d(%s)", e.Facility, FacilityName(e.Facility)),
			fmt.Sprintf("%d(%s)", e.Severity, SeverityName(e.Severity)),
			e.Tag, e.Content, e.Raw,
		})
	}
	w.Flush()
	return w.Error()
}

func writeSyslogJSON(path string, events []model.SyslogEvent) error {
	type row struct {
		ID          int64  `json:"id"`
		RunID       int64  `json:"run_id"`
		Ts          string `json:"ts"`
		Host        string `json:"host"`
		Facility    int    `json:"facility"`
		FacilityTxt string `json:"facility_name"`
		Severity    int    `json:"severity"`
		SeverityTxt string `json:"severity_name"`
		Tag         string `json:"tag"`
		Content     string `json:"content"`
		Raw         string `json:"raw"`
	}
	out := make([]row, 0, len(events))
	for _, e := range events {
		out = append(out, row{e.ID, e.RunID, e.Ts, e.Host, e.Facility, FacilityName(e.Facility), e.Severity, SeverityName(e.Severity), e.Tag, e.Content, e.Raw})
	}
	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

// intFromAny 把事件里的任意数值（float64 / int / int64 / 数字字符串）转成 int，失败返回 0。
func intFromAny(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	case string:
		i, err := strconv.Atoi(strings.TrimSpace(n))
		if err == nil {
			return i
		}
	}
	return 0
}

// stampNow 返回本地时间戳（导出文件名用）。
func stampNow() string {
	return time.Now().Format("20060102-150405")
}

// Package ipmi 提供两个内置工具：
//   - ParseTool（ipmi-parse）：调用 python/ipmi_parse.py 采集 ipmitool 四类输出（sensor/sel/selinfo/fru）→ 写 ipmi_records 表 → 表格/筛选/导出
//   - MockTool（ipmi-mock）：调用 python/ipmi_mock.py 做传感器状态机模拟（导出 sdr.csv/sensors.json + syslog 告警联动 + 实时值日志）
package ipmi

import (
	"fmt"
	"path/filepath"
	"strings"

	"it-ops-tookits/internal/model"
	"it-ops-tookits/internal/proc"
)

// 工具标识（落库 tool_runs.tool_id / tool_profiles.tool_id）。
const (
	ParseToolID = "ipmi-parse"
	MockToolID  = "ipmi-mock"
)

// 记录类型（ipmi_records.record_kind）。
const (
	KindSensor  = "sensor"
	KindSel     = "sel"
	KindSelInfo = "selinfo"
	KindFru     = "fru"
)

// KindLabel 记录类型的中文显示名。
func KindLabel(kind string) string {
	switch kind {
	case KindSensor:
		return "传感器"
	case KindSel:
		return "SEL 事件"
	case KindSelInfo:
		return "SEL 信息"
	case KindFru:
		return "FRU"
	}
	return kind
}

// resolveFakeDir 把 fake_output 参数解析为绝对路径（相对路径基于项目根）；空字符串返回空。
func resolveFakeDir(root, v string) string {
	v = strings.TrimSpace(strings.Trim(strings.TrimSpace(v), `"`))
	if v == "" {
		return ""
	}
	if !filepath.IsAbs(v) {
		v = filepath.Join(root, v)
	}
	return v
}

// ipmiRecordsFromEvent 把 Python records 事件的 records 数组转成 model.IpmiRecord。
func ipmiRecordsFromEvent(ev proc.Event) []model.IpmiRecord {
	kind, _ := ev["kind"].(string)
	arr, ok := ev["records"].([]any)
	if !ok {
		return nil
	}
	out := make([]model.IpmiRecord, 0, len(arr))
	for _, item := range arr {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		out = append(out, model.IpmiRecord{
			RecordKind: kind,
			Name:       anyStr(m["name"]),
			Value:      anyStr(m["value"]),
			Units:      anyStr(m["units"]),
			Status:     anyStr(m["status"]),
			Entity:     anyStr(m["entity"]),
			Raw:        anyStr(m["raw"]),
		})
	}
	return out
}

func anyStr(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

func intFromAny(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case string:
		i := 0
		_, _ = fmt.Sscanf(n, "%d", &i)
		return i
	}
	return 0
}

// parseRunID 从 "12 · xxx" 形式的选项文本中取出前导整数；失败返回 0。
func parseRunID(v string) int64 {
	v = strings.TrimSpace(v)
	if i := strings.Index(v, " · "); i > 0 {
		v = v[:i]
	}
	var n int64
	if _, err := fmt.Sscanf(strings.TrimSpace(v), "%d", &n); err != nil || n < 0 {
		return 0
	}
	return n
}

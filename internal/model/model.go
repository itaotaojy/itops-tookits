// Package model 定义跨工具共享的数据结构（与 SQLite 表行一一对应）。
package model

// ParseTask 一次 MIB 解析任务（parse_tasks 表）。
type ParseTask struct {
	ID           int64  `json:"id"`
	SourcePath   string `json:"source_path"`
	Mode         string `json:"mode"` // dir | file
	NoHTTP       bool   `json:"no_http"`
	Status       string `json:"status"` // running | done | cancelled | failed
	TotalFiles   int    `json:"total_files"`
	SuccessFiles int    `json:"success_files"`
	FailedFiles  int    `json:"failed_files"`
	TotalOids    int    `json:"total_oids"`
	CreatedAt    string `json:"created_at"`
	FinishedAt   string `json:"finished_at"`
}

// ParseFile 解析任务中的单个文件（parse_files 表）。
type ParseFile struct {
	ID         int64  `json:"id"`
	TaskID     int64  `json:"task_id"`
	FileName   string `json:"file_name"`
	ModuleName string `json:"module_name"`
	Status     string `json:"status"` // parsing | success | error
	OidCount   int    `json:"oid_count"`
	Error      string `json:"error"`
}

// OidEntry 一条 MIB OID 条目（oid_entries 表）。
type OidEntry struct {
	ID               int64  `json:"id"`
	TaskID           int64  `json:"task_id"`
	FileID           int64  `json:"file_id"`
	MibModule        string `json:"mib_module"`
	Name             string `json:"name"`
	Oid              string `json:"oid"`
	Description      string `json:"description"`
	DataType         string `json:"data_type"`
	ValueMappingJSON string `json:"value_mapping_json"`
	IndexFieldsJSON  string `json:"index_fields_json"`
	DeviceType       string `json:"device_type"`
	Brand            string `json:"brand"`
}

// MockObject SNMP Mock 的手动对象（存入 mock_profiles.objects_json）。
type MockObject struct {
	Name    string `json:"name"`
	Oid     string `json:"oid"`
	Type    string `json:"type"`
	Value   any    `json:"value"`
	Dynamic string `json:"dynamic,omitempty"`
}

// MockProfile SNMP Mock 配置档（mock_profiles 表）。
type MockProfile struct {
	ID              int64  `json:"id"`
	Name            string `json:"name"`
	Host            string `json:"host"`
	Port            int    `json:"port"`
	Community       string `json:"community"`
	TaskID          int64  `json:"task_id"`
	IncludeOidsJSON string `json:"include_oids_json"`
	TableRows       int    `json:"table_rows"`
	AutoSystemGroup bool   `json:"auto_system_group"`
	ObjectsJSON     string `json:"objects_json"`
	CreatedAt       string `json:"created_at"`
	UpdatedAt       string `json:"updated_at"`
}

// ToolRun 一次工具运行记录（tool_runs 表，供 syslog/ipmi 等新工具共用）。
type ToolRun struct {
	ID         int64  `json:"id"`
	ToolID     string `json:"tool_id"` // syslog-parse | ipmi-parse | ...
	SourcePath string `json:"source_path"`
	Status     string `json:"status"` // running | done | failed | cancelled
	Total      int    `json:"total"`
	Success    int    `json:"success"`
	Failed     int    `json:"failed"`
	CreatedAt  string `json:"created_at"`
	FinishedAt string `json:"finished_at"`
}

// SyslogEvent 一条 syslog 解析结果（syslog_events 表）。
type SyslogEvent struct {
	ID       int64  `json:"id"`
	RunID    int64  `json:"run_id"`
	Ts       string `json:"ts"`
	Host     string `json:"host"`
	Facility int    `json:"facility"`
	Severity int    `json:"severity"`
	Tag      string `json:"tag"`
	Content  string `json:"content"`
	Raw      string `json:"raw"`
}

// IpmiRecord 一条 IPMI 解析结果（ipmi_records 表）。
type IpmiRecord struct {
	ID         int64  `json:"id"`
	RunID      int64  `json:"run_id"`
	RecordKind string `json:"record_kind"` // sensor | sel | selinfo | fru
	Name       string `json:"name"`
	Value      string `json:"value"`
	Units      string `json:"units"`
	Status     string `json:"status"`
	Entity     string `json:"entity"`
	Raw        string `json:"raw"`
}

// ToolProfile 通用工具配置档（tool_profiles 表，单表 + JSON blob）。
type ToolProfile struct {
	ID         int64  `json:"id"`
	ToolID     string `json:"tool_id"`
	Name       string `json:"name"`
	ConfigJSON string `json:"config_json"`
	CreatedAt  string `json:"created_at"`
	UpdatedAt  string `json:"updated_at"`
}

// NowStamp 返回统一的 UTC RFC3339 时间戳（与旧客户端 chrono::Utc::now().to_rfc3339() 同格式）。
func NowStamp() string {
	return nowStamp()
}

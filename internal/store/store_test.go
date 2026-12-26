package store

import (
	"database/sql"
	"path/filepath"
	"testing"

	"it-ops-tookits/internal/model"
)

func openMem(t *testing.T) *Store {
	t.Helper()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open(:memory:): %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestInitIdempotent(t *testing.T) {
	st := openMem(t)
	// 二次 migrate 不应报错（幂等）
	if err := st.migrate(); err != nil {
		t.Fatalf("重复 migrate 失败: %v", err)
	}
	// 9 张表全部存在
	for _, tbl := range []string{"parse_tasks", "parse_files", "oid_entries", "settings", "mock_profiles", "tool_runs", "syslog_events", "ipmi_records", "tool_profiles"} {
		var n int
		if err := st.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, tbl).Scan(&n); err != nil {
			t.Fatalf("查表 %s: %v", tbl, err)
		}
		if n != 1 {
			t.Fatalf("表 %s 不存在", tbl)
		}
	}
}

func TestSettingsRoundTrip(t *testing.T) {
	st := openMem(t)
	if v, err := st.GetSetting("python_path"); err != nil || v != "" {
		t.Fatalf("未设置时应返回空串: %q %v", v, err)
	}
	if err := st.SetSetting("python_path", "C:/py/python.exe"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting("python_path", "C:/py2/python.exe"); err != nil {
		t.Fatal(err)
	}
	if v, _ := st.GetSetting("python_path"); v != "C:/py2/python.exe" {
		t.Fatalf("upsert 后应读到新值: %q", v)
	}
	all, err := st.AllSettings()
	if err != nil || all["python_path"] != "C:/py2/python.exe" {
		t.Fatalf("AllSettings: %v %v", all, err)
	}
}

func TestParseTasksPaginationAndCascade(t *testing.T) {
	st := openMem(t)
	for i := 0; i < 25; i++ {
		if _, err := st.CreateParseTask("D:/mibs/dir"+string(rune('A'+i%26)), "dir", i%2 == 0); err != nil {
			t.Fatal(err)
		}
	}
	tasks, total, err := st.ListParseTasks("", 1, 10)
	if err != nil || total != 25 || len(tasks) != 10 {
		t.Fatalf("分页错误: total=%d len=%d err=%v", total, len(tasks), err)
	}
	if tasks[0].ID <= tasks[1].ID {
		t.Fatalf("应按 id 倒序: %d %d", tasks[0].ID, tasks[1].ID)
	}
	// 搜索
	_, total, _ = st.ListParseTasks("dirA", 1, 10)
	if total != 1 {
		t.Fatalf("搜索 dirA 期望 1 条，实际 %d", total)
	}

	taskID := tasks[0].ID
	fileID, err := st.InsertParseFile(taskID, "IF-MIB.txt", "IF-MIB")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.InsertOidEntries(taskID, fileID, "IF-MIB", []model.OidEntry{
		{Name: "ifIndex", Oid: "1.3.6.1.2.1.2.2.1.1", DataType: "Integer32", ValueMappingJSON: "[]", IndexFieldsJSON: `["ifIndex"]`},
		{Name: "ifType", Oid: "1.3.6.1.2.1.2.2.1.3", DataType: "INTEGER", ValueMappingJSON: `[{"itemName":"ethernetCsmacd","itemValue":6}]`, IndexFieldsJSON: "[]"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishParseFile(fileID, "success", 2, ""); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishParseTask(taskID, "done", 1, 0, 2); err != nil {
		t.Fatal(err)
	}

	oids, total, err := st.QueryOids(taskID, "ifType", 1, 50)
	if err != nil || total != 1 || oids[0].Oid != "1.3.6.1.2.1.2.2.1.3" {
		t.Fatalf("QueryOids 搜索失败: %v total=%d err=%v", oids, total, err)
	}
	all, err := st.AllOids(taskID)
	if err != nil || len(all) != 2 {
		t.Fatalf("AllOids: %d %v", len(all), err)
	}
	files, err := st.ListParseFiles(taskID)
	if err != nil || len(files) != 1 || files[0].OidCount != 2 || files[0].Status != "success" {
		t.Fatalf("ListParseFiles: %+v %v", files, err)
	}
	// 级联删除
	if err := st.DeleteParseTask(taskID); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.GetParseTask(taskID); got != nil {
		t.Fatal("任务应已删除")
	}
	if n := count(t, st, "oid_entries", "task_id", taskID); n != 0 {
		t.Fatalf("oid_entries 应级联删除，剩余 %d", n)
	}
	if n := count(t, st, "parse_files", "task_id", taskID); n != 0 {
		t.Fatalf("parse_files 应级联删除，剩余 %d", n)
	}
}

func count(t *testing.T, st *Store, table, col string, v any) int {
	t.Helper()
	var n int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM `+table+` WHERE `+col+` = ?`, v).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func TestMockProfilesUniqueName(t *testing.T) {
	st := openMem(t)
	p := &model.MockProfile{Name: "default", Host: "0.0.0.0", Port: 1161, Community: "public", AutoSystemGroup: true, IncludeOidsJSON: "[]", ObjectsJSON: "[]"}
	id, err := st.SaveMockProfile(p)
	if err != nil || id == 0 {
		t.Fatalf("新建配置档失败: %d %v", id, err)
	}
	// 同名再建 → UNIQUE 冲突
	p2 := &model.MockProfile{Name: "default", Host: "127.0.0.1", Port: 1162}
	if _, err := st.SaveMockProfile(p2); err == nil {
		t.Fatal("重名配置档应报错")
	}
	// 更新
	p.Host = "127.0.0.1"
	p.Port = 2161
	if _, err := st.SaveMockProfile(p); err != nil {
		t.Fatalf("更新失败: %v", err)
	}
	list, err := st.ListMockProfiles()
	if err != nil || len(list) != 1 || list[0].Host != "127.0.0.1" || list[0].Port != 2161 {
		t.Fatalf("ListMockProfiles: %+v %v", list, err)
	}
	if err := st.DeleteMockProfile(id); err != nil {
		t.Fatal(err)
	}
	if list, _ := st.ListMockProfiles(); len(list) != 0 {
		t.Fatal("删除后应为空")
	}
}

func TestToolRunsAndEvents(t *testing.T) {
	st := openMem(t)
	runID, err := st.CreateToolRun("syslog-parse", "D:/logs")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.InsertSyslogEvents(runID, []model.SyslogEvent{
		{Ts: "2026-12-22T10:00:00", Host: "rt-01", Facility: 23, Severity: 6, Tag: "BGP", Content: "up", Raw: "raw1"},
		{Ts: "2026-12-22T10:00:01", Host: "rt-01", Facility: 23, Severity: 3, Tag: "IF", Content: "down", Raw: "raw2"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishToolRun(runID, "done", 2, 2, 0); err != nil {
		t.Fatal(err)
	}
	evs, total, err := st.QuerySyslogEvents(runID, -1, "", 1, 50)
	if err != nil || total != 2 || len(evs) != 2 {
		t.Fatalf("QuerySyslogEvents: total=%d len=%d err=%v", total, len(evs), err)
	}
	evs, total, _ = st.QuerySyslogEvents(runID, 3, "", 1, 50)
	if total != 1 || evs[0].Content != "down" {
		t.Fatalf("按 severity 过滤失败: %+v", evs)
	}
	runs, total, err := st.ListToolRuns("syslog-parse", 1, 10)
	if err != nil || total != 1 || runs[0].Status != "done" || runs[0].Total != 2 {
		t.Fatalf("ListToolRuns: %+v %v", runs, err)
	}

	// ipmi
	run2, _ := st.CreateToolRun("ipmi-parse", "bmc:10.0.0.5")
	if err := st.InsertIpmiRecords(run2, []model.IpmiRecord{
		{RecordKind: "sensor", Name: "CPU0 Temp", Value: "45", Units: "degrees C", Status: "ok"},
		{RecordKind: "sel", Name: "CPU0 Temp", Value: "Upper Critical going high", Status: "cr"},
	}); err != nil {
		t.Fatal(err)
	}
	recs, total, err := st.QueryIpmiRecords(run2, "sensor", "", 1, 50)
	if err != nil || total != 1 || recs[0].Name != "CPU0 Temp" {
		t.Fatalf("QueryIpmiRecords: %+v %v", recs, err)
	}
	// 删除运行记录连带结果
	if err := st.DeleteToolRun(runID); err != nil {
		t.Fatal(err)
	}
	if n := count(t, st, "syslog_events", "run_id", runID); n != 0 {
		t.Fatalf("syslog_events 应被连带删除，剩余 %d", n)
	}
}

func TestToolProfiles(t *testing.T) {
	st := openMem(t)
	id, err := st.SaveToolProfile(&model.ToolProfile{ToolID: "syslog-send", Name: "默认", ConfigJSON: `{"port":514}`})
	if err != nil || id == 0 {
		t.Fatal(err)
	}
	// 另一工具同名不冲突
	if _, err := st.SaveToolProfile(&model.ToolProfile{ToolID: "ipmi-mock", Name: "默认", ConfigJSON: `{}`}); err != nil {
		t.Fatalf("不同工具同名应允许: %v", err)
	}
	// 同工具同名冲突
	if _, err := st.SaveToolProfile(&model.ToolProfile{ToolID: "syslog-send", Name: "默认", ConfigJSON: `{}`}); err == nil {
		t.Fatal("同工具重名应报错")
	}
	list, err := st.ListToolProfiles("syslog-send")
	if err != nil || len(list) != 1 || list[0].ConfigJSON != `{"port":514}` {
		t.Fatalf("ListToolProfiles: %+v %v", list, err)
	}
	if err := st.DeleteToolProfile("syslog-send", id); err != nil {
		t.Fatal(err)
	}
	if list, _ := st.ListToolProfiles("syslog-send"); len(list) != 0 {
		t.Fatal("删除后应为空")
	}
}

// TestOpenLegacyDatabase 验证旧 Tauri 客户端的库（只有旧 5 表与数据）能被直接打开，数据保留且新表补齐。
func TestOpenLegacyDatabase(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "mib_parser.db")

	// 用旧客户端 db.rs 的 5 表 DDL 构造一个"旧库"（逐字照抄）
	raw, err := sql.Open("sqlite", "file:"+filepath.ToSlash(dbPath))
	if err != nil {
		t.Fatal(err)
	}
	for _, ddl := range schemaStatements[:5] {
		if _, err := raw.Exec(ddl); err != nil {
			t.Fatalf("构造旧库失败: %v", err)
		}
	}
	if _, err := raw.Exec(`INSERT INTO parse_tasks (source_path, mode, no_http, status, created_at) VALUES ('D:/old', 'dir', 0, 'done', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO settings (key, value) VALUES ('python_path', 'C:/oldpy/python.exe')`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO mock_profiles (name, host, port, community, task_id, include_oids_json, table_rows, auto_system_group, objects_json, created_at, updated_at) VALUES ('old-profile', '0.0.0.0', 1161, 'public', 1, '[]', 3, 1, '[]', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	raw.Close()

	// 新 store 打开旧库
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("打开旧库失败: %v", err)
	}
	defer st.Close()

	tasks, total, err := st.ListParseTasks("", 1, 10)
	if err != nil || total != 1 || tasks[0].SourcePath != "D:/old" {
		t.Fatalf("旧任务数据丢失: %+v %v", tasks, err)
	}
	if v, _ := st.GetSetting("python_path"); v != "C:/oldpy/python.exe" {
		t.Fatalf("旧设置丢失: %q", v)
	}
	profiles, err := st.ListMockProfiles()
	if err != nil || len(profiles) != 1 || profiles[0].Name != "old-profile" {
		t.Fatalf("旧 mock 配置档丢失: %+v %v", profiles, err)
	}
	// 新表已补齐
	if _, err := st.CreateToolRun("syslog-parse", "x"); err != nil {
		t.Fatalf("旧库上应能创建新表记录: %v", err)
	}
}

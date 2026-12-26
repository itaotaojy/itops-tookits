package syslog

import "testing"

func TestParseTemplatesKeepsPipesInBody(t *testing.T) {
	// 非数字结尾的竖线是正文的一部分，不应被当成级别后缀。
	items, err := parseTemplates("rule=A|B|C action=permit", 6)
	if err != nil {
		t.Fatalf("含普通竖线的正文不应报错: %v", err)
	}
	if len(items) != 1 || items[0].Pattern != "rule=A|B|C action=permit" {
		t.Fatalf("正文被错误切分: %+v", items)
	}
	if items[0].Severity != 6 {
		t.Fatalf("未写级别时应回落默认 6，得到 %d", items[0].Severity)
	}
}

func TestParseTemplatesRejectsOutOfRangeSeverity(t *testing.T) {
	if _, err := parseTemplates("x | 9 | 1", 6); err == nil {
		t.Fatal("severity=9 应报错")
	}
	if _, err := parseTemplates("x | 9", 6); err == nil {
		t.Fatal("两段式 severity=9 应报错")
	}
}

func TestStopModeResolution(t *testing.T) {
	base := func() map[string]any {
		return map[string]any{
			"host": "127.0.0.1", "port": "1514", "transport": "udp",
			"format": "rfc5424", "max_rate": "100", "templates": "hello",
		}
	}

	// 显式持续：即使隐藏的时长字段残留 60，也必须清零。
	p := base()
	p["stop_mode"] = stopCont
	p["duration"] = "60"
	cfg, err := buildSendConfig(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.Duration != 0 || cfg.Server.MaxCount != 0 {
		t.Fatalf("持续模式不应带停止条件: %+v", cfg.Server)
	}

	// 按总条数。
	p = base()
	p["stop_mode"] = stopCount
	p["max_count"] = "42"
	cfg, err = buildSendConfig(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.MaxCount != 42 || cfg.Server.Duration != 0 {
		t.Fatalf("总条数模式错误: %+v", cfg.Server)
	}

	// 按时长。
	p = base()
	p["stop_mode"] = stopDur
	p["duration"] = "2.5"
	cfg, err = buildSendConfig(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.Duration != 2.5 || cfg.Server.MaxCount != 0 {
		t.Fatalf("时长模式错误: %+v", cfg.Server)
	}

	// 兼容旧参数：无 stop_mode 时按 duration 推断。
	p = base()
	p["duration"] = "1.5"
	cfg, err = buildSendConfig(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.Duration != 1.5 {
		t.Fatalf("旧参数 duration 兼容失败: %+v", cfg.Server)
	}

	// 显式条数模式但条数非法应报错。
	p = base()
	p["stop_mode"] = stopCount
	p["max_count"] = "0"
	if _, err := buildSendConfig(p); err == nil {
		t.Fatal("总条数为 0 应报错")
	}
}

// TestBuildConfigRawWithoutTemplates 原样字节模式不需要消息内容（templates）：
// raw 配置档不保存 templates，重新载入后再保存（改配置名称 / 改端口后保存）不能因「至少需要一条消息内容」失败。
func TestBuildConfigRawWithoutTemplates(t *testing.T) {
	raw := "<134>1 2024-09-10T19:14:55.000002+08:00 host app 9828 - - hello"
	p := map[string]any{
		"host": "127.0.0.1", "port": "1514", "transport": "udp",
		"format": fmt5424, "max_rate": "100", "templates": "",
		"send_mode": "raw", "sample_raw": raw,
	}
	cfg, err := buildSendConfig(p)
	if err != nil {
		t.Fatalf("raw 模式无 templates 不应报错: %v", err)
	}
	if cfg.Message.Verbatim != raw || len(cfg.Templates) != 0 {
		t.Fatalf("raw 配置应保留逐字节原文且不生成模板：verbatim=%q templates=%v", cfg.Message.Verbatim, cfg.Templates)
	}
	// 重新生成模式仍要求消息内容
	p["send_mode"] = "regen"
	if _, err := buildSendConfig(p); err == nil {
		t.Fatal("regen 模式缺消息内容应报错")
	}
}

func TestBuildConfigNewHeaderFields(t *testing.T) {
	p := map[string]any{
		"host": "127.0.0.1", "port": "1514", "transport": "udp",
		"format": fmt5424, "max_rate": "100", "templates": "hello",
		"procid": "9828", "msgid": "M1", "sd": "-", "bom": true,
		"time_source": tsBody,
	}
	cfg, err := buildSendConfig(p)
	if err != nil {
		t.Fatal(err)
	}
	m := cfg.Message
	if m.Format != "rfc5424" || m.ProcID != "9828" || m.MsgID != "M1" || !m.BOM {
		t.Fatalf("头部/BOM 配置错误: %+v", m)
	}
	if m.TimeSource != "body" {
		t.Fatalf("时间来源错误: %q", m.TimeSource)
	}
}

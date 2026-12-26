package syslog

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"it-ops-tookits/internal/model"
	"it-ops-tookits/internal/store"
	"it-ops-tookits/internal/syslog"
	"it-ops-tookits/internal/tool"
)

// RecvToolID 接收工具标识（落库 tool_runs.tool_id / tool_profiles.tool_id）。
const RecvToolID = "syslog-recv"

// RecvTool 是内置工具「Syslog 接收」：在本机监听 UDP/TCP/TLS 端口，实时收集并解析 syslog 报文，
// 用于在 Linux 服务器（或任意主机）上验证发送端报文是否真实送达、内容是否符合预期。
type RecvTool struct {
	st   *store.Store
	root string

	runMu  sync.Mutex
	cancel context.CancelFunc
	rcv    *syslog.Receiver
	state  string // stopped | starting | running

	// 运行内最新一批事件（表格推送用；由 receiver 回调单线程写入，runMu 保护快照读取）
	mu     sync.Mutex
	latest []syslog.RecvMsg
	stats  syslog.RecvStats
}

// NewRecvTool 创建 Syslog 接收工具。
func NewRecvTool(st *store.Store, projectRoot string) *RecvTool {
	return &RecvTool{st: st, root: projectRoot, state: "stopped"}
}

// recvConfig 接收端配置档（与 tool_profiles JSON 同构）。
type recvConfig struct {
	Host      string `json:"host"`
	Port      int    `json:"port"`
	Transport string `json:"transport"`
	MaxEvents int    `json:"max_events"`
}

// Descriptor 工具描述。
func (t *RecvTool) Descriptor() tool.Descriptor {
	return tool.Descriptor{
		ID:    RecvToolID,
		Group: tool.GroupMock,
		Name:  "Syslog 接收",
		Icon:  "syslog",
		Kind:  "builtin",
		Order: 3,
		Pages: []tool.Page{
			{
				ID:    "console",
				Title: "Syslog 接收",
				Views: []tool.ViewSpec{
					{
						ID: "recv-form", Kind: tool.ViewForm, Title: "接收配置",
						Form: &tool.FormSpec{
							Note: "在本机监听端口并实时接收 syslog 报文（UDP/TCP/TLS）。可配合「Syslog 发送」或其它设备/程序，验证报文是否送达服务器；解析结果显示在下方表格，统计见运行日志。",
							Fields: []tool.Field{
								{Key: "name", Label: "配置档名称", Kind: "text", Default: "default"},
								{Key: "host", Label: "监听地址", Kind: "text", Default: "0.0.0.0", Hint: "0.0.0.0 接收所有网卡；127.0.0.1 仅本机回环"},
								{Key: "port", Label: "监听端口", Kind: "text", Default: "1514", Hint: "514 为特权端口（需 root / 管理员）；普通用户建议 1514 等高端口"},
								{Key: "transport", Label: "传输协议", Kind: "enum", Options: []string{"udp", "tcp", "tls"}, Default: "udp"},
								{Key: "max_events", Label: "内存保留条数", Kind: "text", Default: "1000", Hint: "超出后丢弃最旧报文，防止内存无限增长"},
							},
							Buttons: []tool.Button{
								{ActionID: "start", Label: "启动监听", Primary: true},
								{ActionID: "stop", Label: "停止", Danger: true},
								{ActionID: "save_profile", Label: "保存配置档"},
								{ActionID: "delete_profile", Label: "删除配置档"},
								{ActionID: "clear", Label: "清空已接收"},
								{ActionID: "export_csv", Label: "导出 CSV"},
								{ActionID: "export_json", Label: "导出 JSON"},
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
								{ActionID: "stop", Label: "停止"},
								{ActionID: "delete_profile", Label: "删除", Danger: true},
							},
						},
					},
					{
						ID: "recv-table", Kind: tool.ViewTable, Title: "已接收报文",
						Table: &tool.TableSpec{
							PageSize: 50,
							Empty:    "（暂无报文；启动监听后，发送端发来的 syslog 会实时出现在这里）",
							Columns: []tool.Column{
								{Title: "#", Width: 60},
								{Title: "接收时间", Width: 170},
								{Title: "对端", Width: 150},
								{Title: "主机", Width: 110},
								{Title: "Facility", Width: 80},
								{Title: "Severity", Width: 80},
								{Title: "标签", Width: 90},
								{Title: "内容"},
							},
						},
					},
					{
						ID: "recv-log", Kind: tool.ViewLog, Title: "运行 / 接收日志",
						Log: &tool.LogSpec{Title: "运行 / 接收日志"},
					},
				},
			},
		},
	}
}

// Actions 动作清单。
func (t *RecvTool) Actions() []tool.Action {
	return []tool.Action{
		{ID: "start", Label: "启动监听", PageID: "console", LongRunning: true, Run: t.Start},
		{ID: "stop", Label: "停止", PageID: "console", Run: t.actionStop},
		{ID: "save_profile", Label: "保存配置档", PageID: "console", Run: t.actionSaveProfile},
		{ID: "delete_profile", Label: "删除配置档", PageID: "console", Run: t.actionDeleteProfile},
		{ID: "clear", Label: "清空已接收", PageID: "console", Run: t.actionClear},
		{ID: "export_csv", Label: "导出 CSV", PageID: "console", Run: t.actionExport(true)},
		{ID: "export_json", Label: "导出 JSON", PageID: "console", Run: t.actionExport(false)},
	}
}

// buildRecvConfig 把表单参数归一化为接收引擎配置。
func buildRecvConfig(params map[string]any) (recvConfig, error) {
	host := strings.TrimSpace(tool.ParamString(params, "host", "0.0.0.0"))
	if host == "" {
		host = "0.0.0.0"
	}
	port, err := strconv.Atoi(strings.TrimSpace(tool.ParamString(params, "port", "1514")))
	if err != nil || port < 0 || port > 65535 {
		return recvConfig{}, fmt.Errorf("端口需为 0-65535 的整数（0 = 内核分配临时端口）")
	}
	transport := strings.TrimSpace(tool.ParamString(params, "transport", "udp"))
	if transport != "udp" && transport != "tcp" && transport != "tls" {
		transport = "udp"
	}
	maxEvents, err := strconv.Atoi(strings.TrimSpace(tool.ParamString(params, "max_events", "1000")))
	if err != nil || maxEvents <= 0 {
		return recvConfig{}, fmt.Errorf("内存保留条数需为正整数")
	}
	return recvConfig{Host: host, Port: port, Transport: transport, MaxEvents: maxEvents}, nil
}

// ---------- Lifecycle 接口 ----------

// Start 启动接收引擎（阻塞直到退出或被停止）。
func (t *RecvTool) Start(ctx context.Context, params map[string]any, sink tool.Sink) error {
	cfg, err := buildRecvConfig(params)
	if err != nil {
		sink.Log("error", "配置错误: "+err.Error())
		return err
	}
	sink.Log("info", fmt.Sprintf("配置：监听 %v:%v/%v 内存保留 %v 条", cfg.Host, cfg.Port, cfg.Transport, cfg.MaxEvents))

	rcv := syslog.NewReceiver(syslog.ReceiverConfig{
		Host: cfg.Host, Port: cfg.Port, Transport: cfg.Transport, MaxEvents: cfg.MaxEvents,
	})
	if err := rcv.Listen(); err != nil {
		sink.Log("error", "监听失败: "+err.Error())
		sink.Toast("监听失败", false)
		return err
	}

	runCtx, cancel := context.WithCancel(ctx)
	t.setRcv(rcv, cancel, "starting")

	received := 0
	lastPush := time.Time{}

	onEvent := func(ev syslog.RecvEvent) {
		switch fmt.Sprint(ev["event"]) {
		case "started":
			addr := fmt.Sprint(ev["addr"])
			t.runMu.Lock()
			t.state = "running"
			t.runMu.Unlock()
			sink.Status("运行中 " + addr)
			sink.Log("ok", fmt.Sprintf("Syslog 接收已启动：%s/%s", addr, ev["transport"]))
		case "received":
			received++
			parsed, _ := ev["parsed"].(bool)
			level := "info"
			if !parsed {
				level = "warn"
			}
			sink.Log(level, fmt.Sprintf("#%v %s %s: %s", ev["seq"], ev["peer"],
				func() string {
					if parsed {
						return fmt.Sprintf("%s/%s", FacilityName(intFromAny(ev["facility"])), SeverityName(intFromAny(ev["severity"])))
					}
					return "未解析"
				}(), ev["raw"]))
			// 推送最新快照到表格（节流：至少 200ms 一次，避免高频刷表）。
			if time.Since(lastPush) >= 200*time.Millisecond {
				t.pushLatest(sink)
				lastPush = time.Now()
			}
			sink.Status(fmt.Sprintf("运行中 已接收 %d 条", received))
		case "stats":
			// 汇总统计（每条报文附带，合并到日志时节流输出）。
			if time.Since(lastPush) >= 200*time.Millisecond {
				sink.Log("info", fmt.Sprintf("统计：总 %v，可解析 %v，未解析 %v", ev["total"], ev["parsed"], ev["failed"]))
			}
		case "error":
			sink.Log("error", fmt.Sprintf("接收错误: %v", ev["error"]))
		case "stopped":
			sink.Log("info", fmt.Sprintf("接收结束：reason=%v", ev["reason"]))
		default:
			if b, err := json.Marshal(ev); err == nil {
				sink.Log("info", string(b))
			}
		}
	}

	runErr := rcv.Run(runCtx, onEvent)
	t.setRcv(nil, nil, "stopped")

	// 收尾推送最后一批快照。
	t.pushLatest(sink)

	switch {
	case runCtx.Err() != nil:
		sink.Status(fmt.Sprintf("已停止（已接收 %d 条）", received))
		sink.Log("warn", fmt.Sprintf("Syslog 接收已停止（共接收 %d 条）", received))
		sink.Toast("Syslog 接收已停止", true)
		return nil
	case runErr != nil:
		sink.Status("已停止")
		sink.Log("error", "Syslog 接收异常退出: "+runErr.Error())
		sink.Toast("Syslog 接收异常退出", false)
		return runErr
	}
	sink.Status(fmt.Sprintf("已结束（共接收 %d 条）", received))
	sink.Log("ok", fmt.Sprintf("Syslog 接收正常结束（共接收 %d 条）", received))
	sink.Toast(fmt.Sprintf("接收结束：%d 条", received), true)
	return nil
}

// Stop 停止接收引擎。
func (t *RecvTool) Stop() error {
	t.runMu.Lock()
	cancel := t.cancel
	t.runMu.Unlock()
	if cancel != nil {
		cancel()
	}
	return nil
}

// Status 返回 "running" | "stopped" | "starting"。
func (t *RecvTool) Status() string {
	t.runMu.Lock()
	defer t.runMu.Unlock()
	return t.state
}

// Snapshot 返回当前已接收报文与统计的线程安全快照（供界面仪器台实时读取）。
// 未在监听时返回最近一次运行收尾时保存的快照。
func (t *RecvTool) Snapshot() ([]syslog.RecvMsg, syslog.RecvStats) {
	return t.snapshot()
}

// ListenAddr 返回当前实际监听地址（如 "127.0.0.1:51234"）；未监听返回空串。
func (t *RecvTool) ListenAddr() string {
	t.runMu.Lock()
	rcv := t.rcv
	t.runMu.Unlock()
	if rcv == nil {
		return ""
	}
	return rcv.LocalAddr()
}

func (t *RecvTool) setRcv(rcv *syslog.Receiver, cancel context.CancelFunc, state string) {
	t.runMu.Lock()
	t.rcv = rcv
	t.cancel = cancel
	t.state = state
	t.runMu.Unlock()
}

// actionStop 停止动作。
func (t *RecvTool) actionStop(ctx context.Context, params map[string]any, sink tool.Sink) error {
	if err := t.Stop(); err != nil {
		return err
	}
	sink.Log("warn", "已请求停止 Syslog 接收")
	return nil
}

// actionClear 清空内存中已接收的报文与统计（监听保持不变）。
func (t *RecvTool) actionClear(ctx context.Context, params map[string]any, sink tool.Sink) error {
	t.runMu.Lock()
	rcv := t.rcv
	t.runMu.Unlock()
	if rcv != nil {
		rcv.Reset()
	}
	t.mu.Lock()
	t.latest = nil
	t.stats = syslog.RecvStats{}
	t.mu.Unlock()
	t.pushLatest(sink)
	sink.Log("info", "已清空已接收报文")
	sink.Toast("已清空", true)
	return nil
}

// pushLatest 把当前快照推送到表格视图。
func (t *RecvTool) pushLatest(sink tool.Sink) {
	events, stats := t.snapshot()
	t.mu.Lock()
	t.latest = events
	t.stats = stats
	t.mu.Unlock()
	rows := make([][]string, 0, len(events))
	for _, e := range events {
		rows = append(rows, []string{
			fmt.Sprint(e.Seq), e.Received, e.Peer, e.Host,
			FacilityName(e.Facility), SeverityName(e.Severity), e.Tag, e.Content,
		})
	}
	sink.Table([]string{"#", "接收时间", "对端", "主机", "Facility", "Severity", "标签", "内容"}, rows)
}

// snapshot 返回事件与统计快照。
func (t *RecvTool) snapshot() ([]syslog.RecvMsg, syslog.RecvStats) {
	t.runMu.Lock()
	rcv := t.rcv
	t.runMu.Unlock()
	if rcv == nil {
		t.mu.Lock()
		defer t.mu.Unlock()
		return append([]syslog.RecvMsg(nil), t.latest...), t.stats
	}
	return rcv.Snapshot()
}

// actionSaveProfile 保存配置档（tool_profiles，tool_id=syslog-recv，同名更新）。
// 传入 _old_name（当前表单原来对应的配置档名）且与 name 不同 → 原地重命名该配置档（保留 id / created_at）。
func (t *RecvTool) actionSaveProfile(ctx context.Context, params map[string]any, sink tool.Sink) error {
	name := strings.TrimSpace(tool.ParamString(params, "name", ""))
	if name == "" {
		return fmt.Errorf("配置档名称不能为空")
	}
	old := strings.TrimSpace(tool.ParamString(params, "_old_name", ""))
	cfg, err := buildRecvConfig(params)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	p := &model.ToolProfile{ToolID: RecvToolID, Name: name, ConfigJSON: string(raw)}
	existing, err := t.st.ListToolProfiles(RecvToolID)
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
func (t *RecvTool) actionDeleteProfile(ctx context.Context, params map[string]any, sink tool.Sink) error {
	name := strings.TrimSpace(tool.ParamString(params, "name", ""))
	if name == "" {
		name = strings.TrimSpace(tool.ParamString(params, "_entry_id", ""))
	}
	if name == "" {
		return fmt.Errorf("配置档名称不能为空")
	}
	existing, err := t.st.ListToolProfiles(RecvToolID)
	if err != nil {
		return err
	}
	for i := range existing {
		if existing[i].Name == name {
			if err := t.st.DeleteToolProfile(RecvToolID, existing[i].ID); err != nil {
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

// ---------- 列表数据源 / 详情回填 ----------

// sourceProfileEntries 列表卡片数据源：按名称 / 监听地址模糊过滤。
func (t *RecvTool) sourceProfileEntries(filter string) ([]tool.ProfileEntry, error) {
	profiles, err := t.st.ListToolProfiles(RecvToolID)
	if err != nil {
		return nil, err
	}
	needle := strings.ToLower(strings.TrimSpace(filter))
	out := make([]tool.ProfileEntry, 0, len(profiles))
	for _, p := range profiles {
		var cfg recvConfig
		_ = json.Unmarshal([]byte(p.ConfigJSON), &cfg)
		target := fmt.Sprintf("%s:%d", cfg.Host, cfg.Port)
		if needle != "" && !strings.Contains(strings.ToLower(p.Name), needle) && !strings.Contains(strings.ToLower(target), needle) {
			continue
		}
		out = append(out, tool.ProfileEntry{
			ID:     p.Name,
			Title:  p.Name,
			Sub:    target,
			Status: "idle",
			Meta: []string{
				cfg.Transport, fmt.Sprintf("保留 %d 条", cfg.MaxEvents),
			},
		})
	}
	return out, nil
}

// LoadEntry 按配置档名还原表单参数（实现 tool.ProfileLoader）。
func (t *RecvTool) LoadEntry(id string) (map[string]any, error) {
	profiles, err := t.st.ListToolProfiles(RecvToolID)
	if err != nil {
		return nil, err
	}
	for _, p := range profiles {
		if p.Name != id {
			continue
		}
		var cfg recvConfig
		_ = json.Unmarshal([]byte(p.ConfigJSON), &cfg)
		return map[string]any{
			"name":       p.Name,
			"host":       cfg.Host,
			"port":       fmt.Sprint(cfg.Port),
			"transport":  cfg.Transport,
			"max_events": fmt.Sprint(cfg.MaxEvents),
		}, nil
	}
	return nil, fmt.Errorf("配置档「%s」不存在", id)
}

// actionExport 导出当前已接收事件到 <项目根>/exports/。
func (t *RecvTool) actionExport(asCSV bool) func(ctx context.Context, params map[string]any, sink tool.Sink) error {
	return func(ctx context.Context, params map[string]any, sink tool.Sink) error {
		events, _ := t.snapshot()
		if len(events) == 0 {
			return fmt.Errorf("暂无可导出的报文，请先启动监听并收到数据")
		}
		outDir := filepath.Join(t.root, "exports")
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			return fmt.Errorf("创建导出目录失败: %w", err)
		}
		stamp := stampNow()
		// 复用解析工具的落库模型，转换为 CSV/JSON 行。
		rows := make([]model.SyslogEvent, 0, len(events))
		for _, e := range events {
			rows = append(rows, model.SyslogEvent{
				ID: e.Seq, Ts: e.Received, Host: e.Host, Facility: e.Facility,
				Severity: e.Severity, Tag: e.Tag, Content: e.Content, Raw: e.Raw,
			})
		}
		var path string
		var err error
		if asCSV {
			path = filepath.Join(outDir, fmt.Sprintf("syslog_recv_%s.csv", stamp))
			err = writeSyslogCSV(path, rows)
		} else {
			path = filepath.Join(outDir, fmt.Sprintf("syslog_recv_%s.json", stamp))
			err = writeSyslogJSON(path, rows)
		}
		if err != nil {
			return err
		}
		sink.Log("ok", fmt.Sprintf("已导出 %d 条报文 → %s", len(rows), path))
		sink.Toast(fmt.Sprintf("已导出 %d 条 → %s", len(rows), path), true)
		sink.Refresh()
		return nil
	}
}

var (
	_ tool.Tool          = (*RecvTool)(nil)
	_ tool.Lifecycle     = (*RecvTool)(nil)
	_ tool.ProfileLoader = (*RecvTool)(nil)
)

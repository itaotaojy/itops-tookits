package plugin

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"it-ops-tookits/internal/tool"
)

type memSink struct {
	mu     sync.Mutex
	logs   []string
	tables [][2]any // {cols, rows}
	progs  [][2]int
}

func (s *memSink) Log(level, line string) {
	s.mu.Lock()
	s.logs = append(s.logs, level+"|"+line)
	s.mu.Unlock()
}
func (s *memSink) Progress(cur, total int) {
	s.mu.Lock()
	s.progs = append(s.progs, [2]int{cur, total})
	s.mu.Unlock()
}
func (s *memSink) Table(columns []string, rows [][]string) {
	s.mu.Lock()
	s.tables = append(s.tables, [2]any{columns, rows})
	s.mu.Unlock()
}
func (s *memSink) Toast(msg string, ok bool)      {}
func (s *memSink) Refresh()                       {}
func (s *memSink) Status(text string)             {}
func (s *memSink) Backfill(params map[string]any) {}

func (s *memSink) logsText() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.logs, "\n")
}

func validManifest() *Manifest {
	return &Manifest{
		APIVersion:      APIVersion,
		Kind:            KindTool,
		Name:            "demo-plugin",
		Version:         "0.1.0",
		Description:     "测试插件",
		Entrypoint:      map[string]string{PlatformKey(): "bin/demo.exe"},
		Runtime:         RuntimeStdioRPC,
		ProtocolVersion: ProtocolVersion,
		Permissions:     []string{"exec", "network"},
	}
}

// TestValidateManifest 清单校验：合法通过，各类非法输入被拒并给出原因。
func TestValidateManifest(t *testing.T) {
	if err := Validate(validManifest()); err != nil {
		t.Fatalf("合法清单不应报错: %v", err)
	}
	// 缺省 runtime / protocolVersion 会被补默认值
	m := validManifest()
	m.Runtime, m.ProtocolVersion = "", 0
	if err := Validate(m); err != nil || m.ProtocolVersion != ProtocolVersion {
		t.Errorf("缺省 protocolVersion 应自动补 1: err=%v pv=%d", err, m.ProtocolVersion)
	}

	cases := []struct {
		name   string
		mutate func(m *Manifest)
		expect string
	}{
		{"apiVersion", func(m *Manifest) { m.APIVersion = "itops.plugin/v2" }, "apiVersion"},
		{"kind", func(m *Manifest) { m.Kind = "provider" }, "kind"},
		{"name 大写", func(m *Manifest) { m.Name = "Demo" }, "name"},
		{"name 下划线", func(m *Manifest) { m.Name = "demo_plugin" }, "name"},
		{"name 太短", func(m *Manifest) { m.Name = "d" }, "name"},
		{"name 数字开头", func(m *Manifest) { m.Name = "1demo" }, "name"},
		{"semver", func(m *Manifest) { m.Version = "v0.1" }, "version"},
		{"description 超长", func(m *Manifest) { m.Description = strings.Repeat("长", 121) }, "description"},
		{"runtime", func(m *Manifest) { m.Runtime = "wasm" }, "runtime"},
		{"protocolVersion", func(m *Manifest) { m.ProtocolVersion = 2 }, "protocolVersion"},
		{"缺 entrypoint", func(m *Manifest) { m.Entrypoint = nil }, "entrypoint"},
		{"entrypoint 空值", func(m *Manifest) { m.Entrypoint[PlatformKey()] = "  " }, "entrypoint"},
		{"entrypoint 绝对路径", func(m *Manifest) { m.Entrypoint[PlatformKey()] = "/usr/bin/x" }, "相对路径"},
		{"entrypoint 穿越", func(m *Manifest) { m.Entrypoint[PlatformKey()] = "../x.exe" }, "相对路径"},
		{"缺当前平台", func(m *Manifest) { m.Entrypoint = map[string]string{"plan9-mips": "bin/x"} }, "平台"},
		{"未知权限", func(m *Manifest) { m.Permissions = []string{"root"} }, "权限"},
	}
	for _, c := range cases {
		m := validManifest()
		c.mutate(m)
		err := Validate(m)
		if err == nil {
			t.Errorf("[%s] 期望报错却通过", c.name)
			continue
		}
		if !strings.Contains(err.Error(), c.expect) {
			t.Errorf("[%s] 错误信息应包含 %q，实际: %v", c.name, c.expect, err)
		}
	}
}

// buildFakePlugin 把 testdata/fakeplugin 编译到 target 路径。
func buildFakePlugin(t *testing.T, target string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "build", "-o", target, "./testdata/fakeplugin")
	cmd.Env = append(os.Environ(), "GOPROXY=off")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("构建 fakeplugin 失败: %v\n%s", err, out)
	}
}

// makeFakePluginDir 生成一个完整的插件目录（plugin.yaml + bin/fake.exe + 可选 mode.txt）。
// dirName 为目录名，manifestName 为 plugin.yaml 里的 name（两者不同用于测试不一致拦截）。
func makeFakePluginDir(t *testing.T, pluginsRoot, dirName, manifestName, mode string) string {
	t.Helper()
	dir := filepath.Join(pluginsRoot, dirName)
	exe := "bin/fake.exe"
	if runtime.GOOS != "windows" {
		exe = "bin/fake"
	}
	buildFakePlugin(t, filepath.Join(dir, filepath.FromSlash(exe)))
	manifest := "apiVersion: itops.plugin/v1\nkind: tool\nname: " + manifestName + "\nversion: 0.2.0\ndescription: 替身插件\nentrypoint:\n  " + PlatformKey() + ": " + exe + "\nruntime: stdio-jsonrpc\nprotocolVersion: 1\npermissions: [exec]\n"
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if mode != "" {
		if err := os.WriteFile(filepath.Join(dir, "mode.txt"), []byte(mode), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// TestManagerLifecycleWithDemoPlugin 用仓库里的示例插件（examples/ping-batch）走完整生命周期：
// 安装 → 注册到 ToolRegistry（Group=plugins / Kind=plugin）→ 调用动作（表格/日志/进度）→ 禁用 → 再启用 → 卸载。
func TestManagerLifecycleWithDemoPlugin(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(root, "examples", "ping-batch")
	exeName := "ping-batch.exe"
	if runtime.GOOS != "windows" {
		exeName = "ping-batch-linux-amd64"
	}
	if _, err := os.Stat(filepath.Join(src, "bin", exeName)); err != nil {
		t.Skipf("示例插件未构建（%s 不存在），先运行 package.ps1 或 go build ./cmd/demo-ping", filepath.Join(src, "bin", exeName))
	}

	pluginsRoot := filepath.Join(t.TempDir(), "plugins")
	reg := tool.NewRegistry()
	// 放一个内置工具占冲突检测的对照
	if err := reg.Register(dummyTool{id: "mib-parse"}); err != nil {
		t.Fatal(err)
	}
	m := NewManager(pluginsRoot, reg)

	if err := m.Install(src); err != nil {
		t.Fatalf("Install 失败: %v", err)
	}
	if _, err := os.Stat(filepath.Join(pluginsRoot, "ping-batch", "plugin.yaml")); err != nil {
		t.Fatalf("安装后 plugins/ping-batch/plugin.yaml 应存在: %v", err)
	}
	// 重复安装被拒
	if err := m.Install(src); err == nil {
		t.Errorf("重复安装应报错")
	}

	// 注册表：Group=plugins、Kind=plugin、含 3 个视图与 run 动作
	tl := reg.Get("ping-batch")
	if tl == nil {
		t.Fatal("安装后 ToolRegistry 应包含 ping-batch")
	}
	d := tl.Descriptor()
	if d.Kind != "plugin" || d.Group != tool.GroupPlugins || d.Name != "批量 Ping" || d.Icon != "ping" {
		t.Errorf("描述符不符: %+v", d)
	}
	if len(d.Pages) != 1 || len(d.Pages[0].Views) != 3 {
		t.Fatalf("页/视图数量不符: %+v", d.Pages)
	}
	forms, tables, logs := 0, 0, 0
	for _, v := range d.Pages[0].Views {
		switch v.Kind {
		case tool.ViewForm:
			forms++
			if v.Form == nil || len(v.Form.Fields) != 3 || len(v.Form.Buttons) != 1 || v.Form.Buttons[0].ActionID != "run" {
				t.Errorf("表单不符合预期: %+v", v.Form)
			}
		case tool.ViewTable:
			tables++
			if v.Table == nil || len(v.Table.Columns) != 6 {
				t.Errorf("表格列不符合预期: %+v", v.Table)
			}
		case tool.ViewLog:
			logs++
		}
	}
	if forms != 1 || tables != 1 || logs != 1 {
		t.Errorf("视图应各 1 个: form=%d table=%d log=%d", forms, tables, logs)
	}
	acts := tl.Actions()
	if len(acts) != 1 || acts[0].ID != "run" || !acts[0].LongRunning {
		t.Fatalf("动作清单不符: %+v", acts)
	}

	// 调用：日志 + 进度 + 表格 + 成功返回
	sink := &memSink{}
	params := map[string]any{"hosts": "127.0.0.1", "count": "1", "timeout_ms": "1000"}
	if err := acts[0].Run(context.Background(), params, sink); err != nil {
		t.Fatalf("调用 ping-batch run 失败: %v\nlogs=%s", err, sink.logsText())
	}
	if !strings.Contains(sink.logsText(), "开始批量 Ping") || !strings.Contains(sink.logsText(), "批量 Ping 完成") {
		t.Errorf("日志通知未送达 sink:\n%s", sink.logsText())
	}
	if len(sink.tables) != 1 {
		t.Fatalf("应收到 1 次表格通知，实际 %d", len(sink.tables))
	}
	rows := sink.tables[0][1].([][]string)
	if len(rows) != 1 || rows[0][0] != "127.0.0.1" || rows[0][1] != "在线" {
		t.Errorf("表格内容不符: %v", rows)
	}
	if len(sink.progs) == 0 || sink.progs[len(sink.progs)-1] != [2]int{1, 1} {
		t.Errorf("进度通知不符: %v", sink.progs)
	}

	// 参数缺失：插件返回 {"ok":false,"error":...} → 宿主返回 error
	if err := acts[0].Run(context.Background(), map[string]any{"hosts": ""}, &memSink{}); err == nil || !strings.Contains(err.Error(), "至少填写一个目标主机") {
		t.Errorf("空 hosts 应返回插件错误，得到: %v", err)
	}

	// 列表：已启用且存活
	items := m.List()
	if len(items) != 1 || items[0].Name != "ping-batch" || !items[0].Enabled || !items[0].Alive || items[0].Version != "0.1.0" {
		t.Fatalf("List 不符: %+v", items)
	}
	// lock 文件持久化
	lock, err := os.ReadFile(filepath.Join(pluginsRoot, "plugins.lock.yaml"))
	if err != nil || !strings.Contains(string(lock), "ping-batch") {
		t.Fatalf("lock 文件应包含 ping-batch: %v %q", err, string(lock))
	}

	// 禁用 → 注销 + 进程退出
	if err := m.Disable("ping-batch"); err != nil {
		t.Fatalf("Disable 失败: %v", err)
	}
	if reg.Has("ping-batch") {
		t.Errorf("禁用后注册表不应再有 ping-batch")
	}
	if items := m.List(); items[0].Enabled || items[0].Alive {
		t.Errorf("禁用后 List 应为未启用: %+v", items[0])
	}

	// 新管理器从 lock 恢复：先禁用状态（lock 已更新）→ 再启用 → 新管理器 LoadEnabled 自动拉起
	if err := m.Enable("ping-batch"); err != nil {
		t.Fatalf("再次 Enable 失败: %v", err)
	}
	reg2 := tool.NewRegistry()
	m2 := NewManager(pluginsRoot, reg2)
	m2.LoadEnabled()
	if !reg2.Has("ping-batch") {
		t.Fatalf("LoadEnabled 后新注册表应包含 ping-batch")
	}
	m2.StopAll()

	// 卸载 → 目录清空 + 注销
	if err := m.Uninstall("ping-batch"); err != nil {
		t.Fatalf("Uninstall 失败: %v", err)
	}
	if _, err := os.Stat(filepath.Join(pluginsRoot, "ping-batch")); !os.IsNotExist(err) {
		t.Errorf("卸载后插件目录应被删除")
	}
	if reg.Has("ping-batch") {
		t.Errorf("卸载后注册表不应再有 ping-batch")
	}
	if items := m.List(); len(items) != 0 {
		t.Errorf("卸载后 List 应为空: %+v", items)
	}
}

// TestEnableRejects 启用失败路径：目录名与清单不一致、与保留工具重名、缺入口、坏清单。
func TestEnableRejects(t *testing.T) {
	pluginsRoot := filepath.Join(t.TempDir(), "plugins")
	reg := tool.NewRegistry()
	_ = reg.Register(dummyTool{id: "snmp-mock"})
	m := NewManager(pluginsRoot, reg)

	// 1) 目录不存在 / 无清单
	if err := m.Enable("no-such"); err == nil {
		t.Error("启用不存在的插件应报错")
	}
	// 2) 目录名 != 清单 name
	dir := makeFakePluginDir(t, pluginsRoot, "wrong-dir", "fake-tool", "")
	if err := m.Enable("wrong-dir"); err == nil || !strings.Contains(err.Error(), "不一致") {
		t.Errorf("目录名与清单不一致应报错，得到: %v", err)
	}
	_ = os.RemoveAll(dir)

	// 3) 与已有工具重名（保留名）
	dir = makeFakePluginDir(t, pluginsRoot, "snmp-mock", "snmp-mock", "")
	if err := m.Enable("snmp-mock"); err == nil || !strings.Contains(err.Error(), "冲突") {
		t.Errorf("与内置工具重名应报错，得到: %v", err)
	}
	_ = os.RemoveAll(dir)

	// 4) 入口文件缺失
	bad := filepath.Join(pluginsRoot, "ghost-plugin")
	_ = os.MkdirAll(bad, 0o755)
	_ = os.WriteFile(filepath.Join(bad, "plugin.yaml"), []byte("apiVersion: itops.plugin/v1\nkind: tool\nname: ghost-plugin\nversion: 0.1.0\nentrypoint:\n  "+PlatformKey()+": bin/none.exe\n"), 0o644)
	if err := m.Enable("ghost-plugin"); err == nil || !strings.Contains(err.Error(), "入口不存在") {
		t.Errorf("入口缺失应报错，得到: %v", err)
	}
	_ = os.RemoveAll(bad)

	// 5) 插件启动即崩溃（握手前退出）
	dir = makeFakePluginDir(t, pluginsRoot, "boom-plugin", "boom-plugin", "crash")
	if err := m.Enable("boom-plugin"); err == nil || !strings.Contains(err.Error(), "握手失败") {
		t.Errorf("启动即崩溃应报握手失败，得到: %v", err)
	}
	if reg.Has("boom-plugin") {
		t.Error("失败的插件不应注册到 ToolRegistry")
	}
	// List 显示错误信息
	var foundErr string
	for _, it := range m.List() {
		if it.Name == "boom-plugin" {
			foundErr = it.Error
		}
	}
	if !strings.Contains(foundErr, "握手失败") {
		t.Errorf("List 应显示错误: %q", foundErr)
	}
	_ = os.RemoveAll(dir)

	// 6) descriptor 无页面
	dir = makeFakePluginDir(t, pluginsRoot, "empty-plugin", "empty-plugin", "nopages")
	if err := m.Enable("empty-plugin"); err == nil || !strings.Contains(err.Error(), "未声明任何页面") {
		t.Errorf("空页面 descriptor 应被拒绝，得到: %v", err)
	}
	_ = os.RemoveAll(dir)
}

// TestRuntimeInvokeSemantics 替身插件校验 invoke 语义：通知转 sink、{"ok":false} 转错误、进程崩溃后调用立即失败。
func TestRuntimeInvokeSemantics(t *testing.T) {
	pluginsRoot := filepath.Join(t.TempDir(), "plugins")
	makeFakePluginDir(t, pluginsRoot, "fake-tool", "fake-tool", "")
	reg := tool.NewRegistry()
	m := NewManager(pluginsRoot, reg)
	if err := m.Enable("fake-tool"); err != nil {
		t.Fatalf("Enable 失败: %v", err)
	}
	defer m.StopAll()

	tl := reg.Get("fake-tool")
	if tl == nil {
		t.Fatal("fake-tool 未注册")
	}
	acts := tl.Actions()
	if len(acts) != 3 {
		t.Fatalf("应有 run/fail/crash 三个动作: %+v", acts)
	}
	byID := map[string]tool.Action{}
	for _, a := range acts {
		byID[a.ID] = a
	}

	// run：log / progress / table 通知全部送达
	sink := &memSink{}
	if err := byID["run"].Run(context.Background(), map[string]any{}, sink); err != nil {
		t.Fatalf("run 失败: %v", err)
	}
	if !strings.Contains(sink.logsText(), "hello from fake") {
		t.Errorf("log 通知未送达: %q", sink.logsText())
	}
	if len(sink.progs) != 1 || sink.progs[0] != [2]int{1, 2} {
		t.Errorf("progress 通知不符: %v", sink.progs)
	}
	if len(sink.tables) != 1 {
		t.Fatalf("table 通知未送达: %v", sink.tables)
	}
	rows := sink.tables[0][1].([][]string)
	if len(rows) != 2 || rows[0][0] != "a1" || rows[1][1] != "b2" {
		t.Errorf("table 内容不符: %v", rows)
	}

	// fail：result.ok=false → error 带插件错误文本
	if err := byID["fail"].Run(context.Background(), map[string]any{}, &memSink{}); err == nil || err.Error() != "boom" {
		t.Errorf("fail 应返回 error=boom，得到: %v", err)
	}

	// 未知动作：JSON-RPC error → 返回错误
	rt := m.RuntimeOf("fake-tool")
	if err := rt.Invoke("nope", nil, &memSink{}); err == nil || !strings.Contains(err.Error(), "未知动作") {
		t.Errorf("未知动作应返回 RPC 错误，得到: %v", err)
	}

	// crash：进程退出 → 调用返回错误，之后 Alive=false，再调用立即失败
	if err := byID["crash"].Run(context.Background(), map[string]any{}, &memSink{}); err == nil {
		t.Errorf("crash 应返回错误")
	}
	waitNotAlive(t, rt)
	if rt.Alive() {
		t.Errorf("crash 后 Alive 应为 false")
	}
	if err := rt.Invoke("run", nil, &memSink{}); err == nil || !strings.Contains(err.Error(), "已退出") {
		t.Errorf("进程退出后调用应立即返回「已退出」，得到: %v", err)
	}
	// List 中显示 未存活
	for _, it := range m.List() {
		if it.Name == "fake-tool" && (it.Alive || !it.Enabled) {
			t.Errorf("List 应显示 Enabled=true Alive=false: %+v", it)
		}
	}
}

func waitNotAlive(t *testing.T, rt *Runtime) {
	t.Helper()
	for i := 0; i < 100; i++ {
		if !rt.Alive() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("等待插件进程退出超时")
}

// dummyTool 仅用于占位的 Tool（冲突检测）。
type dummyTool struct{ id string }

func (d dummyTool) Descriptor() tool.Descriptor {
	return tool.Descriptor{ID: d.id, Group: tool.GroupParse, Name: d.id, Kind: "builtin"}
}
func (d dummyTool) Actions() []tool.Action { return nil }

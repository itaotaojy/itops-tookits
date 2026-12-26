package plugin

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"

	"it-ops-tookits/internal/tool"
)

// 安装包限制（对齐 deploy-toolkit-go 的安全阈值）。
const (
	maxInstallFiles = 500
	maxInstallBytes = 200 << 20 // 200MB
)

// PluginTool 把一个已启动的插件进程适配为 tool.Tool。
type PluginTool struct {
	desc    *DescriptorDTO
	rt      *Runtime
	td      tool.Descriptor
	actions []tool.Action
}

// Descriptor 返回工具描述（Kind=plugin，Group=plugins，ID=清单 name）。
func (p *PluginTool) Descriptor() tool.Descriptor { return p.td }

// Actions 返回插件动作清单：Run 均转发到插件进程的 invoke。
func (p *PluginTool) Actions() []tool.Action { return p.actions }

func newPluginTool(name string, dto *DescriptorDTO, rt *Runtime) *PluginTool {
	dto.ID = name
	if dto.Kind == "" {
		dto.Kind = "plugin"
	}
	pt := &PluginTool{desc: dto, rt: rt, td: dto.toToolDescriptor()}
	dtos := dto.Actions
	if len(dtos) == 0 {
		dtos = []ActionDTO{{ID: "run", Label: "运行"}}
	}
	for _, d := range dtos {
		d := d
		label := d.Label
		if label == "" {
			label = d.ID
		}
		pt.actions = append(pt.actions, tool.Action{
			ID:          d.ID,
			Label:       label,
			PageID:      d.PageID,
			LongRunning: d.LongRunning,
			Run: func(ctx context.Context, params map[string]any, sink tool.Sink) error {
				return rt.Invoke(d.ID, params, sink)
			},
		})
	}
	return pt
}

// Installed 描述一个已安装（位于 plugins 目录下）的插件。
type Installed struct {
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description"`
	Dir         string `json:"dir"`
	Enabled     bool   `json:"enabled"`
	Alive       bool   `json:"alive"`
	Error       string `json:"error"`
}

// Manager 管理 <projectRoot>/plugins 下的插件：安装/启用/禁用/卸载 + lock 文件。
type Manager struct {
	dir      string
	reg      *tool.Registry
	lockPath string

	mu       sync.Mutex
	runtimes map[string]*Runtime
	errors   map[string]string
}

// NewManager 创建插件管理器。dir 为插件根目录（不存在会自动创建）。
func NewManager(dir string, reg *tool.Registry) *Manager {
	_ = os.MkdirAll(dir, 0o755)
	return &Manager{
		dir:      dir,
		reg:      reg,
		lockPath: filepath.Join(dir, "plugins.lock.yaml"),
		runtimes: map[string]*Runtime{},
		errors:   map[string]string{},
	}
}

type lockDoc struct {
	Enabled []string `yaml:"enabled"`
}

func (m *Manager) loadLock() []string {
	b, err := os.ReadFile(m.lockPath)
	if err != nil {
		return nil
	}
	var doc lockDoc
	if yaml.Unmarshal(b, &doc) != nil {
		return nil
	}
	return doc.Enabled
}

func (m *Manager) saveLock() error {
	m.mu.Lock()
	names := make([]string, 0, len(m.runtimes))
	for n := range m.runtimes {
		names = append(names, n)
	}
	m.mu.Unlock()
	sort.Strings(names)
	b, err := yaml.Marshal(lockDoc{Enabled: names})
	if err != nil {
		return err
	}
	return os.WriteFile(m.lockPath, b, 0o644)
}

// Dir 返回插件根目录。
func (m *Manager) Dir() string { return m.dir }

// List 扫描插件目录，返回全部已安装插件（含错误信息）。
func (m *Manager) List() []Installed {
	entries, err := os.ReadDir(m.dir)
	if err != nil {
		return nil
	}
	var out []Installed
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(m.dir, e.Name())
		item := Installed{Name: e.Name(), Dir: dir}
		man, err := LoadManifest(dir)
		if err != nil {
			item.Error = err.Error()
			out = append(out, item)
			continue
		}
		item.Name = man.Name
		item.Version = man.Version
		item.Description = man.Description
		m.mu.Lock()
		rt := m.runtimes[man.Name]
		item.Error = m.errors[man.Name]
		m.mu.Unlock()
		if rt != nil {
			item.Enabled = true
			item.Alive = rt.Alive()
		}
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// LoadEnabled 启动时按 lock 文件启用上次启用的插件；单个失败不影响其它插件。
func (m *Manager) LoadEnabled() {
	for _, name := range m.loadLock() {
		if err := m.Enable(name); err != nil {
			// 错误已记录在 m.errors，由插件管理页展示
			continue
		}
	}
}

// Enable 启动插件进程、握手 descriptor 并注册到 ToolRegistry。
func (m *Manager) Enable(name string) error {
	m.mu.Lock()
	if _, ok := m.runtimes[name]; ok {
		m.mu.Unlock()
		return nil
	}
	m.mu.Unlock()

	dir := filepath.Join(m.dir, name)
	man, err := LoadManifest(dir)
	if err != nil {
		m.setError(name, err)
		return err
	}
	if man.Name != name {
		err := fmt.Errorf("插件目录名 %q 与清单 name %q 不一致", name, man.Name)
		m.setError(name, err)
		return err
	}
	if m.reg.Has(man.Name) {
		err := fmt.Errorf("工具 ID %q 与已有工具冲突（保留名，不能与内置工具重名）", man.Name)
		m.setError(name, err)
		return err
	}
	rt, desc, err := StartRuntime(man.Name, dir, man)
	if err != nil {
		m.setError(name, err)
		return err
	}
	pt := newPluginTool(man.Name, desc, rt)
	if err := m.reg.Register(pt); err != nil {
		rt.Stop()
		m.setError(name, err)
		return err
	}
	m.mu.Lock()
	m.runtimes[name] = rt
	delete(m.errors, name)
	m.mu.Unlock()
	_ = m.saveLock()
	return nil
}

// Disable 停止插件进程并从 ToolRegistry 注销。
func (m *Manager) Disable(name string) error {
	m.mu.Lock()
	rt := m.runtimes[name]
	delete(m.runtimes, name)
	m.mu.Unlock()
	m.reg.Unregister(name)
	if rt != nil {
		rt.Stop()
	}
	_ = m.saveLock()
	return nil
}

// Install 从本地目录安装插件：校验清单 → 拷贝到插件目录 → 启用。
func (m *Manager) Install(srcDir string) error {
	srcDir, err := filepath.Abs(srcDir)
	if err != nil {
		return err
	}
	if fi, err := os.Stat(srcDir); err != nil || !fi.IsDir() {
		return fmt.Errorf("源目录不存在: %s", srcDir)
	}
	man, err := LoadManifest(srcDir)
	if err != nil {
		return err
	}
	if m.reg.Has(man.Name) {
		return fmt.Errorf("工具 ID %q 与已有工具冲突（保留名）", man.Name)
	}
	target := filepath.Join(m.dir, man.Name)
	if _, err := os.Stat(target); err == nil {
		return fmt.Errorf("插件 %q 已安装，请先卸载", man.Name)
	}
	// 拷贝并检查数量/体积限制与路径穿越
	files, total := 0, int64(0)
	err = filepath.Walk(srcDir, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil {
			return err
		}
		if strings.HasPrefix(rel, "..") {
			return fmt.Errorf("非法路径: %s", path)
		}
		if info.IsDir() {
			return os.MkdirAll(filepath.Join(target, rel), 0o755)
		}
		files++
		total += info.Size()
		if files > maxInstallFiles {
			return fmt.Errorf("安装包文件数超过上限 %d", maxInstallFiles)
		}
		if total > maxInstallBytes {
			return fmt.Errorf("安装包体积超过上限 %d MB", maxInstallBytes>>20)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(target, rel), data, info.Mode().Perm())
	})
	if err != nil {
		_ = os.RemoveAll(target)
		return fmt.Errorf("拷贝插件文件失败: %w", err)
	}
	return m.Enable(man.Name)
}

// Uninstall 停用并删除插件目录。
func (m *Manager) Uninstall(name string) error {
	_ = m.Disable(name)
	dir := filepath.Join(m.dir, name)
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("删除插件目录失败: %w", err)
	}
	m.mu.Lock()
	delete(m.errors, name)
	m.mu.Unlock()
	_ = m.saveLock()
	return nil
}

// RuntimeOf 返回插件运行时（测试用）。
func (m *Manager) RuntimeOf(name string) *Runtime {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.runtimes[name]
}

// StopAll 停止全部插件进程（应用退出时调用）。
func (m *Manager) StopAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, rt := range m.runtimes {
		rt.Stop()
	}
}

func (m *Manager) setError(name string, err error) {
	m.mu.Lock()
	if err == nil {
		delete(m.errors, name)
	} else {
		m.errors[name] = err.Error()
	}
	m.mu.Unlock()
}

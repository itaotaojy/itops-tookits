package tool

import (
	"fmt"
	"sort"
	"sync"
)

// Registry 工具注册表：内置工具与插件工具统一注册；导航菜单据此动态生成。
type Registry struct {
	mu    sync.RWMutex
	tools map[string]Tool
	order []string
}

// NewRegistry 创建空注册表。
func NewRegistry() *Registry {
	return &Registry{tools: map[string]Tool{}}
}

// Register 注册一个工具；ID 重复（含内置保留名冲突）返回错误。
func (r *Registry) Register(t Tool) error {
	d := t.Descriptor()
	if d.ID == "" {
		return fmt.Errorf("工具 ID 不能为空")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.tools[d.ID]; exists {
		return fmt.Errorf("工具 ID %q 已存在（保留名冲突）", d.ID)
	}
	r.tools[d.ID] = t
	r.order = append(r.order, d.ID)
	return nil
}

// Unregister 移除一个工具（插件禁用/卸载时调用）。
func (r *Registry) Unregister(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.tools[id]; !ok {
		return
	}
	delete(r.tools, id)
	for i, x := range r.order {
		if x == id {
			r.order = append(r.order[:i], r.order[i+1:]...)
			break
		}
	}
}

// Get 按 ID 取工具。
func (r *Registry) Get(id string) Tool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.tools[id]
}

// All 返回全部工具，按分组顺序（parse → mock → plugins）与 Order/名称排序。
func (r *Registry) All() []Tool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Tool, 0, len(r.order))
	for _, id := range r.order {
		out = append(out, r.tools[id])
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].Descriptor(), out[j].Descriptor()
		ga, gb := groupRank(a.Group), groupRank(b.Group)
		if ga != gb {
			return ga < gb
		}
		if a.Order != b.Order {
			return a.Order < b.Order
		}
		return a.ID < b.ID
	})
	return out
}

// ByGroup 返回某分组下的工具（保持 All 的顺序）。
func (r *Registry) ByGroup(group string) []Tool {
	var out []Tool
	for _, t := range r.All() {
		if t.Descriptor().Group == group {
			out = append(out, t)
		}
	}
	return out
}

// IDs 返回全部已注册工具 ID（用于插件保留名校验）。
func (r *Registry) IDs() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.tools))
	for id := range r.tools {
		out = append(out, id)
	}
	return out
}

// Has 判断 ID 是否已注册。
func (r *Registry) Has(id string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.tools[id]
	return ok
}

func groupRank(g string) int {
	switch g {
	case GroupParse:
		return 0
	case GroupMock:
		return 1
	case GroupPlugins:
		return 2
	}
	return 3
}

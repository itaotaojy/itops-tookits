package mibparse

import (
	"sort"
	"strconv"
	"strings"

	"it-ops-tookits/internal/model"
	"it-ops-tookits/internal/tool"
)

// oidNode 是 OID 前缀树的一个节点（每个节点对应一个数字弧）。
type oidNode struct {
	seg      string // 本段数字，如 "1"、"3"
	prefix   string // 从根到本节点的完整前缀，如 "1.3.6.1"
	name     string // 该 OID 对应的对象名称（有则填）
	entry    *model.OidEntry
	children map[string]*oidNode
}

func newNode(seg, prefix string) *oidNode {
	return &oidNode{seg: seg, prefix: prefix, children: map[string]*oidNode{}}
}

// oidTrie 是某任务全部 OID 的前缀树（内存缓存；UI 只懒加载可见分支，见 R9）。
type oidTrie struct {
	root *oidNode
	idx  map[string]*oidNode // prefix -> node
}

// buildTrie 由 OID 条目集合构建前缀树。
func buildTrie(entries []model.OidEntry) *oidTrie {
	tr := &oidTrie{root: newNode("", ""), idx: map[string]*oidNode{"": nil}}
	tr.idx[""] = tr.root
	for _, e := range entries {
		oid := strings.TrimPrefix(strings.TrimSpace(e.Oid), ".")
		if oid == "" {
			continue
		}
		segs := strings.Split(oid, ".")
		cur := tr.root
		prefix := ""
		for _, seg := range segs {
			if seg == "" {
				continue
			}
			if prefix == "" {
				prefix = seg
			} else {
				prefix = prefix + "." + seg
			}
			child, ok := cur.children[seg]
			if !ok {
				child = newNode(seg, prefix)
				cur.children[seg] = child
				tr.idx[prefix] = child
			}
			cur = child
		}
		// 同一 OID 多个条目时保留第一个名称
		if cur.name == "" {
			cur.name = e.Name
		}
		if cur.entry == nil {
			cp := e
			cur.entry = &cp
		}
	}
	return tr
}

// listChildren 返回某前缀节点的直接子节点（按数字段升序），转成 UI 树节点。
func (tr *oidTrie) listChildren(prefix string) []tool.TreeNode {
	if tr == nil {
		return nil
	}
	node, ok := tr.idx[prefix]
	if !ok || node == nil {
		return nil
	}
	segs := make([]string, 0, len(node.children))
	for s := range node.children {
		segs = append(segs, s)
	}
	sort.Slice(segs, func(i, j int) bool {
		a, ea := strconv.Atoi(segs[i])
		b, eb := strconv.Atoi(segs[j])
		if ea == nil && eb == nil {
			return a < b
		}
		return segs[i] < segs[j]
	})
	out := make([]tool.TreeNode, 0, len(segs))
	for _, s := range segs {
		ch := node.children[s]
		out = append(out, tool.TreeNode{
			ID:          ch.prefix,
			Label:       ch.seg,
			Detail:      ch.name,
			HasChildren: len(ch.children) > 0,
		})
	}
	return out
}

// ensureTree 确保内存中构建的是指定任务的 OID 树（任务变化时重建）。
func (t *Tool) ensureTree(taskID int64) *oidTrie {
	t.treeMu.Lock()
	defer t.treeMu.Unlock()
	if t.treeTaskID == taskID && t.treeRoot != nil {
		return t.treeRoot
	}
	entries, err := t.st.AllOids(taskID)
	if err != nil {
		t.treeRoot = nil
		t.treeTaskID = taskID
		return nil
	}
	tr := buildTrie(entries)
	t.treeRoot = tr
	t.treeTaskID = taskID
	return tr
}

// invalidateTree 丢弃内存 OID 树缓存（解析写入新条目 / 删除任务后调用，下次访问按最新条目重建）。
func (t *Tool) invalidateTree() {
	t.treeMu.Lock()
	t.treeRoot = nil
	t.treeTaskID = 0
	t.treeMu.Unlock()
}

// treeRoots 返回 OID 树的顶层节点（TreeSpec.Root）。
func (t *Tool) treeRoots() []tool.TreeNode {
	taskID, _ := t.query()
	if taskID == 0 {
		return nil
	}
	tr := t.ensureTree(taskID)
	return tr.listChildren("")
}

// treeChildren 懒加载某节点的子节点（TreeSpec.Children）。
func (t *Tool) treeChildren(id string) []tool.TreeNode {
	tr := t.ensureTree(t.treeTaskID)
	return tr.listChildren(id)
}

// ---------- 只读树视图（供 F 仪器台自定义整页使用；不改通用 Tool SPI） ----------

// OidTree 是某个任务 OID 前缀树的只读句柄：持有构建时的树指针，任务切换 / 重建不影响已取到的句柄。
type OidTree struct {
	tr *oidTrie
}

// OidTreeNode 是前缀树的一个只读节点（一段数字弧）。
type OidTreeNode struct {
	Oid        string // 完整前缀，如 1.3.6.1.2.1
	Seg        string // 本段数字弧
	Name       string // 具体对象名（仅当该前缀本身是 OID 条目时非空）
	DataType   string // 数据类型（有对象时）
	HasEntry   bool   // 该前缀是否本身就是一个 OID 对象（不是中间节点）
	ChildCount int    // 直接子节点数
}

// TreeFor 取指定任务的只读 OID 前缀树句柄。taskID<=0 或该任务没有 OID 时返回空树。
func (t *Tool) TreeFor(taskID int64) *OidTree {
	if taskID <= 0 {
		return &OidTree{}
	}
	return &OidTree{tr: t.ensureTree(taskID)}
}

// Children 返回某前缀的（已按数字段升序排列的）直接子节点；oid 为空串时返回顶层节点。
func (v *OidTree) Children(oid string) []OidTreeNode {
	if v == nil || v.tr == nil || v.tr.root == nil {
		return nil
	}
	var node *oidNode
	if oid == "" {
		node = v.tr.root
	} else {
		node, _ = v.tr.idx[strings.TrimPrefix(strings.TrimSpace(oid), ".")]
	}
	if node == nil {
		return nil
	}
	segs := make([]string, 0, len(node.children))
	for s := range node.children {
		segs = append(segs, s)
	}
	sort.Slice(segs, func(i, j int) bool {
		a, ea := strconv.Atoi(segs[i])
		b, eb := strconv.Atoi(segs[j])
		if ea == nil && eb == nil {
			return a < b
		}
		return segs[i] < segs[j]
	})
	out := make([]OidTreeNode, 0, len(segs))
	for _, s := range segs {
		if ch := node.children[s]; ch != nil {
			out = append(out, nodeView(ch))
		}
	}
	return out
}

func nodeView(n *oidNode) OidTreeNode {
	v := OidTreeNode{Oid: n.prefix, Seg: n.seg, ChildCount: len(n.children)}
	if n.entry != nil {
		v.HasEntry = true
		v.Name = n.entry.Name
		v.DataType = n.entry.DataType
	}
	return v
}

// Node 返回某前缀对应的节点信息。
func (v *OidTree) Node(oid string) (OidTreeNode, bool) {
	if v == nil || v.tr == nil {
		return OidTreeNode{}, false
	}
	n, ok := v.tr.idx[strings.TrimPrefix(strings.TrimSpace(oid), ".")]
	if !ok || n == nil {
		return OidTreeNode{}, false
	}
	return nodeView(n), true
}

// Entry 返回某前缀对应的完整 OID 条目（仅当该前缀本身是一个对象时存在）。
func (v *OidTree) Entry(oid string) (*model.OidEntry, bool) {
	if v == nil || v.tr == nil {
		return nil, false
	}
	n, ok := v.tr.idx[strings.TrimPrefix(strings.TrimSpace(oid), ".")]
	if !ok || n == nil || n.entry == nil {
		return nil, false
	}
	return n.entry, true
}

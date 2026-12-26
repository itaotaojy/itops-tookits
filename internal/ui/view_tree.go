package ui

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"it-ops-tookits/internal/tool"
)

// flatNode 扁平化后的可见树节点（树视图实际渲染的一行）。
type flatNode struct {
	node  tool.TreeNode
	depth int
}

// treeState 树视图的跨帧状态：懒展开（R9）——子节点只在展开时才向 TreeSpec.Children 请求并缓存。
type treeState struct {
	spec *tool.TreeSpec

	roots  []tool.TreeNode
	cache  map[string][]tool.TreeNode
	expand map[string]bool

	flat  []flatNode
	dirty bool

	loadedRoots   bool
	loadedVersion int
	selected      string

	list ui.ListState
}

// toggle 展开/折叠一个节点（展开时懒加载其子节点）。
func (ts *treeState) toggle(id string) {
	ts.expand[id] = !ts.expand[id]
	if ts.expand[id] {
		if _, ok := ts.cache[id]; !ok && ts.spec != nil && ts.spec.Children != nil {
			ts.cache[id] = ts.spec.Children(id)
		}
	}
	ts.dirty = true
}

// rebuildFlat 从根开始按展开状态生成可见行列表（只遍历已展开的分支）。
func (ts *treeState) rebuildFlat() {
	ts.flat = ts.flat[:0]
	var walk func(nodes []tool.TreeNode, depth int)
	walk = func(nodes []tool.TreeNode, depth int) {
		for _, n := range nodes {
			ts.flat = append(ts.flat, flatNode{node: n, depth: depth})
			if n.HasChildren && ts.expand[n.ID] {
				kids, ok := ts.cache[n.ID]
				if !ok && ts.spec != nil && ts.spec.Children != nil {
					kids = ts.spec.Children(n.ID)
					ts.cache[n.ID] = kids
				}
				walk(kids, depth+1)
			}
		}
	}
	walk(ts.roots, 0)
	ts.dirty = false
}

// counter 避免 fmt 未使用告警。
var _ = fmt.Sprintf

// renderTree 渲染树视图（MIB OID 前缀树）。根在数据版本变化时重载；子节点展开时懒加载。
func (a *App) renderTree(c *ui.Context, ts *toolState, v tool.ViewSpec, p appPalette) {
	tr := ts.trees[v.ID]
	spec := v.Tree
	if tr == nil || spec == nil {
		return
	}
	tr.spec = spec
	if !tr.loadedRoots || tr.loadedVersion != a.dataVersion {
		if spec.Root != nil {
			tr.roots = spec.Root()
		} else {
			tr.roots = nil
		}
		tr.cache = map[string][]tool.TreeNode{}
		tr.loadedRoots = true
		tr.loadedVersion = a.dataVersion
		tr.dirty = true
	}
	if tr.dirty {
		tr.rebuildFlat()
	}
	title := spec.Title
	if title == "" {
		title = v.Title
	}
	if title == "" {
		title = "树"
	}

	box := p.card(ui.Column(c.Key("treepane-" + v.ID)).FillWidth().Grow(1).Padding(10).Gap(6).MinHeight(160))
	box.Children(func() {
		ui.Row(c.Key("tree-head-" + v.ID)).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, title).FontSize(13.5).Bold()
			ui.Text(c, fmt.Sprintf("可见 %d 项", len(tr.flat))).FontSize(11.5).TextColor(p.TextMuted)
			ui.Box(c).Grow(1)
			if spec.Selectable && tr.selected != "" {
				ui.Text(c, "已选: "+tr.selected).FontSize(11.5).TextColor(p.TextMuted).SingleLine()
			}
		})
		if len(tr.flat) == 0 {
			ui.Box(c).FillWidth().Padding(20).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				ui.Text(c, "（暂无数据）").FontSize(12.5).TextColor(p.TextFaint)
			})
			return
		}
		ui.List(c.Key("tree-list-"+v.ID), &tr.list, len(tr.flat), func(i int) {
			fn := tr.flat[i]
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Padding(1, 2).Children(func() {
				if fn.depth > 0 {
					ui.Box(c).Width(float32(fn.depth) * 16)
				}
				if fn.node.HasChildren {
					glyph := "▸"
					if tr.expand[fn.node.ID] {
						glyph = "▾"
					}
					if ui.Button(c.Key("tg-"+fn.node.ID), glyph).Clicked() {
						tr.toggle(fn.node.ID)
					}
				} else {
					ui.Box(c).Width(26)
				}
				lbl := ui.Button(c.Key("lb-"+fn.node.ID), fn.node.Label).FontSize(12.5)
				if tr.selected == fn.node.ID {
					lbl.Background(p.AccentSoft)
				}
				if lbl.Clicked() {
					tr.selected = fn.node.ID
					if spec.Selectable && spec.OnSelect != nil {
						spec.OnSelect(fn.node.ID)
					}
					if fn.node.HasChildren {
						tr.toggle(fn.node.ID)
					}
				}
				if fn.node.Detail != "" {
					ui.Text(c, fn.node.Detail).FontSize(11.5).TextColor(p.TextMuted).SingleLine()
				}
			})
		}).Grow(1)
	})
}

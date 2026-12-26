package ui

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"it-ops-tookits/internal/tool"
)

// tableState 表格视图的跨帧状态（R4：必须是 toolState 的字段，不能是 view 局部变量）。
type tableState struct {
	page   int
	size   int
	filter string
	total  int

	// 推送式数据（spec.Source == nil 时由 KindTable 事件写入）
	rows [][]string
	cols []tool.Column

	// 数据源驱动：loaded 标记当前页是否已加载；loadedVersion/loadedPage 用于判断是否需要重载
	loaded        bool
	loadedVersion int
	loadedPage    int
	loadedFilter  string
	errMsg        string // 数据源加载失败时的错误文本（就地显示在空态里，不弹浮层提示）

	list     ui.ListState
	selected int // -1 = 未选中
}

// setPushed 应用推送式表格数据（事件到达时在主线程调用）。
func (tb *tableState) setPushed(columns []string, rows [][]string) {
	if len(columns) > 0 {
		tb.cols = tb.cols[:0]
		for _, c := range columns {
			tb.cols = append(tb.cols, tool.Column{Title: c})
		}
	}
	tb.rows = rows
	tb.total = len(rows)
}

// renderTable 渲染表格视图：筛选框 + 表头 + 虚拟化行列表 + 分页条。
// 数据源驱动（TableSpec.Source）按需加载；推送式数据由 Sink.Table 事件写入。
func (a *App) renderTable(c *ui.Context, ts *toolState, v tool.ViewSpec, p appPalette) {
	tb := ts.tables[v.ID]
	spec := v.Table
	if tb == nil || spec == nil {
		return
	}
	// 数据源驱动：首次/刷新令牌变化/翻页/筛选变化时重载
	if spec.Source != nil && (!tb.loaded || tb.loadedVersion != a.dataVersion || tb.loadedPage != tb.page || tb.loadedFilter != tb.filter) {
		rows, total, err := spec.Source(tb.page, tb.filter)
		if err != nil {
			tb.errMsg = "查询失败: " + err.Error()
			rows, total = nil, 0
		} else {
			tb.errMsg = ""
		}
		// 页码越界兜底：回退到最后一页重查
		if total > 0 && len(rows) == 0 && tb.page > 1 {
			if last := (total + tb.size - 1) / tb.size; last < tb.page {
				tb.page = last
			}
		}
		tb.rows = rows
		tb.total = total
		tb.loaded = true
		tb.loadedVersion = a.dataVersion
		tb.loadedPage = tb.page
		tb.loadedFilter = tb.filter
	}
	cols := spec.Columns
	if len(cols) == 0 {
		cols = tb.cols
	}

	pages := 1
	if tb.total > 0 && tb.size > 0 {
		pages = (tb.total + tb.size - 1) / tb.size
	}

	box := p.card(ui.Column(c.Key("table-" + v.ID)).FillWidth().Grow(1).Padding(10).Gap(6).MinHeight(180))
	box.Children(func() {
		// 标题 + 工具条
		ui.Row(c.Key("tbl-head")).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			if v.Title != "" {
				ui.Text(c, v.Title).FontSize(13.5).Bold()
			}
			ui.Text(c, fmt.Sprintf("共 %d 条", tb.total)).FontSize(11.5).TextColor(p.TextMuted)
			ui.Box(c).Grow(1)
			if spec.Source != nil {
				f := tb.filter
				ui.TextInput(c.Key("tbl-filter-"+v.ID), &f).Placeholder("筛选…").Width(200)
				if f != tb.filter {
					tb.filter = f
					tb.page = 1
					tb.loaded = false
				}
			}
		})
		// 表头
		if len(cols) > 0 {
			ui.Row(c.Key("tbl-cols")).FillWidth().AlignItems(ui.Center).Gap(10).Padding(4, 10).Radius(6).
				Background(p.SurfaceAlt).Children(func() {
				for _, col := range cols {
					t := ui.Text(c, col.Title).FontSize(11.5).FontWeight(600).TextColor(p.TextMuted).SingleLine()
					if col.Width > 0 {
						t.Width(col.Width)
					} else {
						t.Grow(1)
					}
				}
			})
		}
		// 行
		if len(tb.rows) == 0 {
			empty := spec.Empty
			emptyCol := p.TextFaint
			if tb.errMsg != "" {
				empty, emptyCol = tb.errMsg, p.DangerText
			} else if empty == "" {
				empty = "（暂无数据）"
			}
			ui.Box(c.Key("tbl-empty")).FillWidth().Padding(20).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				ui.Text(c, empty).FontSize(12.5).TextColor(emptyCol)
			})
		} else {
			ui.List(c.Key("tbl-list-"+v.ID), &tb.list, len(tb.rows), func(i int) {
				row := tb.rows[i]
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Padding(4, 10).Children(func() {
					for j := range cols {
						cell := ""
						if j < len(row) {
							cell = row[j]
						}
						t := ui.Text(c, cell).FontSize(12.5).SingleLine()
						if cols[j].Width > 0 {
							t.Width(cols[j].Width)
						} else {
							t.Grow(1)
						}
					}
				})
			}).Grow(1)
		}
		// 分页条（仅数据源驱动）
		if spec.Source != nil {
			ui.Row(c.Key("tbl-pager")).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Box(c).Grow(1)
				if appBtn(c, p, "tbl-prev-"+v.ID, "上一页", btnOpts{kind: btnSecondary, small: true, icon: iconArrowLeft, disabled: tb.page <= 1}).Clicked() && tb.page > 1 {
					tb.page--
				}
				ui.Text(c, fmt.Sprintf("第 %d / %d 页", tb.page, pages)).FontSize(12).TextColor(p.TextMuted)
				if appBtn(c, p, "tbl-next-"+v.ID, "下一页", btnOpts{kind: btnSecondary, small: true, icon: iconChevron, disabled: tb.page >= pages}).Clicked() && tb.page < pages {
					tb.page++
				}
			})
		}
	})
}

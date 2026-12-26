package ui

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"

	"it-ops-tookits/internal/tool"
)

// ---------- 状态徽章 / 头像（参考 Deploy Toolkit 列表视觉） ----------

// statusStyle 状态 → (文案, 前景色, 底色, 是否带圆点)。
func statusStyle(p appPalette, status string) (label string, fg, bg ui.Color, dot bool) {
	switch status {
	case "running":
		return "运行中", p.AccentTextSoft, p.AccentSoft, true
	case "success", "done":
		return "成功", p.Success, p.SuccessSoft, true
	case "failed", "fail":
		return "失败", p.Danger, p.DangerSoft, true
	case "stopped":
		return "已停止", p.TextMuted, p.NeutralSoft, false
	default:
		return "未运行", p.TextMuted, p.NeutralSoft, false
	}
}

// statusBadge 柔和状态胶囊：圆点 + 文字；失败态带柔和红底。
func statusBadge(c *ui.Context, p appPalette, key any, status, override string) ui.Element {
	label, fg, bg, dot := statusStyle(p, status)
	if override != "" {
		label = override
	}
	isFail := status == "failed" || status == "fail"
	r := ui.Row(c.Key(key)).Gap(6).AlignItems(ui.Center).Shrink(0)
	if isFail {
		r.Padding(2, 8).Radius(999).Background(bg)
	}
	r.Children(func() {
		if dot {
			ui.Box(c).Size(6, 6).Radius(3).Background(fg)
		}
		ui.Text(c, label).FontSize(12).FontWeight(600).TextColor(fg).SingleLine()
	})
	return r
}

// tileLetter 首字母圆角头像块。
func tileLetter(c *ui.Context, p appPalette, key any, letter string, fg, bg ui.Color) ui.Element {
	b := ui.Box(c.Key(key)).Size(38, 38).Radius(10).Background(bg).AlignItems(ui.Center).Justify(ui.Center).Shrink(0)
	b.Children(func() {
		ui.Text(c, letter).FontSize(15).Bold().TextColor(fg).SingleLine()
	})
	return b
}

// firstLetter 取名称首个字符（大写）。
func firstLetter(name string) string {
	for _, r := range strings.TrimSpace(name) {
		return string(unicode.ToUpper(r))
	}
	return "?"
}

// ---------- 列表态 ----------

// renderProfiles 渲染配置档 / 批次卡片列表：工具条（搜索 + 新建）+ 卡片行。
func (a *App) renderProfiles(c *ui.Context, t tool.Tool, ts *toolState, v *tool.ViewSpec, p appPalette) {
	spec := v.Profiles
	if spec == nil {
		return
	}

	// 数据源驱动：首次 / 刷新令牌变化 / 搜索词变化时重载（规约 R9）。
	if !ts.listLoaded || ts.listVersion != a.dataVersion {
		entries, err := spec.Source(ts.listFilter)
		if err != nil {
			// 不弹浮层提示：把错误留在列表空态里就地显示（见下方 empty 文本）。
			ts.listErr = "列表加载失败: " + err.Error()
			entries = nil
		} else {
			ts.listErr = ""
		}
		ts.listEntries = entries
		ts.listLoaded = true
		ts.listVersion = a.dataVersion
	}

	ui.Column(c.Key("profiles-" + v.ID)).Grow(1).FillWidth().Gap(12).Children(func() {
		// 工具条：标题计数 + 搜索 + 新建
		ui.Row(c.Key("prof-toolbar-" + v.ID)).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
			ui.Text(c, fmt.Sprintf("共 %d 条", len(ts.listEntries))).FontSize(12).TextColor(p.TextMuted)
			ui.Box(c).Grow(1)
			f := ts.listFilter
			ui.TextInput(c.Key("prof-search-"+v.ID), &f).Placeholder("搜索名称 / 摘要…").Width(190).Padding(6, 10).Radius(8)
			if f != ts.listFilter {
				ts.listFilter = f
				ts.listLoaded = false
			}
			if spec.NewLabel != "" {
				if appBtn(c, p, "prof-new-"+v.ID, spec.NewLabel, btnOpts{kind: btnPrimary, icon: iconPlus}).Clicked() {
					a.newDetail(ts, t)
				}
			}
		})

		// 空态
		if len(ts.listEntries) == 0 {
			empty := spec.Empty
			emptyCol := p.TextFaint
			if ts.listErr != "" {
				empty, emptyCol = ts.listErr, p.DangerText
			} else if empty == "" {
				empty = "（暂无数据）"
			}
			ui.Box(c.Key("prof-empty-"+v.ID)).Grow(1).FillWidth().Center().Padding(36).
				Background(p.Surface).Border(1, p.Border).Radius(12).BorderStyle(ui.BorderDashed).Children(func() {
				ui.Text(c, empty).FontSize(12.5).TextColor(emptyCol)
			})
			return
		}

		// 表头（与行内列对齐）
		ui.Row(c.Key("prof-head-"+v.ID)).FillWidth().Padding(6, 16).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(38, 38)
			ui.Text(c, "名称 / 摘要").FontSize(11.5).FontWeight(600).TextColor(p.TextMuted).Grow(1)
			ui.Row(c).Width(92).Justify(ui.Center).Children(func() {
				ui.Text(c, "状态").FontSize(11.5).FontWeight(600).TextColor(p.TextMuted)
			})
			ui.Row(c).Gap(6).Justify(ui.End).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "操作").FontSize(11.5).FontWeight(600).TextColor(p.TextMuted)
			})
		})

		// 卡片行列表（虚拟化）
		ui.List(c.Key("prof-list-"+v.ID), &ts.listList, len(ts.listEntries), func(i int) {
			entry := ts.listEntries[i]
			a.renderProfileRow(c, t, ts, v, spec, entry, p)
		}).Grow(1).FillWidth()
	})
}

// renderProfileRow 渲染一条配置档 / 批次卡片行。
func (a *App) renderProfileRow(c *ui.Context, t tool.Tool, ts *toolState, v *tool.ViewSpec, spec *tool.ProfilesSpec, entry tool.ProfileEntry, p appPalette) {
	_, fg, bg, _ := statusStyle(p, entry.Status)
	row := p.cardInteractive(ui.Row(c.Key("prof-row-"+entry.ID))).Padding(12, 16).Gap(12).AlignItems(ui.Center)
	row.Children(func() {
		tileLetter(c, p, "prof-tile-"+entry.ID, firstLetter(entry.Title), fg, bg)

		// 信息区：标题（点击进入详情）+ 摘要 + Meta 标签
		ui.Column(c.Key("prof-info-" + entry.ID)).Grow(1).Gap(4).Children(func() {
			nameBtn := ui.ButtonBase(c.Key("prof-name-"+entry.ID)).Padding(0, 2).Background(ui.Transparent).
				Border(0, ui.Transparent).AlignItems(ui.Start).Justify(ui.Start).Grow(1)
			if nameBtn.Hovered() {
				nameBtn.TextColor(p.AccentTextSoft)
			}
			nameBtn.Children(func() {
				ui.Text(c, entry.Title).FontSize(14).Bold().SingleLine().Grow(1)
			})
			if nameBtn.Clicked() {
				a.noteProfileOpened(t, entry)
				a.openDetail(ts, t, entry.ID)
			}
			if entry.Sub != "" {
				ui.Text(c, entry.Sub).FontSize(12).TextColor(p.TextMuted).SingleLine()
			}
			if len(entry.Meta) > 0 {
				ui.Row(c.Key("prof-meta-" + entry.ID)).Gap(6).AlignItems(ui.Center).Children(func() {
					for _, m := range entry.Meta {
						m := m
						ui.Row(c).Padding(2, 8).Radius(999).Background(p.NeutralSoft).AlignItems(ui.Center).Shrink(0).Children(func() {
							ui.Text(c, m).FontSize(11).TextColor(p.TextMuted).SingleLine()
						})
					}
				})
			}
		})

		// 状态列（固定宽度对齐）
		ui.Row(c.Key("prof-status-" + entry.ID)).Width(92).Justify(ui.Center).Children(func() {
			statusBadge(c, p, "prof-badge-"+entry.ID, entry.Status, entry.StatusLabel)
		})

		// 操作区
		ui.Row(c.Key("prof-actions-" + entry.ID)).Gap(6).Justify(ui.End).AlignItems(ui.Center).Children(func() {
			actions := t.Actions()
			for _, act := range spec.Actions {
				act := act
				target := findAction(actions, act.ActionID)
				if target == nil {
					continue
				}
				running := ts.running[act.ActionID] != nil
				var btn ui.Element
				if act.Primary {
					btn = ui.PrimaryButton(c.Key("prof-"+act.ActionID+"-"+entry.ID), act.Label)
				} else {
					btn = ui.Button(c.Key("prof-"+act.ActionID+"-"+entry.ID), act.Label)
				}
				if act.Danger {
					btn.TextColor(p.Danger)
				}
				// 行内动作完成后该按钮短暂高亮（成功绿 / 失败红），代替原先的底部浮动提示。
				if ok, active := a.actFlash(ts.id, act.ActionID, entry.ID); active {
					flashBtnColors(btn, p, act.Primary, ok)
				}
				btn.Disabled(running)
				if btn.Clicked() {
					a.runProfileAction(ts, t, target, entry.ID, act.LoadEntry)
				}
			}
			// 详情入口
			if appBtn(c, p, "prof-detail-"+entry.ID, "详情", btnOpts{kind: btnSecondary, small: true, icon: iconEye}).Clicked() {
				a.noteProfileOpened(t, entry)
				a.openDetail(ts, t, entry.ID)
			}
		})
	})
}

// runProfileAction 执行行内动作：可选先按行加载参数，再以表单当前值合并后启动后台动作。
func (a *App) runProfileAction(ts *toolState, t tool.Tool, act *tool.Action, entryID string, loadEntry bool) {
	params := map[string]any{}
	// 合并当前表单值
	for _, fs := range ts.forms {
		for k, val := range fs.params() {
			params[k] = val
		}
	}
	// 行标识注入（删除/查询等动作可按行定位）
	params["_entry_id"] = entryID

	if loadEntry {
		if loader, ok := t.(tool.ProfileLoader); ok {
			entryParams, err := loader.LoadEntry(entryID)
			if err != nil {
				// 加载行内配置失败：不弹浮层提示，只把刚点击的行内按钮闪红。
				a.flashBtn(actFlashKey(ts.id, act.ID, entryID), false)
				return
			}
			for k, val := range entryParams {
				params[k] = val
			}
			a.applyParamsToForms(ts, t, entryParams)
		}
	}
	ts.pendingRow = entryID // 让 startAction 记下发起行，动作完成后只高亮这一行的按钮
	a.startAction(ts, t, act, params)
}

// openDetail 进入详情态：按行加载并回填表单（可选接口），记录当前条目 ID。
func (a *App) openDetail(ts *toolState, t tool.Tool, id string) {
	var entryParams map[string]any
	if loader, ok := t.(tool.ProfileLoader); ok {
		if p, err := loader.LoadEntry(id); err == nil {
			entryParams = p
			a.applyParamsToForms(ts, t, p)
		}
	}
	ts.mode = "detail"
	ts.detailID = id
	// Syslog 发送仪器台：从配置档进入 → 同步发送语义（保存的 raw / regen）、记为已保存基线（不亮 dirty）、
	// 记住当前配置档名（之后改名保存 = 重命名原配置档），并让解析 / 预览缓存失效。
	if ts.send != nil && t.Descriptor().ID == sendToolID {
		st := ts.send
		mode := sendModeRegen
		if v, ok := entryParams["send_mode"].(string); ok && (v == sendModeRaw || v == sendModeRegen) {
			mode = v
		}
		st.mode = mode
		if fs := ts.forms["send-form"]; fs != nil {
			fs.text["send_mode"] = mode
			st.sendMarkClean(fs, id)
		}
		st.payloadSig = ""
		st.parsedSig = "\x00force"
		st.tuneOpen = false
	}
	// Syslog 接收仪器台：从配置档进入 → 该配置档即已保存基线（不亮 dirty），之后改名保存 = 重命名原配置档。
	if ts.recv != nil && t.Descriptor().ID == recvToolID {
		if fs := ts.forms["recv-form"]; fs != nil {
			ts.recv.bindProfile(id, fs)
		}
	}
}

// newDetail 进入新建态：表单回填默认值，清空条目标识。
func (a *App) newDetail(ts *toolState, t tool.Tool) {
	a.resetFormsToDefaults(ts, t)
	ts.mode = "detail"
	ts.detailID = ""
	// Syslog 发送仪器台：新建配置默认回到「原样字节」语义，并让解析 / 预览缓存失效。
	if ts.send != nil && t.Descriptor().ID == sendToolID {
		ts.send.mode = sendModeRaw
		ts.send.payloadSig = ""
		ts.send.parsedSig = "\x00force"
		ts.send.tuneOpen = false
		// 新建 = 以默认值为基线、尚未关联任何配置档（干净态，不亮「保存配置档」）。
		ts.send.sendMarkClean(ts.forms["send-form"], "")
	}
	// Syslog 接收仪器台：新建配置以默认值为基线、尚未关联任何配置档（显示「未保存」）。
	if ts.recv != nil && t.Descriptor().ID == recvToolID {
		if fs := ts.forms["recv-form"]; fs != nil {
			ts.recv.bindProfile("", fs)
		}
	}
}

// ---------- 详情态 ----------

// renderDetailBody 详情态主体：返回条 + 标题 + 页内其余视图（表单/表格/树/日志）。
// 表单可能很长，外层用 Scroll 包裹，保证底部动作按钮（保存/启动等）可滚动到。
func (a *App) renderDetailBody(c *ui.Context, t tool.Tool, ts *toolState, page tool.Page, d tool.Descriptor, p appPalette) {
	title := "新建配置"
	if ts.detailID != "" {
		title = "编辑：" + ts.detailID
	}
	ui.Scroll(c.Key("detail-scroll-" + page.ID)).Grow(1).FillWidth().Children(func() {
		ui.Column(c.Key("detail-body-" + page.ID)).FillWidth().Gap(12).Children(func() {
			// 返回条
			ui.Row(c.Key("detail-head-" + page.ID)).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
				back := ui.ButtonBase(c.Key("detail-back-"+page.ID)).Padding(6, 12).Radius(8).Gap(6).AlignItems(ui.Center)
				back.Background(p.ControlHover).TextColor(p.TextMuted)
				if back.Hovered() {
					back.Background(p.ControlPressed).TextColor(p.Text)
				}
				back.Children(func() {
					ui.Icon(c, iconArrowLeft).FontSize(13).Shrink(0)
					ui.Text(c, "返回列表").FontSize(13).SingleLine()
				})
				if back.Clicked() {
					ts.mode = "list"
					ts.detailID = ""
				}
				ui.Text(c, title).FontSize(17).Bold().SingleLine()
				ui.Box(c).Grow(1)
				if ts.status != "" {
					ui.Box(c).Padding(3, 10).Radius(999).Background(p.SurfaceAlt).Border(1, p.Border).Children(func() {
						ui.Text(c, ts.status).FontSize(11.5).TextColor(p.TextMuted).SingleLine()
					})
				}
			})

			// 页内其余视图（排除 profiles 列表本身）
			hasTable := false
			for _, v := range page.Views {
				if v.Kind == tool.ViewTable || v.Kind == tool.ViewTree {
					hasTable = true
				}
			}
			for i := range page.Views {
				v := page.Views[i]
				switch v.Kind {
				case tool.ViewForm:
					a.renderForm(c, t, ts, v, d, p)
				case tool.ViewTable:
					a.renderTable(c, ts, v, p)
				case tool.ViewLog:
					h := float32(0)
					if hasTable {
						h = 170
					}
					a.renderLog(c, ts, v, p, h)
				case tool.ViewTree:
					a.renderTree(c, ts, v, p)
				}
			}
		})
	})
}

// ---------- 表单回填辅助 ----------

// applyParamsToForms 把参数写回工具各表单状态（详情回填）。
func (a *App) applyParamsToForms(ts *toolState, t tool.Tool, params map[string]any) {
	if len(params) == 0 {
		return
	}
	d := t.Descriptor()
	for _, pg := range d.Pages {
		for _, v := range pg.Views {
			if v.Kind != tool.ViewForm || v.Form == nil {
				continue
			}
			fs := ts.forms[v.ID]
			if fs == nil {
				continue
			}
			for _, f := range v.Form.Fields {
				val, ok := params[f.Key]
				if !ok {
					continue
				}
				if f.Kind == "bool" {
					fs.flag[f.Key] = anyToBool(val)
				} else {
					fs.text[f.Key] = anyToString(val)
				}
			}
		}
	}
}

// resetFormsToDefaults 把表单恢复为字段默认值（新建态）。
func (a *App) resetFormsToDefaults(ts *toolState, t tool.Tool) {
	d := t.Descriptor()
	for _, pg := range d.Pages {
		for _, v := range pg.Views {
			if v.Kind != tool.ViewForm || v.Form == nil {
				continue
			}
			fs := ts.forms[v.ID]
			if fs == nil {
				continue
			}
			for _, f := range v.Form.Fields {
				if f.Kind == "bool" {
					fs.flag[f.Key] = f.Default == "true" || f.Default == "1"
				} else {
					fs.text[f.Key] = f.Default
				}
			}
		}
	}
}

func anyToString(v any) string {
	switch n := v.(type) {
	case nil:
		return ""
	case string:
		return n
	case bool:
		if n {
			return "true"
		}
		return "false"
	default:
		return fmt.Sprint(v)
	}
}

func anyToBool(v any) bool {
	switch n := v.(type) {
	case nil:
		return false
	case bool:
		return n
	case string:
		return n == "true" || n == "1"
	default:
		return false
	}
}

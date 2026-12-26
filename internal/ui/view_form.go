package ui

import (
	"github.com/egoist/mygo/ui"

	"it-ops-tookits/internal/tool"
)

// renderForm 渲染表单视图：Schema 驱动的字段 + 底部动作按钮。
// 按钮点击时以当前表单值作为参数启动对应 Action（后台 goroutine）。
func (a *App) renderForm(c *ui.Context, t tool.Tool, ts *toolState, v tool.ViewSpec, d tool.Descriptor, p appPalette) {
	fs := ts.forms[v.ID]
	if fs == nil || v.Form == nil {
		return
	}
	f := v.Form
	actions := t.Actions()
	box := p.card(ui.Column(c.Key("form-" + v.ID)).FillWidth().Padding(14).Gap(10))
	box.Children(func() {
		if v.Title != "" {
			ui.Text(c, v.Title).FontSize(14).Bold()
		}
		if f.Note != "" {
			ui.Text(c, f.Note).FontSize(12).TextColor(p.TextMuted).Wrap()
		}
		// 字段区（分组 / 同行布局 / 高级折叠）
		a.renderFormLayout(c, fs, f, p)

		// 字段内联动作按钮的点击：此时本帧所有字段值已回写 fs，可安全收集参数启动动作。
		if fs.pendingAction != "" {
			actID := fs.pendingAction
			fs.pendingAction = ""
			if act := findAction(actions, actID); act != nil && ts.running[actID] == nil {
				a.startAction(ts, t, act, fs.params())
			}
		}
		// 动作按钮
		if len(f.Buttons) > 0 {
			ui.Row(c.Key("form-btns-" + v.ID)).Gap(8).AlignItems(ui.Center).Children(func() {
				for _, b := range f.Buttons {
					b := b
					act := findAction(actions, b.ActionID)
					if act == nil {
						continue
					}
					running := ts.running[b.ActionID] != nil
					var btn ui.Element
					if b.Primary {
						btn = ui.PrimaryButton(c.Key("act-"+b.ActionID), b.Label)
					} else {
						btn = ui.Button(c.Key("act-"+b.ActionID), b.Label)
					}
					if b.Danger && !b.Primary {
						btn.TextColor(p.Danger)
					}
					// 动作完成后该按钮短暂高亮（成功绿 / 失败红），代替原先的底部浮动提示。
					if ok, active := a.actFlash(ts.id, b.ActionID, ""); active {
						flashBtnColors(btn, p, b.Primary, ok)
					}
					btn.Disabled(running)
					if btn.Clicked() {
						params := fs.params()
						a.startAction(ts, t, act, params)
					}
				}
			})
		}
	})
}

// renderFormLayout 按布局元数据渲染字段：普通字段按 Section 分段、相同 Row 并排，
// Advanced 字段统一收入底部折叠区。未使用任何布局元数据时退化为逐字段整行。
func (a *App) renderFormLayout(c *ui.Context, fs *formState, f *tool.FormSpec, p appPalette) {
	var normal, advanced []tool.Field
	for _, fld := range f.Fields {
		if !a.fieldVisible(fs, fld) {
			continue
		}
		if fld.Advanced {
			advanced = append(advanced, fld)
		} else {
			normal = append(normal, fld)
		}
	}

	a.renderSectionedFields(c, fs, normal, p)

	if len(advanced) > 0 {
		title := f.AdvancedTitle
		if title == "" {
			title = "高级设置"
		}
		key := "__advanced__"
		open := fs.collapse[key]
		ui.Box(c.Key("adv-wrap")).FillWidth().Children(func() {
			ui.Collapsible(c.Key("adv-collapse"), title, &open, func() {
				ui.Column(c.Key("adv-body")).FillWidth().Gap(10).Padding(2, 0, 0, 0).Children(func() {
					a.renderSectionedFields(c, fs, advanced, p)
				})
			})
		})
		fs.collapse[key] = open
	}
}

// fieldVisible 按 Field.Visible 声明判断字段当前是否应显示（多依赖 AND）。
func (a *App) fieldVisible(fs *formState, fld tool.Field) bool {
	for dep, allowed := range fld.Visible {
		cur := "false"
		if v, isText := fs.text[dep]; isText {
			cur = v
		} else if fs.flag[dep] {
			cur = "true"
		}
		matched := false
		for _, x := range allowed {
			if x == cur {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

// renderSectionedFields 渲染字段序列：Section 变化时插入分隔标题，相同 Row 的连续字段并排。
func (a *App) renderSectionedFields(c *ui.Context, fs *formState, fields []tool.Field, p appPalette) {
	section := ""
	first := true
	for i := 0; i < len(fields); {
		fld := fields[i]
		if fld.Section != "" && fld.Section != section {
			section = fld.Section
			if !first {
				ui.Divider(c.Key("div-" + section))
			}
			ui.Text(c.Key("sec-"+section), section).FontSize(12.5).Bold().TextColor(p.TextSecondary)
		}
		first = false

		// 相同 Row 的连续字段聚合为一行。
		if fld.Row != "" {
			j := i + 1
			for j < len(fields) && fields[j].Row == fld.Row {
				j++
			}
			group := fields[i:j]
			ui.Row(c.Key("row-" + fld.Row)).FillWidth().Gap(10).AlignItems(ui.Start).Children(func() {
				for _, g := range group {
					g := g
					if g.Width > 0 {
						ui.Column(c.Key("wrap-" + g.Key)).Width(g.Width).Children(func() {
							a.renderField(c, fs, g, p)
						})
					} else {
						ui.Column(c.Key("wrap-" + g.Key)).Grow(1).Children(func() {
							a.renderField(c, fs, g, p)
						})
					}
				}
			})
			i = j
			continue
		}

		a.renderField(c, fs, fld, p)
		i++
	}
}

// renderField 渲染单个字段：text/int/textarea/password → TextInput/TextArea；bool → Switch；enum → Select。
func (a *App) renderField(c *ui.Context, fs *formState, fld tool.Field, p appPalette) {
	ui.Column(c.Key("fld-" + fld.Key)).FillWidth().Gap(3).Children(func() {
		ui.Text(c, fld.Label).FontSize(12).TextColor(p.TextMuted)
		if fld.Kind == "textarea" && len(fld.Presets) > 0 {
			a.renderTemplatePresets(c, fs, fld, p)
		}
		switch fld.Kind {
		case "bool":
			v := fs.flag[fld.Key]
			sw := ui.Switch(c.Key("in-"+fld.Key), &v)
			_ = sw
			if v != fs.flag[fld.Key] {
				fs.flag[fld.Key] = v
			}
		case "enum":
			opts := fld.Options
			if fld.OptionsFn != nil {
				opts = fld.OptionsFn()
			}
			if len(opts) == 0 {
				opts = []string{""}
			}
			orig := fs.text[fld.Key]
			val := orig
			// 当前值不在选项里时回退到第一个选项（Select 要求值属于选项集合）
			found := false
			for _, o := range opts {
				if o == val {
					found = true
					break
				}
			}
			if !found {
				val = opts[0]
			}
			ui.Select(c.Key("in-"+fld.Key), &val, opts).FillWidth()
			if val != orig {
				fs.text[fld.Key] = val
			}
		case "textarea":
			orig := fs.text[fld.Key]
			val := orig
			ta := ui.TextArea(c.Key("in-"+fld.Key), &val).FillWidth().Placeholder(fld.Placeholder)
			if fld.Height > 0 {
				ta.Height(float32(fld.Height))
			} else {
				ta.Height(96)
			}
			if val != orig {
				fs.text[fld.Key] = val
			}
		default: // text | int | password
			orig := fs.text[fld.Key]
			val := orig
			ui.TextInput(c.Key("in-"+fld.Key), &val).Placeholder(fld.Placeholder).FillWidth()
			if val != orig {
				fs.text[fld.Key] = val
			}
		}
		if fld.Hint != "" {
			ui.Text(c, fld.Hint).FontSize(11).TextColor(p.TextFaint).Wrap()
		}
		// 字段内联动作按钮：紧贴输入框，点击后记下动作，由 renderForm 在本帧末尾启动。
		if len(fld.InlineActions) > 0 {
			ui.Row(c.Key("fld-acts-" + fld.Key)).Gap(8).AlignItems(ui.Center).Children(func() {
				for _, ia := range fld.InlineActions {
					ia := ia
					var btn ui.Element
					if ia.Primary {
						btn = ui.PrimaryButton(c.Key("fld-act-"+fld.Key+"-"+ia.ActionID), ia.Label)
					} else {
						btn = ui.Button(c.Key("fld-act-"+fld.Key+"-"+ia.ActionID), ia.Label)
					}
					if ok, active := a.actFlash(fs.toolID, ia.ActionID, ""); active {
						flashBtnColors(btn, p, ia.Primary, ok)
					}
					if btn.Clicked() {
						fs.pendingAction = ia.ActionID
					}
				}
			})
		}
		if fld.Kind == "textarea" && (len(fld.VarGroups) > 0 || len(fld.Samples) > 0 || fld.Help != "") {
			a.renderTemplateHelpers(c, fs, fld, p)
		}
	})
}

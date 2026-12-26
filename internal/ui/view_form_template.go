package ui

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"it-ops-tookits/internal/tool"
)

// 本文件为「消息模板」类多行字段提供低门槛编辑辅助：
// 场景示例一键插入、变量点选追加、示例数据预览、可折叠语法帮助。
// 全部为纯前端交互，最终写回的仍是后端约定的模板字符串（每行 pattern|severity|weight）。

var tplVarRe = regexp.MustCompile(`\{(\w+)\}`)

// appendToTextField 把内容追加到文本字段：newline=true 时另起一行（场景模板），
// 否则在当前行内补空格后追加（变量 chip）。
func appendToTextField(fs *formState, key, add string, newline bool) {
	cur := fs.text[key]
	add = strings.TrimSpace(add)
	if add == "" {
		return
	}
	switch {
	case strings.TrimSpace(cur) == "":
		cur = add
	case newline:
		if !strings.HasSuffix(cur, "\n") {
			cur += "\n"
		}
		cur += add
	default:
		if !strings.HasSuffix(cur, " ") && !strings.HasSuffix(cur, "\n") {
			cur += " "
		}
		cur += add
	}
	fs.text[key] = cur
}

// renderTemplatePresets 渲染「插入常用场景」下拉：选中后把示例追加到模板末尾并复位下拉。
func (a *App) renderTemplatePresets(c *ui.Context, fs *formState, fld tool.Field, p appPalette) {
	const placeholder = "插入常用场景示例…"
	labels := make([]string, 0, len(fld.Presets)+1)
	labels = append(labels, placeholder)
	for _, pr := range fld.Presets {
		labels = append(labels, pr.Label)
	}

	sel := fs.preset[fld.Key]
	if sel == "" {
		sel = placeholder
	}
	found := false
	for _, o := range labels {
		if o == sel {
			found = true
			break
		}
	}
	if !found {
		sel = placeholder
	}

	ui.Select(c.Key("preset-"+fld.Key), &sel, labels).FillWidth()

	if sel != placeholder {
		for _, pr := range fld.Presets {
			if pr.Label == sel {
				appendToTextField(fs, fld.Key, pr.Value, true)
				break
			}
		}
		sel = placeholder
	}
	fs.preset[fld.Key] = sel
}

// renderTemplateHelpers 渲染变量点选、效果预览与语法帮助。
func (a *App) renderTemplateHelpers(c *ui.Context, fs *formState, fld tool.Field, p appPalette) {
	ui.Column(c.Key("tpl-helpers-" + fld.Key)).FillWidth().Gap(6).Children(func() {
		// 变量分组 chips
		for gi, g := range fld.VarGroups {
			g := g
			if len(g.Tokens) == 0 {
				continue
			}
			ui.Column(c.Key("vargroup-" + fld.Key + "-" + g.Label)).FillWidth().Gap(3).Children(func() {
				if g.Label != "" {
					ui.Text(c, g.Label).FontSize(10.5).TextColor(p.TextFaint)
				}
				ui.Row(c.Key("tokens-" + fld.Key + "-" + strconv.Itoa(gi))).Gap(6).AlignItems(ui.Center).Children(func() {
					for _, tok := range g.Tokens {
						tok := tok
						chip := ui.ButtonBase(c.Key("chip-"+fld.Key+"-"+tok)).
							Padding(2, 8).Radius(7).Background(p.Control).Shrink(0)
						if chip.Hovered() {
							chip.Background(p.AccentSoft)
						}
						if sample, ok := fld.Samples[strings.Trim(tok, "{}")]; ok && sample != "" {
							chip.Tooltip("示例：" + sample)
						}
						chip.Children(func() {
							ui.Text(c, tok).FontSize(11).TextColor(p.AccentTextSoft).SingleLine()
						})
						if chip.Clicked() {
							appendToTextField(fs, fld.Key, tok, false)
						}
					}
				})
			})
		}

		// 消息正文预览（取第一条模板，去掉行尾 severity/weight，用示例值替换变量）
		if len(fld.Samples) > 0 {
			preview := samplePreview(fs.text[fld.Key], fld.Samples)
			box := p.inset(ui.Column(c.Key("tpl-preview-"+fld.Key))).FillWidth().Padding(8, 10).Gap(3)
			box.Children(func() {
				ui.Text(c, "预览（示例数据）").FontSize(10.5).TextColor(p.TextFaint)
				if preview == "" {
					ui.Text(c, "填写消息后，这里会显示变量替换后的效果。").FontSize(11.5).TextColor(p.TextFaint).Wrap()
				} else {
					ui.Text(c, preview).FontSize(11.5).TextColor(p.TextSecondary).Wrap()
				}
			})
		}

		// 可折叠写法帮助
		if fld.Help != "" {
			key := "help-" + fld.Key
			open := fs.collapse[key]
			ui.Collapsible(c.Key("tpl-help-"+fld.Key), "模板写法与级别说明", &open, func() {
				ui.Column(c.Key("tpl-help-body-"+fld.Key)).FillWidth().Gap(4).Padding(2, 0, 0, 0).Children(func() {
					for _, ln := range strings.Split(fld.Help, "\n") {
						if strings.TrimSpace(ln) == "" {
							continue
						}
						ui.Text(c, ln).FontSize(11.5).TextColor(p.TextMuted).Wrap()
					}
				})
			})
			fs.collapse[key] = open
		}
	})
}

// samplePreview 取模板中第一条有效消息正文（去掉 "| severity | weight" 后缀），
// 用 samples 替换已知变量；未知变量原样保留。
func samplePreview(tpl string, samples map[string]string) string {
	for _, raw := range strings.Split(tpl, "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if line == "" {
			continue
		}
		body := strings.TrimSpace(strings.Split(line, "|")[0])
		if body == "" {
			continue
		}
		return tplVarRe.ReplaceAllStringFunc(body, func(m string) string {
			name := m[1 : len(m)-1]
			if v, ok := samples[name]; ok {
				return v
			}
			return m
		})
	}
	return ""
}

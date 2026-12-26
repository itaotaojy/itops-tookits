package syslog

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"it-ops-tookits/internal/model"
	"it-ops-tookits/internal/store"
	"it-ops-tookits/internal/syslog"
	"it-ops-tookits/internal/tool"
)

// TemplateToolID 模板工具标识（落库 tool_profiles.tool_id）。
const TemplateToolID = "syslog-template"

// TemplateField 模板字段（与引擎字段对齐）。
type TemplateField struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Value string `json:"value,omitempty"`
}

// TemplateTool 是内置工具「Syslog 模板解析」：
// 从样例日志自动预解析初步模板 → 手动编辑 → 用模板回解析样例行做验证（逐行匹配 + 字段映射）。
// 模板配置档复用 tool_profiles 表（tool_id=syslog-template，config_json 存模板与样例）。
type TemplateTool struct {
	st   *store.Store
	root string

	mu sync.Mutex
	// 最近一次 probe/test 的结果（表格数据源读取）。
	report templateReport
}

type templateReport struct {
	Format   string          `json:"format"`
	Note     string          `json:"note"`
	Template string          `json:"template"`
	Matched  int             `json:"matched"`
	Total    int             `json:"total"`
	Fields   []TemplateField `json:"fields"`
	Rows     [][]string      `json:"rows"` // 验证结果表格行
}

// NewTemplateTool 创建模板工具。
func NewTemplateTool(st *store.Store, projectRoot string) *TemplateTool {
	return &TemplateTool{st: st, root: projectRoot}
}

// Descriptor 工具描述。
func (t *TemplateTool) Descriptor() tool.Descriptor {
	return tool.Descriptor{
		ID:    TemplateToolID,
		Group: tool.GroupParse,
		Name:  "Syslog 模板",
		Icon:  "syslog",
		Kind:  "builtin",
		Order: 3,
		Pages: []tool.Page{
			{
				ID:    "template",
				Title: "模板解析",
				Views: []tool.ViewSpec{
					{
						ID: "tpl-profiles", Kind: tool.ViewProfiles, Title: "模板配置档",
						Profiles: &tool.ProfilesSpec{
							Source:   t.sourceProfileEntries,
							Empty:    "（暂无模板配置档；粘贴一条日志字符串后点击「预解析模板」）",
							NewLabel: "新建模板",
							Actions: []tool.ProfileAction{
								{ActionID: "probe", Label: "预解析模板", Primary: true, LoadEntry: true},
								{ActionID: "test", Label: "解析验证", LoadEntry: true},
								{ActionID: "save", Label: "保存模板", LoadEntry: true},
								{ActionID: "delete_profile", Label: "删除", Danger: true},
							},
						},
					},
					{
						ID: "tpl-form", Kind: tool.ViewForm, Title: "模板编辑",
						Form: &tool.FormSpec{
							Note: "在「日志字符串」里粘贴一条待解析的 syslog 报文（不读取文件）。「预解析模板」按其命中的标准格式（RFC3164 / RFC5424）自动生成初步模板，可在下方手动修改占位符；「解析验证」用当前模板回解析这条字符串，结果显示在下方表格。",
							Fields: []tool.Field{
								{Key: "name", Label: "模板名称", Kind: "text", Placeholder: "例如 路由器 BGP 日志"},
								{Key: "sample", Label: "日志字符串", Kind: "textarea",
									Placeholder: `<190>Dec 22 10:00:01 rt-01 BGP: neighbor 10.0.0.2 went to Established`,
									Hint:        "粘贴一条 syslog 报文；不读取文件。也可粘贴多行，每行一条样例。"},
								{Key: "template", Label: "解析模板", Kind: "textarea",
									Placeholder: `<{pri:num}>{ts:ts} {host:host} {tag:word}[@[{pid:num}]@]: {msg:rest}`,
									Hint:        `占位符 {name:type}；type：word/num/ip/host/date/time/ts/rest/sd；可选片段 [@...@]；字面花括号 {{ }}。`},
							},
							Buttons: []tool.Button{
								{ActionID: "probe", Label: "预解析模板", Primary: true},
								{ActionID: "test", Label: "解析验证"},
								{ActionID: "save", Label: "保存模板"},
								{ActionID: "delete_profile", Label: "删除模板", Danger: true},
							},
						},
					},
					{
						ID: "tpl-table", Kind: tool.ViewTable, Title: "验证结果（逐行匹配）",
						Table: &tool.TableSpec{
							PageSize: 50,
							Empty:    "（暂无验证结果；粘贴日志字符串后点击「解析验证」）",
							Columns: []tool.Column{
								{Title: "#", Width: 50},
								{Title: "匹配", Width: 70},
								{Title: "字段映射", Width: 320},
								{Title: "原始报文"},
							},
							Source: t.sourceReportRows,
						},
					},
					{
						ID: "tpl-log", Kind: tool.ViewLog, Title: "模板运行日志",
						Log: &tool.LogSpec{Title: "模板运行日志"},
					},
				},
			},
		},
	}
}

// Actions 动作清单。
func (t *TemplateTool) Actions() []tool.Action {
	return []tool.Action{
		{ID: "probe", Label: "预解析模板", PageID: "template", Run: t.actionProbe},
		{ID: "test", Label: "解析验证", PageID: "template", Run: t.actionTest},
		{ID: "save", Label: "保存模板", PageID: "template", Run: t.actionSaveProfile},
		{ID: "delete_profile", Label: "删除模板", PageID: "template", Run: t.actionDeleteProfile},
	}
}

// ---------- 配置档数据源 / 回填 ----------

type tplProfile struct {
	Name     string          `json:"name"`
	Sample   string          `json:"sample"`
	Template string          `json:"template"`
	Fields   []TemplateField `json:"fields"`
}

func (t *TemplateTool) sourceProfileEntries(filter string) ([]tool.ProfileEntry, error) {
	profiles, err := t.st.ListToolProfiles(TemplateToolID)
	if err != nil {
		return nil, err
	}
	needle := strings.ToLower(strings.TrimSpace(filter))
	out := make([]tool.ProfileEntry, 0, len(profiles))
	for _, p := range profiles {
		var cfg tplProfile
		_ = json.Unmarshal([]byte(p.ConfigJSON), &cfg)
		if needle != "" && !strings.Contains(strings.ToLower(p.Name), needle) &&
			!strings.Contains(strings.ToLower(cfg.Sample), needle) {
			continue
		}
		fields := make([]string, 0, len(cfg.Fields))
		for _, f := range cfg.Fields {
			fields = append(fields, f.Name)
		}
		out = append(out, tool.ProfileEntry{
			ID:     strconv.FormatInt(p.ID, 10),
			Title:  p.Name,
			Sub:    truncateSample(cfg.Sample, 48),
			Status: "idle",
			Meta:   []string{"字段 " + strings.Join(fields, ", "), p.UpdatedAt},
		})
	}
	return out, nil
}

// LoadEntry 按配置档 ID 回填表单（实现 tool.ProfileLoader）。
func (t *TemplateTool) LoadEntry(id string) (map[string]any, error) {
	profiles, err := t.st.ListToolProfiles(TemplateToolID)
	if err != nil {
		return nil, err
	}
	for _, p := range profiles {
		if strconv.FormatInt(p.ID, 10) == id {
			var cfg tplProfile
			_ = json.Unmarshal([]byte(p.ConfigJSON), &cfg)
			return map[string]any{"name": p.Name, "sample": cfg.Sample, "template": cfg.Template}, nil
		}
	}
	return nil, fmt.Errorf("配置档不存在: %s", id)
}

// sampleLines 从「日志字符串」表单值拆出非空行；只解析字符串，不读取任何文件。
func (t *TemplateTool) sampleLines(raw string) ([]string, error) {
	raw = strings.TrimSpace(strings.Trim(raw, `"`))
	if raw == "" {
		return nil, fmt.Errorf("请粘贴待解析的日志字符串")
	}
	var lines []string
	for _, ln := range strings.Split(raw, "\n") {
		if ln = strings.TrimSpace(ln); ln != "" {
			lines = append(lines, ln)
		}
	}
	if len(lines) == 0 {
		return nil, fmt.Errorf("日志字符串为空")
	}
	return lines, nil
}

// actionProbe 预解析：依据样例命中的标准格式生成初步模板并回填表单。
func (t *TemplateTool) actionProbe(ctx context.Context, params map[string]any, sink tool.Sink) error {
	lines, err := t.sampleLines(tool.ParamString(params, "sample", ""))
	if err != nil {
		sink.Log("error", err.Error())
		return err
	}
	rep := syslog.Probe(lines)
	report := templateReport{
		Format:   rep.Format,
		Note:     rep.Note,
		Template: rep.Template,
		Matched:  rep.Matched,
		Total:    rep.Total,
		Fields:   toTemplateFields(rep.Fields),
	}
	t.mu.Lock()
	t.report = report
	t.mu.Unlock()

	sink.Log("info", fmt.Sprintf("预解析完成：格式=%s，命中 %d/%d。%s", report.Format, report.Matched, report.Total, report.Note))
	sink.Status(fmt.Sprintf("预解析完成：%d/%d 命中", report.Matched, report.Total))
	// 把推断出的模板回填到表单编辑框，供用户手动修改。
	sink.Backfill(map[string]any{"template": rep.Template})
	sink.Refresh()
	return nil
}

// actionTest 解析验证：用当前模板回解析样例行，逐行结果写入表格。
func (t *TemplateTool) actionTest(ctx context.Context, params map[string]any, sink tool.Sink) error {
	template := strings.TrimSpace(tool.ParamString(params, "template", ""))
	if template == "" {
		return fmt.Errorf("模板不能为空；可先点击「预解析模板」生成初步模板")
	}
	lines, err := t.sampleLines(tool.ParamString(params, "sample", ""))
	if err != nil {
		sink.Log("error", err.Error())
		return err
	}
	rep, err := syslog.Test(template, lines)
	if err != nil {
		sink.Log("error", "模板编译失败: "+err.Error())
		return fmt.Errorf("模板编译失败: %s", err.Error())
	}

	report := templateReport{
		Format:  "custom",
		Matched: rep.Matched,
		Total:   rep.Total,
		Fields:  toTemplateFields(rep.Fields),
	}
	rows := [][]string{}
	for _, r := range rep.Results {
		fieldMap := ""
		if r.Matched {
			parts := make([]string, 0, len(r.Fields))
			for _, f := range r.Fields {
				parts = append(parts, f.Name+"="+f.Value)
			}
			fieldMap = strings.Join(parts, ", ")
		} else {
			fieldMap = r.Error
		}
		rows = append(rows, []string{strconv.Itoa(r.Index), matchText(r.Matched), fieldMap, r.Raw})
	}
	report.Rows = rows

	t.mu.Lock()
	t.report = report
	t.mu.Unlock()

	sink.Log("ok", fmt.Sprintf("验证完成：%d/%d 行匹配模板", report.Matched, report.Total))
	sink.Status(fmt.Sprintf("验证：%d/%d 匹配", report.Matched, report.Total))
	sink.Toast(fmt.Sprintf("匹配 %d/%d", report.Matched, report.Total), report.Matched == report.Total && report.Total > 0)
	sink.Refresh()
	return nil
}

// sourceReportRows 表格数据源：读取最近一次验证结果。
func (t *TemplateTool) sourceReportRows(page int, filter string) ([][]string, int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	rows := t.report.Rows
	if filter = strings.TrimSpace(filter); filter != "" {
		filtered := [][]string{}
		for _, r := range rows {
			if strings.Contains(strings.ToLower(strings.Join(r, " ")), strings.ToLower(filter)) {
				filtered = append(filtered, r)
			}
		}
		rows = filtered
	}
	return rows, len(rows), nil
}

// actionSaveProfile 保存模板配置档（同名更新）。
func (t *TemplateTool) actionSaveProfile(ctx context.Context, params map[string]any, sink tool.Sink) error {
	name := strings.TrimSpace(tool.ParamString(params, "name", ""))
	if name == "" {
		return fmt.Errorf("模板名称不能为空")
	}
	sample := strings.TrimSpace(tool.ParamString(params, "sample", ""))
	template := strings.TrimSpace(tool.ParamString(params, "template", ""))
	if sample == "" {
		return fmt.Errorf("日志字符串不能为空")
	}
	if template == "" {
		return fmt.Errorf("模板不能为空；可先点击「预解析模板」生成")
	}
	t.mu.Lock()
	fields := t.report.Fields
	t.mu.Unlock()
	if len(fields) == 0 {
		fields = parseTemplateFields(template)
	}
	cfg := tplProfile{Name: name, Sample: sample, Template: template, Fields: fields}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	existing, err := t.st.ListToolProfiles(TemplateToolID)
	if err != nil {
		return err
	}
	p := &model.ToolProfile{ToolID: TemplateToolID, Name: name, ConfigJSON: string(raw)}
	for i := range existing {
		if existing[i].Name == name {
			p.ID = existing[i].ID
			break
		}
	}
	id, err := t.st.SaveToolProfile(p)
	if err != nil {
		return err
	}
	sink.Log("ok", fmt.Sprintf("模板「%s」已保存（id=%d，字段 %d 个）", name, id, len(fields)))
	sink.Toast("模板已保存", true)
	sink.Refresh()
	return nil
}

// actionDeleteProfile 按名称 / 条目 ID 删除模板配置档。
func (t *TemplateTool) actionDeleteProfile(ctx context.Context, params map[string]any, sink tool.Sink) error {
	name := strings.TrimSpace(tool.ParamString(params, "name", ""))
	if name == "" {
		name = strings.TrimSpace(tool.ParamString(params, "_entry_id", ""))
	}
	if name == "" {
		return fmt.Errorf("模板名称不能为空")
	}
	existing, err := t.st.ListToolProfiles(TemplateToolID)
	if err != nil {
		return err
	}
	for _, p := range existing {
		if p.Name == name || strconv.FormatInt(p.ID, 10) == name {
			if err := t.st.DeleteToolProfile(TemplateToolID, p.ID); err != nil {
				return err
			}
			sink.Log("ok", fmt.Sprintf("模板「%s」已删除", p.Name))
			sink.Toast("模板已删除", true)
			sink.Refresh()
			return nil
		}
	}
	return fmt.Errorf("模板「%s」不存在", name)
}

// ---------- 辅助 ----------

func toTemplateFields(fields []syslog.Field) []TemplateField {
	out := make([]TemplateField, 0, len(fields))
	for _, f := range fields {
		out = append(out, TemplateField{Name: f.Name, Type: f.Type, Value: f.Value})
	}
	return out
}

// truncateSample 把多行日志字符串压成单行摘要，过长时截断。
func truncateSample(s string, n int) string {
	s = strings.Join(strings.Fields(strings.ReplaceAll(s, "\n", " ")), " ")
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func matchText(matched bool) string {
	if matched {
		return "✓ 匹配"
	}
	return "✗ 未匹配"
}

// parseTemplateFields 在不依赖引擎编译的情况下，从模板字符串粗提取占位符名（保存时兜底）。
func parseTemplateFields(template string) []TemplateField {
	out := []TemplateField{}
	for _, f := range syslog.PlaceholderFields(template) {
		out = append(out, TemplateField{Name: f.Name, Type: f.Type})
	}
	return out
}

var (
	_ tool.Tool          = (*TemplateTool)(nil)
	_ tool.ProfileLoader = (*TemplateTool)(nil)
)

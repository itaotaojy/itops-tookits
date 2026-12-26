package syslog

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// 模板 DSL 约定（与原 Python 版一致）：
//   - 占位符 {name:type}，type ∈ word|num|ip|host|date|time|ts|rest|sd；简写 {name} 等价 {name:word}；
//   - 可选片段用 [@ ... @] 包裹（如 [@[{pid:num}]@]，方括号与 PID 均可缺省）；
//   - 字面花括号写成 {{ / }}；其余字面量按正则转义。

// Field 模板字段声明。
type Field struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Value string `json:"value,omitempty"`
}

var placeholderRe = regexp.MustCompile(`\{([a-zA-Z_][a-zA-Z0-9_]*)(?::(word|num|ip|host|date|time|ts|rest|sd))?\}`)

var typePatterns = map[string]string{
	"word": `[^\s\[\]:]+`,
	"num":  `\d+`,
	"ip":   `\d{1,3}(?:\.\d{1,3}){3}`,
	"host": `\S+?`,
	"date": `(?:[A-Z][a-z]{2}\s+\d{1,2}|\d{4}-\d{2}-\d{2})`,
	"time": `\d{2}:\d{2}:\d{2}(?:\.\d+(?:Z|[+-]\d{2}:?\d{2})?)?`,
	"ts":   `(?:[A-Z][a-z]{2}\s+\d{1,2}\s+\d{2}:\d{2}:\d{2}|\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+(?:Z|[+-]\d{2}:?\d{2})?)?)`,
	"rest": `.*`,
	"sd":   `(?:\[[^\]]*\]|-)`,
}

// 内置标准模板（probe 命中标准格式时给出，便于在此基础上微调）。
const (
	TemplateRFC3164      = `<{pri:num}>{ts:ts} {host:host} {tag:word}[@[{pid:num}]@]: {msg:rest}`
	TemplateRFC3164NoPID = `<{pri:num}>{ts:ts} {host:host} {tag:word}: {msg:rest}`
	TemplateRFC5424      = `<{pri:num}>{ver:num} {ts:ts} {host:host} {app:word} {procid:word} {msgid:word} {sd:sd} {msg:rest}`
)

// Template 编译后的模板：正则 + 字段清单。
type Template struct {
	Re     *regexp.Regexp
	Fields []Field
}

// Compile 把模板字符串编译为正则；非法模板返回错误（重复字段名 / 未配对花括号等）。
func Compile(tpl string) (*Template, error) {
	fields := []Field{}
	body, err := compileSegment(tpl, &fields)
	if err != nil {
		return nil, err
	}
	re, err := regexp.Compile("^" + body + "$")
	if err != nil {
		return nil, fmt.Errorf("模板正则编译失败: %w", err)
	}
	return &Template{Re: re, Fields: fields}, nil
}

func compileSegment(seg string, fields *[]Field) (string, error) {
	var out strings.Builder
	i, n := 0, len(seg)
	for i < n {
		ch := seg[i]
		// 转义花括号 {{ / }}
		if ch == '{' && i+1 < n && seg[i+1] == '{' {
			out.WriteString(regexp.QuoteMeta("{"))
			i += 2
			continue
		}
		if ch == '}' && i+1 < n && seg[i+1] == '}' {
			out.WriteString(regexp.QuoteMeta("}"))
			i += 2
			continue
		}
		// 可选分组 [@ ... @]
		if ch == '[' && i+1 < n && seg[i+1] == '@' {
			end := strings.Index(seg[i+2:], "@]")
			if end < 0 {
				return "", fmt.Errorf("未配对的可选分组 [@ ... @]: 位置 %d", i)
			}
			inner, err := compileSegment(seg[i+2:i+2+end], fields)
			if err != nil {
				return "", err
			}
			out.WriteString("(?:")
			out.WriteString(inner)
			out.WriteString(")?")
			i = i + 2 + end + 2
			continue
		}
		if ch == '[' || ch == ']' {
			out.WriteString(regexp.QuoteMeta(string(ch)))
			i++
			continue
		}
		// 占位符
		if loc := placeholderRe.FindStringSubmatchIndex(seg[i:]); loc != nil && loc[0] == 0 {
			name := seg[i+loc[2] : i+loc[3]]
			typ := "word"
			if loc[4] >= 0 {
				typ = seg[i+loc[4] : i+loc[5]]
			}
			for _, f := range *fields {
				if f.Name == name {
					return "", fmt.Errorf("字段名重复: {%s}", name)
				}
			}
			*fields = append(*fields, Field{Name: name, Type: typ})
			out.WriteString(fmt.Sprintf("(?P<%s>%s)", name, typePatterns[typ]))
			i += loc[1]
			continue
		}
		if ch == '{' || ch == '}' {
			return "", fmt.Errorf("未配对的花括号（字面量请写成 {{ / }}）: 位置 %d", i)
		}
		out.WriteString(regexp.QuoteMeta(string(ch)))
		i++
	}
	return out.String(), nil
}

// Match 用模板解析一行；返回字段名→值与是否命中。
func (t *Template) Match(line string) (map[string]string, bool) {
	m := t.Re.FindStringSubmatch(line)
	if m == nil {
		return nil, false
	}
	names := t.Re.SubexpNames()
	vals := make(map[string]string, len(t.Fields))
	for idx, name := range names {
		if name != "" {
			vals[name] = m[idx]
		}
	}
	return vals, true
}

// ---------- 预解析 / 验证 ----------

// ProbeReport 预解析结果。
type ProbeReport struct {
	Format   string  `json:"format"`
	Template string  `json:"template"`
	Note     string  `json:"note"`
	Matched  int     `json:"matched"`
	Total    int     `json:"total"`
	Fields   []Field `json:"fields"`
}

// Probe 根据样例行自动推断初步模板。
func Probe(lines []string) ProbeReport {
	if len(lines) == 0 {
		return ProbeReport{
			Format: "none", Note: "未提供可解析的样例行", Fields: []Field{},
		}
	}
	m5424, m3164 := 0, 0
	all3164NoPID := true
	for _, ln := range lines {
		switch Detect(ln) {
		case "rfc5424":
			m5424++
		case "rfc3164":
			m3164++
			if ev, _ := ParseLine(ln, 0); ev != nil && ev.Pid != "" {
				all3164NoPID = false
			}
		}
	}
	total := len(lines)
	switch {
	case m5424 >= m3164 && m5424 > 0:
		return ProbeReport{
			Format:   "rfc5424",
			Template: TemplateRFC5424,
			Fields:   PlaceholderFields(TemplateRFC5424),
			Matched:  m5424,
			Total:    total,
			Note:     "样例命中 RFC5424（含版本号 / 应用名 / 进程ID / MSGID / 结构化数据），已给出标准模板",
		}
	case m3164 > 0:
		tpl := TemplateRFC3164
		if all3164NoPID {
			tpl = TemplateRFC3164NoPID
		}
		return ProbeReport{
			Format:   "rfc3164",
			Template: tpl,
			Fields:   PlaceholderFields(tpl),
			Matched:  m3164,
			Total:    total,
			Note:     "样例命中 RFC3164（BSD 时间戳 + TAG[pid]:），已给出标准模板",
		}
	default:
		return ProbeReport{
			Format: "unknown", Template: "", Fields: []Field{},
			Matched: 0, Total: total,
			Note: "样例不符合 RFC3164/5424 标准格式；请参考模板语法手动填写（字段 {name:type}）",
		}
	}
}

// TestResult 单行验证结果。
type TestResult struct {
	Index    int     `json:"index"`
	Matched  bool    `json:"matched"`
	Raw      string  `json:"raw"`
	Fields   []Field `json:"fields"`
	Facility *int    `json:"facility,omitempty"`
	Severity *int    `json:"severity,omitempty"`
	Error    string  `json:"error,omitempty"`
}

// TestReport 模板验证汇总。
type TestReport struct {
	Matched int          `json:"matched"`
	Total   int          `json:"total"`
	Fields  []Field      `json:"fields"`
	Results []TestResult `json:"results"`
}

// Test 用给定模板解析样例行，返回逐行匹配结果；模板非法返回错误。
func Test(tpl string, lines []string) (TestReport, error) {
	t, err := Compile(tpl)
	if err != nil {
		return TestReport{}, err
	}
	report := TestReport{Fields: t.Fields, Total: len(lines), Results: []TestResult{}}
	for idx, line := range lines {
		vals, ok := t.Match(line)
		if !ok {
			report.Results = append(report.Results, TestResult{
				Index: idx + 1, Raw: truncate(line, 500), Error: "模板未匹配该行",
			})
			continue
		}
		report.Matched++
		fields := make([]Field, 0, len(t.Fields))
		for _, f := range t.Fields {
			fields = append(fields, Field{Name: f.Name, Type: f.Type, Value: vals[f.Name]})
		}
		res := TestResult{Index: idx + 1, Matched: true, Raw: truncate(line, 500), Fields: fields}
		if priStr, has := vals["pri"]; has {
			if pri, perr := strconv.Atoi(priStr); perr == nil {
				if fac, sev, dek := DecodePRI(pri); dek {
					fac, sev := fac, sev
					res.Facility, res.Severity = &fac, &sev
				}
			}
		}
		report.Results = append(report.Results, res)
	}
	return report, nil
}

// PlaceholderFields 从模板字符串粗提取字段清单（不编译正则）。
func PlaceholderFields(tpl string) []Field {
	out := []Field{}
	seen := map[string]bool{}
	for _, m := range placeholderRe.FindAllStringSubmatch(tpl, -1) {
		name := m[1]
		if seen[name] {
			continue
		}
		seen[name] = true
		typ := "word"
		if m[2] != "" {
			typ = m[2]
		}
		out = append(out, Field{Name: name, Type: typ})
	}
	return out
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}

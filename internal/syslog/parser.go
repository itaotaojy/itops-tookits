package syslog

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Parser 是线格式解析器 SPI：新格式（厂商变体、CEF/LEEF 头解析等）实现本接口
// 并经 RegisterParser 注册后，ParseLine 会按注册顺序依次尝试匹配。
type Parser interface {
	// Name 返回格式标识（rfc3164 / rfc5424 / ...）。
	Name() string
	// Match 解析一行；不匹配返回 ok=false；匹配但 PRI 非法也返回 ok=false。
	Match(line string, year int) (*Event, bool)
}

var (
	parserMu sync.RWMutex
	parsers  []Parser
)

// RegisterParser 注册一个格式解析器（内置注册在包初始化时完成）。
func RegisterParser(p Parser) {
	if p == nil {
		return
	}
	parserMu.Lock()
	defer parserMu.Unlock()
	parsers = append(parsers, p)
}

// RegisteredParsers 返回已注册解析器名（顺序即匹配顺序）。
func RegisteredParsers() []string {
	parserMu.RLock()
	defer parserMu.RUnlock()
	out := make([]string, 0, len(parsers))
	for _, p := range parsers {
		out = append(out, p.Name())
	}
	return out
}

// ---------- RFC 5424 ----------

var rfc5424Re = regexp.MustCompile(
	`^<(?P<pri>\d{1,3})>(?P<ver>\d)\s+(?P<ts>\S+)\s+(?P<host>\S+)\s+(?P<app>\S+)\s+` +
		`(?P<procid>\S+)\s+(?P<msgid>\S+)\s+(?P<sd>\[.*?\]|-)\s*(?P<msg>.*)$`)

type rfc5424Parser struct{}

func (rfc5424Parser) Name() string { return "rfc5424" }

func (rfc5424Parser) Match(line string, _ int) (*Event, bool) {
	m := rfc5424Re.FindStringSubmatch(line)
	if m == nil {
		return nil, false
	}
	pri, _ := strconv.Atoi(m[1])
	fac, sev, ok := DecodePRI(pri)
	if !ok {
		return nil, false
	}
	return &Event{
		Ts:       m[3],
		Host:     m[4],
		Facility: fac,
		Severity: sev,
		Tag:      m[5],
		Content:  strings.TrimSpace(m[9]),
		Raw:      line,
		Format:   "rfc5424",
	}, true
}

// ---------- RFC 3164（BSD 传统格式） ----------

var rfc3164Re = regexp.MustCompile(
	`^<(?P<pri>\d{1,3})>(?P<ts>[A-Z][a-z]{2}\s+\d{1,2}\s+\d{2}:\d{2}:\d{2})\s+` +
		`(?P<host>\S+)\s+(?P<tag>[^:\[\s]+)(?:\[(?P<pid>\d+)\])?:?\s*(?P<msg>.*)$`)

var months = map[string]int{
	"Jan": 1, "Feb": 2, "Mar": 3, "Apr": 4, "May": 5, "Jun": 6,
	"Jul": 7, "Aug": 8, "Sep": 9, "Oct": 10, "Nov": 11, "Dec": 12,
}

type rfc3164Parser struct{}

func (rfc3164Parser) Name() string { return "rfc3164" }

func (rfc3164Parser) Match(line string, year int) (*Event, bool) {
	m := rfc3164Re.FindStringSubmatch(line)
	if m == nil {
		return nil, false
	}
	pri, _ := strconv.Atoi(m[1])
	fac, sev, ok := DecodePRI(pri)
	if !ok {
		return nil, false
	}
	return &Event{
		Ts:       normalizeBSDTS(m[2], year),
		Host:     m[3],
		Facility: fac,
		Severity: sev,
		Tag:      m[4],
		Pid:      m[5],
		Content:  strings.TrimSpace(m[6]),
		Raw:      line,
		Format:   "rfc3164",
	}, true
}

// normalizeBSDTS 把 "Dec 22 10:00:01" 补年份为 ISO 字符串；失败保留原文。
func normalizeBSDTS(ts string, year int) string {
	parts := strings.Fields(ts)
	if len(parts) != 3 {
		return ts
	}
	mon, ok := months[parts[0]]
	if !ok {
		return ts
	}
	day, err := strconv.Atoi(parts[1])
	if err != nil {
		return ts
	}
	hm := strings.Split(parts[2], ":")
	if len(hm) != 3 {
		return ts
	}
	hh, _ := strconv.Atoi(hm[0])
	mm, _ := strconv.Atoi(hm[1])
	ss, _ := strconv.Atoi(hm[2])
	return time.Date(year, time.Month(mon), day, hh, mm, ss, 0, time.Local).
		Format("2006-01-02T15:04:05")
}

func init() {
	// 识别顺序：先 RFC5424 → 再 RFC3164（与原 Python 实现一致）。
	RegisterParser(rfc5424Parser{})
	RegisterParser(rfc3164Parser{})
}

// ParseLine 按注册顺序尝试解析一行；year 为补 BSD 时间戳所用的当前年份。
// 无法识别或 PRI 非法时返回 (nil, false)。
func ParseLine(line string, year int) (*Event, bool) {
	parserMu.RLock()
	list := make([]Parser, len(parsers))
	copy(list, parsers)
	parserMu.RUnlock()
	for _, p := range list {
		if ev, ok := p.Match(line, year); ok {
			return ev, true
		}
	}
	return nil, false
}

// Detect 返回该行命中的格式名；未命中返回空串。
func Detect(line string) string {
	if ev, ok := ParseLine(line, time.Now().Year()); ok {
		return ev.Format
	}
	return ""
}

// ---------- 文件 / 目录读取 ----------

// ExtOK 参与批量解析的文件扩展名（含无扩展名文件）。
var ExtOK = map[string]bool{".log": true, ".txt": true, "": true}

// CollectFiles 收集文件（直接返回）或目录下排序后的合法扩展名文件。
func CollectFiles(src string) ([]string, error) {
	fi, err := os.Stat(src)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return []string{src}, nil
	}
	var out []string
	_ = filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		if ExtOK[strings.ToLower(filepath.Ext(path))] {
			out = append(out, path)
		}
		return nil
	})
	sortStrings(out)
	return out, nil
}

// ReadLines 读取文件全部非空行（去 CR/换行），UTF-8 替换解码。
func ReadLines(path string) ([]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	text := strings.ReplaceAll(string(b), "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	var out []string
	for _, ln := range strings.Split(text, "\n") {
		if strings.TrimSpace(ln) != "" {
			out = append(out, ln)
		}
	}
	return out, nil
}

func sortStrings(s []string) {
	// 简单插入排序：文件数量级通常不大；避免引入额外包。
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

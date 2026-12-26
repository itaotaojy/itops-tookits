// Package tool 定义工具箱的核心扩展点（Tool SPI）：内置工具与插件工具统一实现 Tool 接口。
//
// 约定：
//   - UI 层（internal/ui）只依赖本包的 Descriptor / Action / Sink 与 5 种通用视图原语，
//     不 import 任何具体工具包 —— 新工具零 UI 代码即可获得完整页面。
//   - Action.Run 在后台 goroutine 执行，只允许通过 Sink 发送事件，禁止触碰 UI 状态（规约 R1）。
//   - 长时服务型工具（SNMP/Syslog/IPMI mock）除 Tool 外再实现 Lifecycle。
package tool

import (
	"context"
	"strconv"
	"strings"
)

// 视图类型（通用视图原语，插件协议 v1 与此一一对应）。
const (
	ViewForm  = "form"
	ViewTable = "table"
	ViewLog   = "log"
	ViewTree  = "tree"
	// ViewProfiles 是「列表 + 详情」型工具的列表卡片视图：配置档 / 运行批次以卡片行展示，
	// 行内动作直接执行，或点击「详情」进入表单编辑态。
	ViewProfiles = "profiles"
)

// 工具分组（决定左侧导航分组）。
const (
	GroupParse   = "parse"   // 数据解析
	GroupMock    = "mock"    // 模拟服务
	GroupPlugins = "plugins" // 插件工具
)

// Field 表单字段（同时用于 Action 参数 Schema，与插件 plugin.yaml 的 inputs 同构）。
type Field struct {
	Key         string   `json:"key"`
	Label       string   `json:"label"`
	Kind        string   `json:"kind"` // text | int | bool | enum | textarea | password
	Placeholder string   `json:"placeholder,omitempty"`
	Hint        string   `json:"hint,omitempty"`
	Default     string   `json:"default,omitempty"`
	Options     []string `json:"options,omitempty"`
	// OptionsFn 动态选项（仅 enum 有效，如「解析任务列表」随数据库变化）；非空时覆盖 Options。
	OptionsFn func() []string `json:"-"`
	// Height 仅 textarea 有效：多行输入框高度（px），≤0 时使用界面默认值。
	Height int `json:"height,omitempty"`

	// 布局元数据（可选，缺省时每个字段独占一行，保持简单表单外观）：
	// Section 非空时在该字段前渲染分组标题（同名连续字段归为一组）。
	Section string `json:"section,omitempty"`
	// Row 相同且非空的连续字段并排到同一行；Width>0 为行内固定宽度(px)，否则均分剩余宽度。
	Row   string  `json:"row,omitempty"`
	Width float32 `json:"width,omitempty"`
	// Advanced 为 true 的字段统一收入表单底部「高级设置」折叠区，适合低频/专业参数。
	Advanced bool `json:"advanced,omitempty"`

	// Visible 为简单的条件显隐：依赖字段 key -> 允许的取值集合，多个依赖之间为 AND。
	// 依赖字段通常是 enum/text；依赖为 bool 时用 "true"/"false"。为空表示始终显示。
	// 仅做界面层联动，不影响动作参数收集（隐藏字段仍会按其当前值提交）。
	Visible map[string][]string `json:"visible,omitempty"`

	// InlineActions 渲染在字段正下方的一排动作按钮（如「解析并填充」「预览」），
	// 点击时以当前表单值启动对应 Action；用于把动作放到离输入框最近的位置。
	InlineActions []FieldAction `json:"inlineActions,omitempty"`

	// 模板编辑器增强（主要用于 textarea，全部可选）：
	// Presets 为一键插入的常见场景示例；VarGroups 为可点选追加的变量分组；
	// Samples 为变量示例值，用于消息预览与变量提示；Help 为可折叠写法帮助（多行用 \n）。
	Presets   []TemplatePreset  `json:"presets,omitempty"`
	VarGroups []VarGroup        `json:"varGroups,omitempty"`
	Samples   map[string]string `json:"samples,omitempty"`
	Help      string            `json:"help,omitempty"`
}

// FieldAction 字段内联动作按钮：ActionID 对应 Tool.Actions() 里的动作。
type FieldAction struct {
	ActionID string `json:"actionId"`
	Label    string `json:"label"`
	Primary  bool   `json:"primary,omitempty"`
}

// TemplatePreset 消息模板场景示例：选中后把 Value 追加到模板。
type TemplatePreset struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// VarGroup 模板变量分组（chip 文案建议直接带花括号，如 "{ip}"）。
type VarGroup struct {
	Label  string   `json:"label"`
	Tokens []string `json:"tokens"`
}

// Button 表单页上的动作按钮（点击后以当前表单值作为参数调用对应 Action）。
type Button struct {
	ActionID string `json:"actionId"`
	Label    string `json:"label"`
	Danger   bool   `json:"danger,omitempty"`
	Primary  bool   `json:"primary,omitempty"`
}

// FormSpec 表单视图描述。
type FormSpec struct {
	Fields  []Field  `json:"fields"`
	Buttons []Button `json:"buttons,omitempty"`
	Note    string   `json:"note,omitempty"`
	// AdvancedTitle 高级折叠区标题，为空时使用「高级设置」。
	AdvancedTitle string `json:"advancedTitle,omitempty"`
}

// Column 表格列。
type Column struct {
	Title string  `json:"title"`
	Width float32 `json:"width,omitempty"` // 0 = 自适应
	Align string  `json:"align,omitempty"` // left | right | center
}

// TableSource 分页数据源：由 UI 在主线程调用（实现方查 SQLite 等，应快速返回）。
// page 从 1 开始；filter 为用户输入的筛选关键字；返回当页行与总行数。
type TableSource func(page int, filter string) (rows [][]string, total int, err error)

// TableSpec 表格视图描述。Source 非空 = 数据源驱动（UI 负责分页/筛选/刷新）；
// 为 nil = 推送驱动（由 Action 通过 Sink.Table 写入数据，如插件结果、probe 结果）。
type TableSpec struct {
	Columns  []Column
	PageSize int
	Source   TableSource
	Empty    string // 无数据时的提示
}

// TreeNode OID 树节点。
type TreeNode struct {
	ID          string     `json:"id"`
	Label       string     `json:"label"`
	Detail      string     `json:"detail,omitempty"`
	HasChildren bool       `json:"hasChildren"`
	Children    []TreeNode `json:"children,omitempty"`
	Checked     bool       `json:"checked,omitempty"`
}

// TreeSpec 树视图描述。Root 返回根节点；Children 懒加载子节点（规约 R9：禁止一次构建整棵树）。
type TreeSpec struct {
	Title      string
	Root       func() []TreeNode
	Children   func(id string) []TreeNode
	OnSelect   func(id string) // 点击节点（可选）
	Selectable bool
}

// LogSpec 日志流视图描述（消费 KindLog 事件；alert 级别高亮）。
type LogSpec struct {
	Title string
}

// ProfileEntry 列表卡片的一条记录（UI 渲染快照，由工具数据源即时组装）。
type ProfileEntry struct {
	ID          string // 行标识：配置档名称/ID，或运行批次 ID；传给行动作与详情回填
	Title       string // 主标题（配置档名 / 源路径）
	Sub         string // 副标题 / 摘要
	Status      string // running | success | failed | idle | stopped
	StatusLabel string // 非空时覆盖状态默认文案
	Meta        []string
}

// ProfileAction 列表行内动作。
type ProfileAction struct {
	ActionID string
	Label    string
	Primary  bool
	Danger   bool
	// LoadEntry 为 true 时，执行前先经 ProfileLoader.LoadEntry 按该行 ID 载入参数，
	// 与表单当前值合并后再启动动作（如「用该配置档启动」）。
	LoadEntry bool
}

// ProfilesSpec 列表卡片视图描述。
type ProfilesSpec struct {
	// Source 按搜索关键字返回当前全部条目（配置档数量少，分页由 UI 视需要处理）。
	Source   func(filter string) ([]ProfileEntry, error)
	Empty    string
	NewLabel string // 非空时显示「新建」主按钮；点击进入详情新建态
	Actions  []ProfileAction
}

// ProfileLoader 可选接口：工具在详情态回填表单、或行内动作按行加载参数时实现。
type ProfileLoader interface {
	// LoadEntry 按条目 ID 返回表单参数；条目不存在（新建）时返回默认参数。
	LoadEntry(id string) (map[string]any, error)
}

// NormalizeRunStatus 把运行记录状态（running/done/failed/cancelled）映射为列表徽章语义。
func NormalizeRunStatus(s string) string {
	switch s {
	case "running":
		return "running"
	case "done", "success":
		return "success"
	case "failed":
		return "failed"
	case "cancelled", "stopped":
		return "stopped"
	default:
		return "idle"
	}
}

// ViewSpec 一个视图（页内按顺序渲染）。
type ViewSpec struct {
	ID       string
	Kind     string // form | table | log | tree | profiles
	Title    string
	Form     *FormSpec
	Table    *TableSpec
	Tree     *TreeSpec
	Log      *LogSpec
	Profiles *ProfilesSpec
}

// Page 工具内的一个页签。
type Page struct {
	ID    string
	Title string
	Views []ViewSpec
}

// Descriptor 工具静态描述。
type Descriptor struct {
	ID    string `json:"id"`    // kebab-case 唯一标识
	Group string `json:"group"` // parse | mock | plugins
	Name  string `json:"name"`  // 中文显示名
	Icon  string `json:"icon"`  // 图标名（见 ui/icons.go）
	Kind  string `json:"kind"`  // builtin | plugin
	Order int    `json:"order,omitempty"`
	Pages []Page `json:"pages"`
}

// Action 工具行为。Run 在后台 goroutine 执行；params 来自表单当前值（string/bool/int 归一化后）。
type Action struct {
	ID          string
	Label       string
	PageID      string
	LongRunning bool // true = 显示于全局任务抽屉，可停止
	Run         func(ctx context.Context, params map[string]any, sink Sink) error
}

// Sink 工具运行期事件出口（实现见 internal/ui，只发事件不碰 UI 状态）。
type Sink interface {
	Log(level, line string)
	Progress(cur, total int)
	Table(columns []string, rows [][]string)
	Toast(msg string, ok bool)
	Refresh()
	Status(text string)
	// Backfill 在动作结束后把参数回填到表单（如预解析生成的模板）。可选语义：
	// 实现缺失时调用方忽略。
	Backfill(params map[string]any)
}

// Pulse 是一次「逐条发送结果」（Syslog 发送页底部「03 发送记录」的圆点与发送日志用）：
// 一条报文一个点；高码率（>200 条/s）下引擎按 100ms 批次聚合，Count > 1。
type Pulse struct {
	Seq    int    // 报文序号（聚合批次为末条序号）
	OK     bool   // true = 已写入 socket；false = 写入失败
	Count  int    // 本事件代表的条数：0/1 = 单条；>1 = 聚合批次
	Size   int    // 报文字节数
	Digest string // 报文指纹（FNV-1A 32 位，8 位十六进制大写）
	Text   string // 报文原文（聚合批次为末条样本）
	Err    string // 失败原因（仅 OK=false）
}

// PulseSink 是 Sink 的可选扩展：工具逐条上报发送结果时实现；未实现的 Sink 直接忽略（如测试替身）。
type PulseSink interface {
	Pulse(p Pulse)
}

// Tool 工具接口（内置与插件统一）。
type Tool interface {
	Descriptor() Descriptor
	Actions() []Action
}

// Lifecycle 长时服务型工具接口（SNMP / Syslog / IPMI mock 共用）。
type Lifecycle interface {
	Start(ctx context.Context, params map[string]any, sink Sink) error
	Stop() error
	Status() string // "running:<pid>" | "stopped" | "starting"
}

// ParamString 从 params 中取字符串参数（容错：nil → def）。
func ParamString(params map[string]any, key, def string) string {
	if params == nil {
		return def
	}
	if v, ok := params[key]; ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return def
}

// ParamBool 取布尔参数。
func ParamBool(params map[string]any, key string, def bool) bool {
	if params == nil {
		return def
	}
	if v, ok := params[key]; ok {
		if b, ok := v.(bool); ok {
			return b
		}
	}
	return def
}

// ParamInt 取整数参数；兼容表单文本值（"20"）与数值类型，解析失败返回 def。
func ParamInt(params map[string]any, key string, def int) int {
	if params == nil {
		return def
	}
	v, ok := params[key]
	if !ok {
		return def
	}
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	case string:
		if p, err := strconv.Atoi(strings.TrimSpace(n)); err == nil {
			return p
		}
	}
	return def
}

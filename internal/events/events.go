// Package events 定义后台工具动作 → UI 主线程的统一事件模型。
//
// 线程约定（规约 R1）：后台 goroutine 只通过 Sink 发送 UiEvent（写入 App.Evt 通道，非阻塞）；
// 事件泵 goroutine 收到后投递到主线程队列（App.post），由 view() 开头的 drain() 在主线程应用并重绘。
package events

// EventKind 事件种类。
const (
	KindLog      = "log"      // 日志行（Level/Line）
	KindProgress = "progress" // 进度（Cur/Total）
	KindTable    = "table"    // 推送式表格数据（Columns/Rows，整体替换）
	KindToast    = "toast"    // 动作结果提示（Msg/OK + Action）：不再渲染浮层，只用于触发按钮高亮
	KindDone     = "done"     // 动作结束（OK/Err）
	KindRefresh  = "refresh"  // 要求 UI 重新加载表格数据源
	KindStatus   = "status"   // 工具运行状态文本（Msg）
	KindPulse    = "pulse"    // 逐条发送结果（Seq / OK / Count / Size / Digest / Text / Err）
)

// UiEvent 一条界面事件。
type UiEvent struct {
	ToolID  string
	PageID  string
	ViewID  string // 目标视图（日志/表格视图 ID）
	Kind    string
	Level   string // info | warn | error | alert
	Line    string
	Cur     int
	Total   int
	Columns []string
	Rows    [][]string
	Msg     string
	OK      bool
	Err     string
	Action  string // 产生事件的 Action ID（用于回填完成态）
	// Params 动作结束后需要回填到表单的参数（如预解析生成的模板）；主线程应用。
	Params map[string]any

	// 以下字段用于 KindPulse（逐条发送结果）。
	Seq    int    // 报文序号
	Count  int    // 条数（>1 为高码率聚合批次）
	Size   int    // 报文字节数
	Digest string // 报文指纹（FNV-1A，8 位十六进制）
	Text   string // 报文原文
}

package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"it-ops-tookits/internal/proc"
	"it-ops-tookits/internal/tool"
)

// ---------- 插件描述符 DTO（与 tool 包结构对应，JSON 字段名一致） ----------

// DescriptorDTO 插件通过 descriptor 方法返回的描述符。
type DescriptorDTO struct {
	ID      string      `json:"id"`
	Group   string      `json:"group"`
	Name    string      `json:"name"`
	Icon    string      `json:"icon"`
	Kind    string      `json:"kind"`
	Pages   []PageDTO   `json:"pages"`
	Actions []ActionDTO `json:"actions"`
}

type PageDTO struct {
	ID    string    `json:"id"`
	Title string    `json:"title"`
	Views []ViewDTO `json:"views"`
}

type ViewDTO struct {
	ID    string    `json:"id"`
	Kind  string    `json:"kind"`
	Title string    `json:"title"`
	Form  *FormDTO  `json:"form,omitempty"`
	Table *TableDTO `json:"table,omitempty"`
	Log   *LogDTO   `json:"log,omitempty"`
}

type FormDTO struct {
	Fields  []FieldDTO  `json:"fields"`
	Buttons []ButtonDTO `json:"buttons,omitempty"`
	Note    string      `json:"note,omitempty"`
}

type FieldDTO struct {
	Key         string   `json:"key"`
	Label       string   `json:"label"`
	Kind        string   `json:"kind"`
	Placeholder string   `json:"placeholder,omitempty"`
	Hint        string   `json:"hint,omitempty"`
	Default     string   `json:"default,omitempty"`
	Options     []string `json:"options,omitempty"`
}

type ButtonDTO struct {
	ActionID string `json:"actionId"`
	Label    string `json:"label"`
	Danger   bool   `json:"danger,omitempty"`
	Primary  bool   `json:"primary,omitempty"`
}

type TableDTO struct {
	Columns  []ColumnDTO `json:"columns"`
	PageSize int         `json:"pageSize,omitempty"`
	Empty    string      `json:"empty,omitempty"`
}

type ColumnDTO struct {
	Title string  `json:"title"`
	Width float32 `json:"width,omitempty"`
	Align string  `json:"align,omitempty"`
}

type ActionDTO struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	PageID      string `json:"pageId,omitempty"`
	LongRunning bool   `json:"longRunning,omitempty"`
}

type LogDTO struct {
	Title string `json:"title,omitempty"`
}

// descriptor → tool.Descriptor 转换（Kind 强制为 plugin，分组强制为 plugins）。
func (d *DescriptorDTO) toToolDescriptor() tool.Descriptor {
	out := tool.Descriptor{
		ID:    d.ID,
		Group: tool.GroupPlugins,
		Name:  d.Name,
		Icon:  d.Icon,
		Kind:  "plugin",
	}
	for _, pg := range d.Pages {
		tp := tool.Page{ID: pg.ID, Title: pg.Title}
		for _, v := range pg.Views {
			tv := tool.ViewSpec{ID: v.ID, Kind: v.Kind, Title: v.Title}
			switch v.Kind {
			case tool.ViewForm:
				f := &tool.FormSpec{Note: ""}
				if v.Form != nil {
					f.Note = v.Form.Note
					for _, fd := range v.Form.Fields {
						f.Fields = append(f.Fields, tool.Field{
							Key: fd.Key, Label: fd.Label, Kind: fd.Kind, Placeholder: fd.Placeholder,
							Hint: fd.Hint, Default: fd.Default, Options: fd.Options,
						})
					}
					for _, b := range v.Form.Buttons {
						f.Buttons = append(f.Buttons, tool.Button{ActionID: b.ActionID, Label: b.Label, Danger: b.Danger, Primary: b.Primary})
					}
				}
				tv.Form = f
			case tool.ViewTable:
				tv.Table = &tool.TableSpec{PageSize: 50}
				if v.Table != nil {
					if v.Table.PageSize > 0 {
						tv.Table.PageSize = v.Table.PageSize
					}
					tv.Table.Empty = v.Table.Empty
					for _, c := range v.Table.Columns {
						tv.Table.Columns = append(tv.Table.Columns, tool.Column{Title: c.Title, Width: c.Width, Align: c.Align})
					}
				}
			case tool.ViewLog:
				tv.Log = &tool.LogSpec{}
				if v.Log != nil {
					tv.Log.Title = v.Log.Title
				}
			}
			tp.Views = append(tp.Views, tv)
		}
		out.Pages = append(out.Pages, tp)
	}
	return out
}

// ---------- 运行时 ----------

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResp struct {
	Result json.RawMessage
	Error  *rpcError
}

// Runtime 是一个已启动的插件进程（stdio NDJSON JSON-RPC 宿主端）。
type Runtime struct {
	name string
	dir  string
	p    *proc.Proc

	mu      sync.Mutex
	nextID  int
	pending map[int]chan rpcResp

	curMu   sync.Mutex
	curSink tool.Sink

	closed    chan struct{}
	closeOnce sync.Once
}

// StartRuntime 启动插件入口进程并完成 descriptor 握手。
func StartRuntime(name, dir string, m *Manifest) (*Runtime, *DescriptorDTO, error) {
	entry, err := m.EntrypointFor(dir)
	if err != nil {
		return nil, nil, err
	}
	rt := &Runtime{name: name, dir: dir, pending: map[int]chan rpcResp{}, closed: make(chan struct{})}
	p, err := proc.Start(context.Background(), proc.Options{Program: entry, Dir: dir}, rt.onEvent)
	if err != nil {
		return nil, nil, err
	}
	rt.p = p
	go func() {
		_ = p.Wait()
		rt.markClosed()
	}()
	desc, err := rt.descriptor()
	if err != nil {
		rt.Stop()
		return nil, nil, fmt.Errorf("descriptor 握手失败: %w", err)
	}
	if desc.ID == "" {
		desc.ID = name
	}
	if desc.Name == "" {
		desc.Name = name
	}
	if desc.Icon == "" {
		desc.Icon = "plugins"
	}
	if len(desc.Pages) == 0 {
		rt.Stop()
		return nil, nil, errors.New("插件 descriptor 未声明任何页面")
	}
	return rt, desc, nil
}

// markClosed 关闭运行时并让所有等待中的请求立即失败。
func (rt *Runtime) markClosed() {
	rt.closeOnce.Do(func() {
		close(rt.closed)
		rt.mu.Lock()
		for id, ch := range rt.pending {
			select {
			case ch <- rpcResp{Error: &rpcError{Message: "插件进程已退出"}}:
			default:
			}
			delete(rt.pending, id)
		}
		rt.mu.Unlock()
	})
}

// onEvent 处理插件进程 stdout 的每一行（reader goroutine 中执行）。
func (rt *Runtime) onEvent(ev proc.Event) {
	// 响应：有 id 且没有 method
	if idv, hasID := ev["id"]; hasID {
		if _, hasMethod := ev["method"]; !hasMethod {
			id := -1
			if f, ok := idv.(float64); ok {
				id = int(f)
			}
			resp := rpcResp{}
			if res, ok := ev["result"]; ok {
				b, _ := json.Marshal(res)
				resp.Result = b
			}
			if e, ok := ev["error"].(map[string]any); ok {
				resp.Error = &rpcError{Message: fmt.Sprint(e["message"])}
			}
			rt.mu.Lock()
			ch := rt.pending[id]
			delete(rt.pending, id)
			rt.mu.Unlock()
			if ch != nil {
				select {
				case ch <- resp:
				default:
				}
			}
			return
		}
	}
	// 通知：method 通知
	method, ok := ev["method"].(string)
	if !ok {
		return
	}
	params, _ := ev["params"].(map[string]any)
	rt.curMu.Lock()
	sink := rt.curSink
	rt.curMu.Unlock()
	if sink == nil {
		return
	}
	switch method {
	case "log":
		sink.Log(strParam(params, "level"), strParam(params, "line"))
	case "table":
		cols, rows := tableParams(params)
		sink.Table(cols, rows)
	case "progress":
		sink.Progress(int(numParam(params, "cur")), int(numParam(params, "total")))
	}
}

// call 发送一个 JSON-RPC 请求并等待响应；timeout<=0 表示不设超时（靠进程退出/上下文结束）。
func (rt *Runtime) call(method string, params any, timeout time.Duration) (json.RawMessage, error) {
	select {
	case <-rt.closed:
		return nil, errors.New("插件进程已退出")
	default:
	}
	rt.mu.Lock()
	rt.nextID++
	id := rt.nextID
	ch := make(chan rpcResp, 1)
	rt.pending[id] = ch
	rt.mu.Unlock()

	msg := map[string]any{"jsonrpc": "2.0", "id": id, "method": method}
	if params != nil {
		msg["params"] = params
	}
	if err := rt.p.SendJSON(msg); err != nil {
		rt.removePending(id)
		select {
		case <-rt.closed:
			return nil, errors.New("插件进程已退出")
		default:
		}
		return nil, fmt.Errorf("向插件发送请求失败: %w", err)
	}
	var timer <-chan time.Time
	if timeout > 0 {
		t := time.NewTimer(timeout)
		defer t.Stop()
		timer = t.C
	}
	select {
	case resp := <-ch:
		if resp.Error != nil {
			return nil, errors.New(resp.Error.Message)
		}
		return resp.Result, nil
	case <-rt.closed:
		rt.removePending(id)
		return nil, errors.New("插件进程已退出")
	case <-timer:
		rt.removePending(id)
		return nil, errors.New("插件响应超时")
	}
}

func (rt *Runtime) removePending(id int) {
	rt.mu.Lock()
	delete(rt.pending, id)
	rt.mu.Unlock()
}

// descriptor 发起 descriptor 握手请求。
func (rt *Runtime) descriptor() (*DescriptorDTO, error) {
	raw, err := rt.call("descriptor", nil, 15*time.Second)
	if err != nil {
		return nil, err
	}
	var d DescriptorDTO
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, fmt.Errorf("解析 descriptor 失败: %w", err)
	}
	return &d, nil
}

// Invoke 调用插件动作：通知直译为 sink 调用，最终响应决定成功/失败。
func (rt *Runtime) Invoke(action string, args map[string]any, sink tool.Sink) error {
	rt.curMu.Lock()
	rt.curSink = sink
	rt.curMu.Unlock()
	defer func() {
		rt.curMu.Lock()
		if rt.curSink == sink {
			rt.curSink = nil
		}
		rt.curMu.Unlock()
	}()
	raw, err := rt.call("invoke", map[string]any{"action": action, "args": args}, 0)
	if err != nil {
		return err
	}
	// 兼容 result: {"ok":false,"error":"..."}
	var res struct {
		OK    *bool  `json:"ok"`
		Error string `json:"error"`
	}
	if len(raw) > 0 && json.Unmarshal(raw, &res) == nil {
		if res.OK != nil && !*res.OK {
			if res.Error != "" {
				return errors.New(res.Error)
			}
			return errors.New("插件报告执行失败")
		}
	}
	return nil
}

// Stop 停止插件进程（先关 stdin 再杀进程树）。
func (rt *Runtime) Stop() {
	if rt.p != nil {
		rt.p.CloseStdin()
		_ = rt.p.Stop()
	}
}

// Alive 返回插件进程是否仍在运行。
func (rt *Runtime) Alive() bool {
	select {
	case <-rt.closed:
		return false
	default:
		return true
	}
}

// ---------- 参数辅助 ----------

func strParam(m map[string]any, k string) string {
	if m == nil {
		return ""
	}
	if v, ok := m[k].(string); ok {
		return v
	}
	return ""
}

func numParam(m map[string]any, k string) float64 {
	if m == nil {
		return 0
	}
	if v, ok := m[k].(float64); ok {
		return v
	}
	return 0
}

func tableParams(params map[string]any) ([]string, [][]string) {
	var cols []string
	if cs, ok := params["cols"].([]any); ok {
		for _, c := range cs {
			cols = append(cols, fmt.Sprint(c))
		}
	}
	var rows [][]string
	if rs, ok := params["rows"].([]any); ok {
		for _, r := range rs {
			var row []string
			if ra, ok := r.([]any); ok {
				for _, c := range ra {
					row = append(row, fmt.Sprint(c))
				}
			}
			rows = append(rows, row)
		}
	}
	return cols, rows
}

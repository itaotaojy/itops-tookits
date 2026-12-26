// fakeplugin 是 internal/plugin 测试用的替身插件（stdio NDJSON JSON-RPC 协议 v1）。
// 行为由插件目录下 mode.txt 控制：
//
//	（缺省）  正常模式：descriptor + invoke 的 run / fail / crash / 未知动作
//	crash     进程启动后立刻退出（模拟握手前崩溃）
//	nopages   返回不含任何页面的 descriptor（应被宿主拒绝）
package main

import (
	"bufio"
	"encoding/json"
	"os"
	"strings"
)

func readMode() string {
	b, err := os.ReadFile("mode.txt")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func out(v any) {
	b, _ := json.Marshal(v)
	_, _ = os.Stdout.Write(append(b, '\n'))
}

type request struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

func main() {
	switch readMode() {
	case "crash":
		os.Exit(3)
	case "nopages":
		r := bufio.NewReader(os.Stdin)
		line, _ := r.ReadString('\n')
		var req request
		_ = json.Unmarshal([]byte(strings.TrimSpace(line)), &req)
		out(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"id": "fake-tool", "name": "Fake", "pages": []any{}}})
		os.Exit(0)
	}

	r := bufio.NewReader(os.Stdin)
	for {
		line, err := r.ReadString('\n')
		if s := strings.TrimSpace(line); s != "" {
			var req request
			if json.Unmarshal([]byte(s), &req) == nil {
				switch req.Method {
				case "descriptor":
					out(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{
						"id": "fake-tool", "name": "Fake 插件", "icon": "ping", "kind": "plugin",
						"pages": []any{map[string]any{"id": "main", "title": "Fake", "views": []any{
							map[string]any{"id": "f", "kind": "form", "title": "表单", "form": map[string]any{
								"fields":  []any{map[string]any{"key": "arg", "label": "参数", "kind": "text", "default": "x"}},
								"buttons": []any{map[string]any{"actionId": "run", "label": "运行", "primary": true}},
							}},
							map[string]any{"id": "t", "kind": "table", "title": "结果", "table": map[string]any{
								"columns": []any{map[string]any{"title": "A"}, map[string]any{"title": "B"}},
							}},
							map[string]any{"id": "l", "kind": "log", "title": "日志", "log": map[string]any{"title": "日志"}},
						}}},
						"actions": []any{
							map[string]any{"id": "run", "label": "运行"},
							map[string]any{"id": "fail", "label": "失败"},
							map[string]any{"id": "crash", "label": "崩溃"},
						},
					}})
				case "invoke":
					var p struct {
						Action string         `json:"action"`
						Args   map[string]any `json:"args"`
					}
					_ = json.Unmarshal(req.Params, &p)
					switch p.Action {
					case "run":
						out(map[string]any{"jsonrpc": "2.0", "method": "log", "params": map[string]any{"level": "info", "line": "hello from fake"}})
						out(map[string]any{"jsonrpc": "2.0", "method": "progress", "params": map[string]any{"cur": 1, "total": 2}})
						out(map[string]any{"jsonrpc": "2.0", "method": "table", "params": map[string]any{
							"cols": []string{"A", "B"}, "rows": [][]string{{"a1", "b1"}, {"a2", "b2"}},
						}})
						out(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"ok": true}})
					case "fail":
						out(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"ok": false, "error": "boom"}})
					case "crash":
						os.Exit(7)
					default:
						out(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32601, "message": "未知动作: " + p.Action}})
					}
				case "stop":
					// 忽略
				default:
					if len(req.ID) > 0 {
						out(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32601, "message": "unknown method"}})
					}
				}
			}
		}
		if err != nil {
			return
		}
	}
}
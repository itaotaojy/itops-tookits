// ping-batch —— IT Ops Toolkit 示例插件（独立可执行程序，stdio NDJSON JSON-RPC 协议 v1）。
//
// 功能：批量 Ping（每行一个目标主机），通过通知推送日志/进度/结果表格，最后返回 {"ok":true}。
//
// 协议（每行一条 JSON）：
//
//	宿主→插件  {"jsonrpc":"2.0","id":1,"method":"descriptor"}
//	          {"jsonrpc":"2.0","id":2,"method":"invoke","params":{"action":"run","args":{"hosts":"127.0.0.1\n...","count":"2","timeout_ms":"1000"}}}
//	          {"jsonrpc":"2.0","method":"stop","params":{"action":"run"}}
//	插件→宿主  {"jsonrpc":"2.0","id":1,"result":{...descriptor...}}
//	          {"jsonrpc":"2.0","method":"log","params":{"level":"info","line":"..."}}
//	          {"jsonrpc":"2.0","method":"table","params":{"cols":[...],"rows":[[...]]}}
//	          {"jsonrpc":"2.0","method":"progress","params":{"cur":1,"total":3}}
//	          {"jsonrpc":"2.0","id":2,"result":{"ok":true}}
//
// 构建：go build -o bin/ping-batch.exe ./cmd/demo-ping（或 package.ps1）
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

// ---------- 协议报文 ----------

type rpcRequest struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

var outMu sync.Mutex

func writeLine(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	outMu.Lock()
	_, _ = os.Stdout.Write(append(b, '\n'))
	outMu.Unlock()
}

func respond(id json.RawMessage, result any) {
	writeLine(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(id), "result": result})
}

func respondError(id json.RawMessage, code int, msg string) {
	writeLine(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(id), "error": rpcError{Code: code, Message: msg}})
}

func notify(method string, params any) {
	writeLine(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

func logf(level, format string, args ...any) {
	notify("log", map[string]any{"level": level, "line": fmt.Sprintf(format, args...)})
}

// ---------- descriptor ----------

func descriptor() map[string]any {
	return map[string]any{
		"id":    "ping-batch",
		"group": "plugins",
		"name":  "批量 Ping",
		"icon":  "ping",
		"kind":  "plugin",
		"pages": []any{
			map[string]any{
				"id":    "main",
				"title": "批量 Ping",
				"views": []any{
					map[string]any{
						"id": "ping-form", "kind": "form", "title": "探测配置",
						"form": map[string]any{
							"note": "示例插件：独立可执行程序通过 stdio JSON-RPC 提供工具。填写目标主机（每行一个），点击「开始 Ping」后由插件调用系统 ping 命令并推送结果表格。",
							"fields": []any{
								map[string]any{"key": "hosts", "label": "目标主机（每行一个）", "kind": "textarea", "placeholder": "127.0.0.1\n8.8.8.8", "default": "127.0.0.1"},
								map[string]any{"key": "count", "label": "每个主机 Ping 次数", "kind": "text", "default": "2"},
								map[string]any{"key": "timeout_ms", "label": "单次超时（毫秒）", "kind": "text", "default": "1000"},
							},
							"buttons": []any{
								map[string]any{"actionId": "run", "label": "开始 Ping", "primary": true},
							},
						},
					},
					map[string]any{
						"id": "ping-table", "kind": "table", "title": "探测结果",
						"table": map[string]any{
							"pageSize": 20,
							"empty":    "（尚未运行；填写目标主机后点击「开始 Ping」）",
							"columns": []any{
								map[string]any{"title": "主机", "width": 180},
								map[string]any{"title": "状态", "width": 100},
								map[string]any{"title": "平均 RTT(ms)", "width": 110},
								map[string]any{"title": "最小(ms)", "width": 90},
								map[string]any{"title": "最大(ms)", "width": 90},
								map[string]any{"title": "丢包率"},
							},
						},
					},
					map[string]any{"id": "ping-log", "kind": "log", "title": "Ping 日志", "log": map[string]any{"title": "Ping 日志"}},
				},
			},
		},
		"actions": []any{
			map[string]any{"id": "run", "label": "开始 Ping", "pageId": "main", "longRunning": true},
		},
	}
}

// ---------- Ping 实现 ----------

// rttRe 同时匹配英文 "time=12ms / time<1ms" 与中文 "时间=12ms / 时间<1ms"，以及 "time=0.045 ms"。
var rttRe = regexp.MustCompile(`(?i)(?:time|时间)\s*[=<]\s*([\d.]+)\s*ms`)

// decodeOutput 把系统 ping 的输出转为 UTF-8。
// 中文 Windows 下 ping 输出为 GBK/cp936（例如「时间<1ms」的 GBK 字节不是合法 UTF-8），
// 若不转码，"时间" 关键字无法匹配，回包会被误判为不可达。
func decodeOutput(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	if out, err := simplifiedchinese.GBK.NewDecoder().Bytes(b); err == nil {
		return string(out)
	}
	return strings.ToValidUTF8(string(b), "?")
}

type pingResult struct {
	Host    string
	Sent    int
	Recv    int
	Samples []float64
	Err     string
}

func parseHosts(s string) []string {
	var out []string
	seen := map[string]bool{}
	for _, line := range strings.Split(s, "\n") {
		h := strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if h == "" || strings.HasPrefix(h, "#") || seen[h] {
			continue
		}
		seen[h] = true
		out = append(out, h)
	}
	return out
}

// pingOnce 对单个主机执行系统 ping 命令并解析回包 RTT。
func pingOnce(host string, count, timeoutMs int) pingResult {
	res := pingResult{Host: host, Sent: count}
	var cmd *exec.Cmd
	var ctx context.Context
	var cancel context.CancelFunc
	total := time.Duration(count)*time.Duration(timeoutMs)*time.Millisecond + 3*time.Second
	ctx, cancel = context.WithTimeout(context.Background(), total)
	defer cancel()
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "ping", "-n", strconv.Itoa(count), "-w", strconv.Itoa(timeoutMs), host)
	} else {
		// 非 Windows：-W 为秒（向上取整，至少 1 秒）
		sec := (timeoutMs + 999) / 1000
		if sec < 1 {
			sec = 1
		}
		cmd = exec.CommandContext(ctx, "ping", "-c", strconv.Itoa(count), "-W", strconv.Itoa(sec), host)
	}
	raw, err := cmd.CombinedOutput()
	if err != nil {
		if _, ok := err.(*exec.Error); ok {
			res.Err = "无法执行系统 ping 命令: " + err.Error()
			return res
		}
		// 非零退出通常是「目标不可达 / 全部丢包」，继续解析输出
	}
	out := decodeOutput(raw)
	for _, m := range rttRe.FindAllStringSubmatch(out, -1) {
		if v, e := strconv.ParseFloat(m[1], 64); e == nil {
			res.Samples = append(res.Samples, v)
		}
	}
	res.Recv = len(res.Samples)
	if res.Recv > count {
		res.Recv = count
	}
	return res
}

func round2(v float64) string {
	r := math.Round(v*100) / 100
	return strconv.FormatFloat(r, 'f', -1, 64)
}

func tableRow(r pingResult) []string {
	if r.Recv == 0 {
		loss := int(math.Round(float64(r.Sent-r.Recv) / float64(maxInt(r.Sent, 1)) * 100))
		if r.Err != "" {
			return []string{r.Host, "失败", "-", "-", "-", fmt.Sprintf("%d%%", loss)}
		}
		return []string{r.Host, "不可达", "-", "-", "-", fmt.Sprintf("%d%%", loss)}
	}
	minV, maxV, sum := r.Samples[0], r.Samples[0], 0.0
	for _, s := range r.Samples {
		if s < minV {
			minV = s
		}
		if s > maxV {
			maxV = s
		}
		sum += s
	}
	loss := int(math.Round(float64(r.Sent-r.Recv) / float64(maxInt(r.Sent, 1)) * 100))
	return []string{r.Host, "在线", round2(sum / float64(r.Recv)), round2(minV), round2(maxV), fmt.Sprintf("%d%%", loss)}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// ---------- invoke ----------

type invokeParams struct {
	Action string         `json:"action"`
	Args   map[string]any `json:"args"`
}

func strArg(args map[string]any, key, def string) string {
	if v, ok := args[key]; ok {
		if s, ok := v.(string); ok {
			return s
		}
		return fmt.Sprint(v)
	}
	return def
}

func intArg(args map[string]any, key string, def int) int {
	s := strings.TrimSpace(strArg(args, key, ""))
	if s == "" {
		return def
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return n
}

func handleInvoke(id json.RawMessage, rawParams json.RawMessage) {
	var p invokeParams
	if err := json.Unmarshal(rawParams, &p); err != nil {
		respondError(id, -32602, "params 非法: "+err.Error())
		return
	}
	if p.Action != "run" {
		respondError(id, -32601, "未知动作: "+p.Action)
		return
	}
	hosts := parseHosts(strArg(p.Args, "hosts", ""))
	if len(hosts) == 0 {
		respond(id, map[string]any{"ok": false, "error": "请至少填写一个目标主机（每行一个）"})
		return
	}
	if len(hosts) > 64 {
		respond(id, map[string]any{"ok": false, "error": fmt.Sprintf("一次最多 64 个主机（当前 %d 个）", len(hosts))})
		return
	}
	count := intArg(p.Args, "count", 2)
	if count < 1 || count > 20 {
		count = 2
	}
	timeoutMs := intArg(p.Args, "timeout_ms", 1000)
	if timeoutMs < 100 || timeoutMs > 10000 {
		timeoutMs = 1000
	}
	logf("info", "开始批量 Ping：%d 个主机，每个 %d 次，单次超时 %dms", len(hosts), count, timeoutMs)

	rows := make([][]string, 0, len(hosts))
	online := 0
	for i, h := range hosts {
		r := pingOnce(h, count, timeoutMs)
		if r.Err != "" {
			logf("error", "%s: %s", h, r.Err)
		} else if r.Recv > 0 {
			online++
			logf("ok", "%s: 收到 %d/%d，平均 %sms", h, r.Recv, r.Sent, func() string {
				sum := 0.0
				for _, s := range r.Samples {
					sum += s
				}
				return round2(sum / float64(len(r.Samples)))
			}())
		} else {
			logf("warn", "%s: 无响应（丢包 100%%）", h)
		}
		rows = append(rows, tableRow(r))
		notify("progress", map[string]any{"cur": i + 1, "total": len(hosts)})
	}
	notify("table", map[string]any{
		"cols": []string{"主机", "状态", "平均 RTT(ms)", "最小(ms)", "最大(ms)", "丢包率"},
		"rows": rows,
	})
	logf("info", "批量 Ping 完成：%d/%d 在线", online, len(hosts))
	respond(id, map[string]any{"ok": true})
}

// ---------- 主循环 ----------

func main() {
	reader := bufio.NewReaderSize(os.Stdin, 1<<20)
	for {
		line, err := reader.ReadBytes('\n')
		if trimmed := strings.TrimSpace(string(line)); trimmed != "" {
			var req rpcRequest
			if jerr := json.Unmarshal([]byte(trimmed), &req); jerr != nil {
				logf("warn", "无法解析的请求行: %v", jerr)
			} else {
				isNotification := len(req.ID) == 0 || string(req.ID) == "null"
				switch req.Method {
				case "descriptor":
					if !isNotification {
						respond(req.ID, descriptor())
					}
				case "invoke":
					handleInvoke(req.ID, req.Params)
				case "stop":
					// 宿主请求停止当前动作：本插件动作是同步短任务，忽略即可
				default:
					if !isNotification {
						respondError(req.ID, -32601, "未知方法: "+req.Method)
					}
				}
			}
		}
		if err != nil {
			return // EOF / 读错误 → 退出
		}
	}
}

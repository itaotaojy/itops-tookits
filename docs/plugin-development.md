# IT Ops Toolkit 插件开发指引（协议 v1）

> 适用对象：想给 IT Ops Toolkit 增加新工具（Syslog 扩展、IPMI 扩展、巡检脚本、批量命令……）的开发者，以及协助开发的 AI Agent。
> 可运行蓝本：`cmd\demo-ping\main.go`（Go 标准库 + 模块内 `x/text` 解码 GBK 中文 ping 输出），成品示例：`examples\ping-batch\`。

---

## 1. 插件是什么

插件是一个**独立可执行程序** + 一份 `plugin.yaml` 清单：

- 宿主（IT Ops Toolkit）启动时读取 `<项目根>\plugins\plugins.lock.yaml`，把其中列出的插件作为子进程拉起（**工作目录 = 插件目录**），通过 **stdin/stdout 每行一条 JSON（NDJSON）** 的 JSON-RPC 2.0 协议通信。
- 握手：宿主发 `descriptor`，插件返回页面描述（表单 / 表格 / 日志）；宿主据此把工具注册进左侧导航「插件工具」分组，并用通用视图原语渲染。
- 运行：用户在表单点按钮 → 宿主发 `invoke`（带表单全部字段值 `args`）→ 插件边干活边用 `log` / `progress` / `table` 通知刷新界面 → 最后返回 `{"ok":true}` 或 `{"ok":false,"error":"..."}`。
- 插件**不画 UI**、不链接 MyGo；只能使用宿主提供的 4 种视图原语（form / table / log / tree）。

支持的语言不限（Go / Python / Rust / C#…），只要满足：

1. 有清单里声明的入口可执行文件（Windows 为 `.exe`）；
2. 进程从 **stdin 读请求、向 stdout 写响应/通知**，每行一条 UTF-8 JSON，**随时 flush**；
3. **不要把调试日志写到 stdout**（会破坏协议）；需要排查时写 stderr 或文件；
4. 读到 stdin EOF 或被 `stop` 时必须退出。

---

## 2. 目录与安装

```
examples\ping-batch\          ← 插件源目录（可拷走分发）
├── plugin.yaml               ← 必需：插件清单
└── bin\
    ├── ping-batch.exe            ← windows-amd64 入口
    └── ping-batch-linux-amd64    ← linux-amd64 入口
```

安装后宿主把它拷到 `<项目根>\plugins\<name>\` 并启动：

- 安装：界面「设置 → 插件管理」→ 输入源目录绝对路径 → 点「安装并启用」。
- 列表状态：`运行中`（已启用且进程存活）/ `已禁用` / 错误信息（清单非法、入口缺失、握手失败…）。
- 禁用：杀掉进程并从导航移除；重新启用：再次拉起。卸载：删除 `plugins\<name>\` 目录。
- 启用状态记录在 `<项目根>\plugins\plugins.lock.yaml`（`enabled: [name, ...]`），**请勿手工编辑**；程序退出/异常崩溃后由下次启动的 `LoadEnabled` 自动拉起。

**安装约束（`internal\plugin\manager.go`）**

| 约束 | 值 / 行为 |
| --- | --- |
| 源目录要求 | 必须含 `plugin.yaml`，清单通过校验 |
| 目录名 = 清单 `name` | 不一致直接拒绝启用（`插件目录名 "x" 与清单 name "y" 不一致`） |
| 与内置工具重名 | 拒绝（保留名：`mib-parse` / `snmp-mock` / `syslog-parse` / `syslog-send` / `ipmi-parse` / `ipmi-mock`） |
| 重复安装 | 已存在同名目录则报错，需先卸载（不支持覆盖升级） |
| 文件数上限 | 500 |
| 体积上限 | 200 MB |
| 入口存在性 | `entrypoint[当前平台键]` 对应文件必须存在 |
| 握手超时 | 15 秒内必须返回 `descriptor`，否则启动失败 |
| 清单校验（`manifest.go`） | `apiVersion`、`kind`、`name` 正则、semver、`description` ≤120 字、`runtime`、`protocolVersion`、`entrypoint` 必须是插件目录内相对路径（禁绝对路径 / `..` / 盘符）、`permissions` 白名单 |

---

## 3. `plugin.yaml` 清单

```yaml
apiVersion: itops.plugin/v1     # 固定
kind: tool                       # 固定（v1 只有工具型插件）
name: ping-batch                 # ^[a-z][a-z0-9-]{1,38}$，必须与安装目录名一致，成为工具 ID
version: 0.1.0                   # semver：^\d+\.\d+\.\d+([\-+].+)?$
description: 批量 Ping 示例插件：探测多个主机的连通性与 RTT，结果以表格展示   # ≤120 字
entrypoint:
  windows-amd64: bin/ping-batch.exe
  linux-amd64: bin/ping-batch-linux-amd64   # 当前平台键必须存在；键 = runtime.GOOS + "-" + runtime.GOARCH
runtime: stdio-jsonrpc           # 可省略，仅支持此值
protocolVersion: 1               # 可省略，默认 1，仅支持 1
permissions: [exec, network]     # 白名单：exec / network / fs-read / fs-write（声明用途，宿主据此说明风险）
```

说明：

- `entrypoint` 路径相对插件目录，禁止 `C:\...`、`/abs/...`、`..`。
- 宿主校验通过后**不看 `id`/`group`/`kind`**：工具 ID 强制取清单 `name`，分组强制「插件」，类型强制 `plugin`。

---

## 4. 通信协议（stdio NDJSON JSON-RPC 2.0）

### 4.1 报文格式

宿主 → 插件（每行一条，`id` 递增）：

```json
{"jsonrpc":"2.0","id":1,"method":"descriptor"}
{"jsonrpc":"2.0","id":2,"method":"invoke","params":{"action":"run","args":{"hosts":"127.0.0.1","count":"2","timeout_ms":"1000"}}}
{"jsonrpc":"2.0","method":"stop","params":{"action":"run"}}
```

插件 → 宿主：

```json
{"jsonrpc":"2.0","id":1,"result":{"id":"ping-batch","name":"批量 Ping","icon":"ping","pages":[...],"actions":[...]}}
{"jsonrpc":"2.0","method":"log","params":{"level":"info","line":"开始批量 Ping：1 个主机"}}
{"jsonrpc":"2.0","method":"progress","params":{"cur":1,"total":1}}
{"jsonrpc":"2.0","method":"table","params":{"cols":["主机","状态"],"rows":[["127.0.0.1","在线"]]}}
{"jsonrpc":"2.0","id":2,"result":{"ok":true}}
```

| 方法 | 方向 | 说明 |
| --- | --- | --- |
| `descriptor` | 宿主→插件（请求） | 启动后握手一次，15s 超时 |
| `invoke` | 宿主→插件（请求） | `params: {action:<动作ID>, args:<表单全部字段，值为 string>}`；**无超时**，用户点「停止」时宿主会杀进程树 |
| `stop` | 宿主→插件（通知，无 id） | 停止当前动作；宿主随后会 CloseStdin 并杀进程树，插件可忽略（demo-ping 即忽略），优雅退出更好 |
| `log` | 插件→宿主（通知） | `level`: `info` / `ok` / `warn` / `error`（其他值按 info 显示）；`line`: 文本 |
| `progress` | 插件→宿主（通知） | `cur` / `total`（数字） |
| `table` | 插件→宿主（通知） | `cols: []string`、`rows: [][]string`；**整表替换**该工具表格视图的数据（重新发送即刷新） |

响应规则：

- 成功：`{"jsonrpc":"2.0","id":<同请求>,"result":{...}}`。`invoke` 的 result 为 `{"ok":true}`；若为 `{"ok":false,"error":"原因"}` 宿主把它当作用户可见的错误 toast；空 result 也算成功。
- 失败：`{"jsonrpc":"2.0","id":<同请求>,"error":{"code":-32602,"message":"..."}}`，message 直接显示给用户（中文）。
- 未知动作 / 未知方法：返回 `error`（参考 demo-ping：`-32601`）。
- 并发：同一插件进程**同一时刻只会有一个 invoke 在跑**（界面按钮运行期间禁用），但 `log`/`progress`/`table` 通知可与 `invoke` 交错，写 stdout 请加锁（demo-ping 的 `outMu`）。
- 进程退出：宿主会把等待中的请求立即判失败（`插件进程已退出`），界面提供「刷新 / 重新启用」。

### 4.2 `descriptor` 返回结构（DTO 全字段）

字段名与 `internal\plugin\runtime.go` 的 `DescriptorDTO` 一一对应（JSON camelCase）：

```jsonc
{
  "id": "ping-batch",            // 可省略，宿主强制=清单 name
  "name": "批量 Ping",           // 导航与页面标题里显示的名字
  "icon": "ping",                // 可选：mib | syslog | ipmi | snmp | send | ping | plugins（缺省 plugins；未知值显示 🧰）
  "pages": [                     // 至少 1 个页面；每个页面 = 一组视图，垂直排布
    {
      "id": "main",
      "title": "批量 Ping",       // 页面标题（可选，用工具名兜底）
      "views": [
        {
          "id": "ping-form", "kind": "form", "title": "探测配置",
          "form": {
            "note": "可选说明文字（显示在表单顶部）",
            "fields": [
              {"key": "hosts", "label": "目标主机（每行一个）", "kind": "textarea",
               "placeholder": "127.0.0.1\n8.8.8.8", "default": "127.0.0.1", "hint": "", "options": []},
              {"key": "count", "label": "每个主机 Ping 次数", "kind": "text", "default": "2"},
              {"key": "timeout_ms", "label": "单次超时（毫秒）", "kind": "text", "default": "1000"}
            ],
            "buttons": [
              {"actionId": "run", "label": "开始 Ping", "primary": true, "danger": false}
            ]
          }
        },
        {
          "id": "ping-table", "kind": "table", "title": "探测结果",
          "table": {
            "pageSize": 20,          // 每页行数（缺省 50）
            "empty": "（尚未运行）",   // 无数据时的占位文案
            "columns": [
              {"title": "主机", "width": 180, "align": ""},
              {"title": "状态", "width": 100},
              {"title": "平均 RTT(ms)", "width": 110},
              {"title": "最小(ms)", "width": 90},
              {"title": "最大(ms)", "width": 90},
              {"title": "丢包率"}
            ]
          }
        },
        {"id": "ping-log", "kind": "log", "title": "Ping 日志", "log": {"title": "Ping 日志"}}
      ]
    }
  ],
  "actions": [
    {"id": "run", "label": "开始 Ping", "pageId": "main", "longRunning": true}
  ]
}
```

视图 `kind` 取值：

| kind | 必填子对象 | 作用 |
| --- | --- | --- |
| `form` | `form.fields` | 输入表单；字段值通过 `invoke.params.args` 以**字符串**传入（`bool` → `"true"`/`"false"`，`enum` → 选中项文本，`int` → 数字字符串）。`form.buttons` 里的 `actionId` 必须能在 `actions` 里找到。 |
| `table` | `table.columns` | 数据表格（宿主自动分页）。数据由插件发 `table` 通知整表替换；列数建议与 `columns` 对齐。 |
| `log` | 可省略 `log` | 滚动日志（宿主自动截断最近 2000 行），接收 `log` 通知。 |
| `tree` | （预留） | v1 插件协议没有树数据通知，请勿声明（宿主内置工具才用树视图）。 |

字段 `kind` 取值：`text` / `int` / `bool` / `enum` / `textarea` / `password`。`enum` 需在 `options` 给出候选项（`optionsFn` 不支持在插件中使用）。

动作 `actions`：

- `id`：也是 `invoke.params.action` 的值（**约定主按钮用 `run`**，但可任意命名，例如 `probe` / `export`；demo-ping 只有 `run`）。
- `label`：按钮/tooltip 文案（缺省用 id）。
- `pageId`：可选，关联页面。
- `longRunning: true`：长任务；运行期间界面显示运行态、可以停止；`false`/省略：同步短任务，完成后 toast。
- 未声明 `actions` 时，宿主兜底提供一个 `run`（label「运行」）。

### 4.3 交互时序（demo-ping 实际流程）

```
宿主                                插件进程（cwd = plugins\ping-batch）
 │── descriptor ─────────────────────▶│
 │◀──────────────── result(descriptor)│
 │  （注册进导航「插件工具 / 批量 Ping」）  │
 │  用户填 hosts=127.0.0.1 点「开始 Ping」
 │── invoke {action:"run", args:{...}}▶│
 │◀─────── log  "开始批量 Ping：1 个主机"│
 │◀─────── progress {cur:1,total:1}    │
 │◀─────── table {cols, rows}          │
 │◀─────── log  "批量 Ping 完成：1/1 在线"│
 │◀──────────────── result {"ok":true} │
 │  （toast「批量 Ping 完成」，表格/日志刷新）
 │── stop / CloseStdin（禁用或退出）───▶│  （插件忽略 stop，读到 EOF 退出）
```

`invoke` 参数约定：

- `args` 为**表单所有字段当前值的字符串映射**（key = 字段 `key`）。插件自行解析（demo-ping 的 `intArg` 把字符串转 int，非法则回退默认值并夹取范围）。
- 业务校验失败时**不要**用 `error` 字段报错，推荐 `result: {"ok":false,"error":"请至少填写一个目标主机"}`，这样用户看到的是友好提示而不是协议错误。
- 插件自行控制并发度、超时与上限（demo-ping：最多 64 个主机、1–20 次 ping、100–10000ms）。

---

## 5. 最小实现（Go 标准库，约 80 行）

```go
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
)

var outMu sync.Mutex

func write(v any) {
	b, _ := json.Marshal(v)
	outMu.Lock()
	_, _ = os.Stdout.Write(append(b, '\n'))
	outMu.Unlock()
}

func notify(method string, params any) {
	write(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

func main() {
	rd := bufio.NewReaderSize(os.Stdin, 1<<20)
	for {
		line, err := rd.ReadBytes('\n')
		s := strings.TrimSpace(string(line))
		if s != "" {
			var req struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
				Params json.RawMessage `json:"params"`
			}
			if json.Unmarshal([]byte(s), &req) == nil && len(req.ID) > 0 {
				switch req.Method {
				case "descriptor":
					write(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{
						"name": "Hello 工具", "icon": "plugins",
						"pages": []any{map[string]any{"id": "main", "title": "Hello 工具", "views": []any{
							map[string]any{"id": "f", "kind": "form", "title": "输入", "form": map[string]any{
								"fields": []any{map[string]any{"key": "text", "label": "内容", "kind": "text"}},
								"buttons": []any{map[string]any{"actionId": "echo", "label": "回显", "primary": true}},
							}},
							map[string]any{"id": "l", "kind": "log", "title": "日志"},
						}}},
						"actions": []any{map[string]any{"id": "echo", "label": "回显"}},
					}})
				case "invoke":
					var p struct {
						Action string            `json:"action"`
						Args   map[string]string `json:"args"`
					}
					_ = json.Unmarshal(req.Params, &p)
					if p.Action != "echo" {
						write(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32601, "message": "未知动作"}})
						continue
					}
					notify("log", map[string]any{"level": "info", "line": fmt.Sprintf("收到：%s", p.Args["text"])})
					write(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"ok": true}})
				}
			}
		}
		if err != nil {
			return // stdin EOF：宿主已关闭连接，退出
		}
	}
}
```

打包为插件：

```
examples\hello\
├── plugin.yaml        # name: hello（=目录名）
└── bin\hello.exe
```

> 注意：`args` 的值建议用 `map[string]string` 接收，避免值类型不一致导致反序列化失败；如果字段可能缺失，用 `map[string]any` + 类型断言更稳。

Windows 下如需隐藏控制台窗口，构建时加 `-ldflags "-H windowsgui"`。

---

## 6. 调试与测试

### 6.1 手工管道调试（最快）

```powershell
cd it-ops-tookits
# 先看 descriptor 是否合法（必须是一行 JSON）
'{"jsonrpc":"2.0","id":1,"method":"descriptor"}' | .\examples\ping-batch\bin\ping-batch.exe
# 再跑一次 invoke
@'
{"jsonrpc":"2.0","id":1,"method":"descriptor"}
{"jsonrpc":"2.0","id":2,"method":"invoke","params":{"action":"run","args":{"hosts":"127.0.0.1","count":"1","timeout_ms":"1000"}}}
'@ | .\examples\ping-batch\bin\ping-batch.exe
# 期望输出最后一行：{"id":2,"jsonrpc":"2.0","result":{"ok":true}}
```

### 6.2 界面联调

1. `go run ./cmd/toolbox` 启动宿主；
2. 「设置 → 插件管理」填入插件源目录（如 `it-ops-tookits\examples\ping-batch`）→「安装并启用」；
3. 导航「插件工具」分组出现工具 → 进入 → 填表 → 点按钮 → 看表格/日志/toast；
4. 「禁用 / 卸载 / 刷新」验证生命周期。

### 6.3 自动化测试参考

`internal\plugin\plugin_test.go` 覆盖：清单校验 16 种非法用例、安装/重复安装拒绝/握手校验/运行/禁用/重启恢复/卸载、目录名不一致、保留名冲突、入口缺失、启动即崩、descriptor 无页面、`invoke` 语义（通知送达、`{"ok":false}` 转错误、未知动作、进程崩溃后调用报「插件进程已退出」）。新增插件建议至少补一条像 `TestManagerLifecycleWithDemoPlugin` 的端到端用例。

---

## 7. 限制与常见错误

| 现象 | 原因 / 处理 |
| --- | --- |
| 安装报 `apiVersion 必须为 "itops.plugin/v1"` | 清单版本写错 |
| 安装报 `entrypoint 缺少当前平台键 "windows-amd64"` | `entrypoint` 键必须是 `windows-amd64` / `linux-amd64`（`GOOS-GOARCH`）
| 安装报 `entrypoint[windows-amd64] 必须是插件目录内的相对路径` | 写了绝对路径、盘符或 `..` |
| 启用失败 `descriptor 握手失败: 插件响应超时` | 插件没在 15s 内输出 descriptor 行；常见原因是把日志打到 stdout、忘了换行/flush |
| 启用失败 `插件 descriptor 未声明任何页面` | `pages` 为空数组 |
| 启用失败 `工具 ID "xxx" 与已有工具冲突` | 清单 `name` 与内置工具重名 |
| 运行后 toast 显示 `插件进程已退出` | 插件异常退出（panic / 未处理 EOF）；看 stderr 或插件日志 |
| 运行后提示 `未知动作: xxx` | `actions[].id` 与插件内部处理的 action 不一致 |
| 表格空白 | 没有发 `table` 通知，或 `cols`/`rows` 不是数组；表格在收到通知后整表替换 |
| 插件进程残留 | 宿主退出会 `StopAll` 杀进程树；若手工调试遗留，任务管理器结束即可 |

安全约定：

- 不要读取/写入插件目录以外的文件，除非确实需要并在 `permissions` 声明 `fs-read`/`fs-write`。
- 不要把令牌、口令写到日志（`log` 通知会进界面日志）。
- 插件在用户权限下运行，**没有沙箱**；安装前确认来源可信。

---

## 8. 宿主侧参考代码

| 位置 | 作用 |
| --- | --- |
| `internal\plugin\manifest.go` | 清单结构、校验规则、平台入口解析 |
| `internal\plugin\runtime.go` | 子进程启动、descriptor 握手、`call`/`Invoke`、通知→`tool.Sink` 翻译、DTO→`tool.Descriptor` 转换 |
| `internal\plugin\manager.go` | 安装（拷贝+限额）/启用/禁用/卸载/`LoadEnabled`/lock 文件 |
| `internal\tool\tool.go` | 宿主侧 Tool SPI（内置工具与插件共用同一套表单/表格/日志原语） |
| `internal\ui\toolhost.go`、`view_form.go` / `view_table.go` / `view_log.go` | 通用视图渲染与按钮 → 动作绑定 |
| `cmd\demo-ping\main.go` | 完整示例插件源码 |
| `examples\ping-batch\` | 示例插件成品（清单 + 双平台二进制） |
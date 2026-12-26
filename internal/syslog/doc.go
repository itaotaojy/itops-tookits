// Package syslog 是 Go 原生的 Syslog 引擎：解析（RFC3164/RFC5424）、模板 DSL、
// 报文编码与发送（UDP/TCP/TLS）全部在进程内完成，不再依赖 Python 子进程。
//
// 行业常见格式背景（供模板适配参考）：
//
//   - RFC 3164（BSD 传统格式，legacy）：<PRI>Mmm dd HH:MM:SS HOST TAG[pid]: MSG，
//     时间戳不带年份与时区，TAG 后可跟 [pid] 与冒号。
//   - RFC 5424（现行标准）：<PRI>VER TIMESTAMP HOSTNAME APP-NAME PROCID MSGID
//     STRUCTURED-DATA MSG，时间戳为 RFC3339，"-" 表示 NILVALUE，SD 为结构化数据。
//   - 传输映射：RFC 5426（UDP）、RFC 5425（TLS）、RFC 6587（TCP，换行/计帧）。
//   - 厂商变体：Cisco IOS 报文体多为 %FAC-SEV-MNEMONIC: 描述；CEF/LEEF 事件
//     以自有报文格式套在 syslog 头部之后。本引擎内置两类标准线格式，厂商变体
//     可通过模板 DSL（见 template.go）手动适配。
//
// 可插拔设计（SPI 注册表）：
//
//   - Parser：新的线格式解析器实现 Parser 并 RegisterParser 即可参与识别；
//   - Encoder：新的报文编码格式实现 Encoder 并 RegisterEncoder 即可用于发送；
//   - Transport：新的传输方式实现 Transport 并 RegisterTransport 即可用于发送。
//
// 工具层（internal/builtin/syslog）只负责表单/配置档/落库/视图，协议细节全部委托本包。
package syslog

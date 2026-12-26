//go:build !windows

package proc

import "strings"

// decodeLine 非 Windows 平台默认 UTF-8，非法字节替换为 ? 不中断流。
func decodeLine(b []byte) string {
	return strings.TrimRight(strings.ToValidUTF8(string(b), "?"), "\r\n")
}

//go:build windows

package proc

import (
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

// decodeLine 把子进程输出的一行字节解码为 UTF-8 并去掉行尾换行。
// Windows 下子进程（cmd、ipmitool 等）可能输出 GBK/cp936：非法 UTF-8 时按 GBK 解码兜底。
func decodeLine(b []byte) string {
	s := strings.TrimRight(string(b), "\r\n")
	if utf8.ValidString(s) {
		return s
	}
	if out, err := simplifiedchinese.GBK.NewDecoder().Bytes(b); err == nil {
		return strings.TrimRight(string(out), "\r\n")
	}
	return strings.ToValidUTF8(s, "?")
}

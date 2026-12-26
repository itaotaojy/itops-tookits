//go:build windows

package proc

import "os/exec"

// configureCmd Windows 下无需额外进程属性：停止时用 taskkill /T 杀进程树（见 kill_windows.go）。
func configureCmd(cmd *exec.Cmd) {}

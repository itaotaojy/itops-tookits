//go:build windows

package proc

import (
	"os/exec"
	"strconv"
)

// killTree 在 Windows 下用 taskkill /T /F 杀整个进程树（契约 C6）。
func killTree(pid int) error {
	cmd := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(pid))
	return cmd.Run()
}

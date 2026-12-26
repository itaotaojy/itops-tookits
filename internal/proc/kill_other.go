//go:build !windows

package proc

import (
	"os"
	"syscall"
)

// killTree 在类 Unix 平台杀进程组（子进程以 Setpgid 启动，见 spawn_unix.go）。
func killTree(pid int) error {
	if pid <= 0 {
		return nil
	}
	// 负 PID 表示整个进程组
	if err := syscall.Kill(-pid, syscall.SIGKILL); err != nil {
		// 退回只杀主进程
		if p, e := os.FindProcess(pid); e == nil {
			return p.Kill()
		}
		return err
	}
	return nil
}

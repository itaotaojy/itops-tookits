//go:build !windows

package proc

import (
	"os/exec"
	"syscall"
)

// configureCmd 让类 Unix 平台的子进程独立成组，便于 kill -pid 杀整棵树。
func configureCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

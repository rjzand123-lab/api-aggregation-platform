//go:build unix

package app

import (
	"os/exec"
	"syscall"
)

func setMihomoProcessGroup(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

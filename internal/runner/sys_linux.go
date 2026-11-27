//go:build linux

package runner

import (
	"os/exec"
	"runtime"
	"syscall"
)

func lockAndSetPdeathsig(cmd *exec.Cmd) {
	runtime.LockOSThread()
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Pdeathsig = syscall.SIGKILL
}

func unlockOSThread() {
	runtime.UnlockOSThread()
}

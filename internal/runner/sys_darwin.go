//go:build !linux

package runner

import "os/exec"

func lockAndSetPdeathsig(cmd *exec.Cmd) {
	// Darwin does not support Pdeathsig; parent death cleanup is best-effort.
}

func unlockOSThread() {
}

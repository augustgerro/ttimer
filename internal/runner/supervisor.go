package runner

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Supervisor runs a command with an optional timeout deadline and kill ladder.
type Supervisor struct {
	Timeout   time.Duration
	KillAfter time.Duration
	Command   string
	Args      []string
}

// Run executes the command in a shared process group and manages the timeout lifecycle.
func (s *Supervisor) Run() int {
	// Ensure ttimer is group leader if not already
	if unix.Getpgrp() != unix.Getpid() {
		if err := unix.Setpgid(0, 0); err != nil {
			fmt.Fprintf(os.Stderr, "ttimer: setpgid failed: %v\n", err)
			return 125
		}
	}

	cmd := exec.Command(s.Command, s.Args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	lockAndSetPdeathsig(cmd)
	defer unlockOSThread()

	if err := cmd.Start(); err != nil {
		// If the path exists on disk (e.g. directory or non-executable file), it's 126
		if _, statErr := os.Stat(s.Command); statErr == nil {
			fmt.Fprintf(os.Stderr, "ttimer: failed to run command %q: %v\n", s.Command, err)
			return 126
		}
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintf(os.Stderr, "ttimer: command not found: %s\n", s.Command)
			return 127
		}
		fmt.Fprintf(os.Stderr, "ttimer: failed to start command: %v\n", err)
		return 126
	}

	childPid := cmd.Process.Pid

	// Post-start signal immunity: ignore terminal signals in supervisor
	// so background tty reads do not freeze the supervisor.
	signal.Ignore(unix.SIGTTIN, unix.SIGTTOU)

	sigChan := make(chan os.Signal, 8)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT)

	var (
		timedOut  bool
		killArmed bool
		killTimer *time.Timer
		killChan  <-chan time.Time
		deadChan  <-chan time.Time
		deadTimer *time.Timer
	)

	// If timeout is > 0, arm deadline timer
	if s.Timeout > 0 {
		deadTimer = time.NewTimer(s.Timeout)
		deadChan = deadTimer.C
	}

	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()

	defer func() {
		if deadTimer != nil {
			deadTimer.Stop()
		}
		if killTimer != nil {
			killTimer.Stop()
		}
	}()

	for {
		select {
		case sig := <-sigChan:
			sysSig, ok := sig.(syscall.Signal)
			if !ok {
				continue
			}
			// Ignore signal on supervisor to prevent recursive self-signaling
			signal.Ignore(sysSig)
			_ = unix.Kill(childPid, sysSig)
			_ = unix.Kill(0, sysSig)
			if sysSig != syscall.SIGKILL && sysSig != syscall.SIGCONT {
				_ = unix.Kill(childPid, syscall.SIGCONT)
				_ = unix.Kill(0, syscall.SIGCONT)
			}

		case <-deadChan:
			timedOut = true
			signal.Ignore(syscall.SIGTERM)
			_ = unix.Kill(childPid, syscall.SIGTERM)
			_ = unix.Kill(0, syscall.SIGTERM)
			_ = unix.Kill(childPid, syscall.SIGCONT)
			_ = unix.Kill(0, syscall.SIGCONT)

			if s.KillAfter > 0 && !killArmed {
				killArmed = true
				killTimer = time.NewTimer(s.KillAfter)
				killChan = killTimer.C
			}

		case <-killChan:
			_ = unix.Kill(childPid, syscall.SIGKILL)
			_ = unix.Kill(0, syscall.SIGKILL)
			// Supervisor dies with the group under SIGKILL (producing shell status 137)

		case <-ticker.C:
			var ws syscall.WaitStatus
			rpid, err := syscall.Wait4(childPid, &ws, syscall.WNOHANG, nil)
			if err != nil {
				if errors.Is(err, syscall.ECHILD) {
					// Child reaped
					if timedOut {
						return 124
					}
					return 0
				}
				continue
			}
			if rpid == childPid {
				// Child finished
				if timedOut {
					if ws.Signaled() && ws.Signal() == syscall.SIGKILL {
						return 137
					}
					return 124
				}
				if ws.Signaled() {
					sig := ws.Signal()
					signal.Reset(sig)
					_ = unix.Kill(unix.Getpid(), sig)
					time.Sleep(100 * time.Millisecond)
					return 128 + int(sig)
				}
				return ws.ExitStatus()
			}
		}
	}
}

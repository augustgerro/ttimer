package runner

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"github.com/augustgerro/ttimer/internal/duration"
	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// Supervisor runs a command with an optional timeout deadline, progress bar, and interactive controls.
type Supervisor struct {
	Timeout   time.Duration
	KillAfter time.Duration
	Command   string
	Args      []string
}

// Run executes the command and manages the interactive timeout lifecycle.
func (s *Supervisor) Run() int {
	stdinFd := int(os.Stdin.Fd())
	stdoutFd := int(os.Stdout.Fd())
	isTTY := term.IsTerminal(stdinFd) && term.IsTerminal(stdoutFd)

	// Ensure ttimer is group leader if not already
	if unix.Getpgrp() != unix.Getpid() {
		if err := unix.Setpgid(0, 0); err != nil {
			fmt.Fprintf(os.Stderr, "ttimer: setpgid failed: %v\n", err)
			return 125
		}
	}

	cmd := exec.Command(s.Command, s.Args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	var oldTermState *term.State
	if isTTY {
		// When interactive, route child stdin to /dev/null so child doesn't conflict
		// with keyboard input for arrow keys/pause, and set raw mode on ttimer.
		cmd.Stdin = nil // Go maps nil Stdin to /dev/null
		var err error
		oldTermState, err = term.MakeRaw(stdinFd)
		if err == nil {
			defer func() {
				_ = term.Restore(stdinFd, oldTermState)
			}()
		} else {
			isTTY = false
		}
	} else {
		cmd.Stdin = os.Stdin
	}

	lockAndSetPdeathsig(cmd)
	defer unlockOSThread()

	if err := cmd.Start(); err != nil {
		if isTTY && oldTermState != nil {
			_ = term.Restore(stdinFd, oldTermState)
		}
		if _, statErr := os.Stat(s.Command); statErr == nil {
			fmt.Fprintf(os.Stderr, "ttimer: failed to run command %q: %v\r\n", s.Command, err)
			return 126
		}
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintf(os.Stderr, "ttimer: command not found: %s\r\n", s.Command)
			return 127
		}
		fmt.Fprintf(os.Stderr, "ttimer: failed to start command: %v\r\n", err)
		return 126
	}

	childPid := cmd.Process.Pid

	// Ignore terminal stop signals in supervisor
	signal.Ignore(unix.SIGTTIN, unix.SIGTTOU)

	sigChan := make(chan os.Signal, 8)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT)

	budget := s.Timeout
	maxCeiling := budget
	if maxCeiling < 24*time.Hour {
		maxCeiling = 24 * time.Hour
	}

	deadline := time.Now().Add(budget)
	paused := false
	var frozenRemaining time.Duration

	buf := make([]byte, 16)
	pollFds := []unix.PollFd{
		{Fd: int32(stdinFd), Events: unix.POLLIN},
	}

	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()

	var (
		timedOut  bool
		killArmed bool
		killTimer *time.Timer
		killChan  <-chan time.Time
	)

	defer func() {
		if killTimer != nil {
			killTimer.Stop()
		}
	}()

	for {
		now := time.Now()
		var remaining time.Duration

		if s.Timeout > 0 {
			if paused {
				remaining = frozenRemaining
			} else {
				remaining = deadline.Sub(now)
				if remaining <= 0 && !timedOut {
					timedOut = true
					// Deadline expired: signal child process group
					_ = unix.Kill(childPid, syscall.SIGTERM)
					_ = unix.Kill(0, syscall.SIGTERM)
					_ = unix.Kill(childPid, syscall.SIGCONT)
					_ = unix.Kill(0, syscall.SIGCONT)

					if s.KillAfter > 0 && !killArmed {
						killArmed = true
						killTimer = time.NewTimer(s.KillAfter)
						killChan = killTimer.C
					} else if s.KillAfter == 0 {
						// Default 1s grace period before SIGKILL if process ignores SIGTERM
						killArmed = true
						killTimer = time.NewTimer(1500 * time.Millisecond)
						killChan = killTimer.C
					}
				}
			}

			// Render inline progress bar if on TTY
			if isTTY {
				renderSupervisorBar(remaining, budget, paused, budget, s.Command)
			}
		}

		select {
		case sig := <-sigChan:
			sysSig, ok := sig.(syscall.Signal)
			if !ok {
				continue
			}
			signal.Ignore(sysSig)
			_ = unix.Kill(childPid, sysSig)
			_ = unix.Kill(0, sysSig)
			if sysSig != syscall.SIGKILL && sysSig != syscall.SIGCONT {
				_ = unix.Kill(childPid, syscall.SIGCONT)
				_ = unix.Kill(0, syscall.SIGCONT)
			}

		case <-killChan:
			_ = unix.Kill(childPid, syscall.SIGKILL)
			_ = unix.Kill(0, syscall.SIGKILL)

		case <-ticker.C:
			// Check if child exited
			var ws syscall.WaitStatus
			rpid, err := syscall.Wait4(childPid, &ws, syscall.WNOHANG, nil)
			if err != nil {
				if errors.Is(err, syscall.ECHILD) {
					if isTTY {
						fmt.Print("\r\033[K\r\n")
					}
					if timedOut {
						return 124
					}
					return 0
				}
				continue
			}
			if rpid == childPid {
				if isTTY {
					// Clean up the progress bar line
					fmt.Print("\r\033[K")
				}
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

			// If interactive TTY, poll keyboard inputs non-blockingly
			if isTTY {
				nEvents, pErr := unix.Poll(pollFds, 0)
				if pErr == nil && nEvents > 0 && (pollFds[0].Revents&unix.POLLIN) != 0 {
					n, rErr := unix.Read(stdinFd, buf)
					if rErr == nil && n > 0 {
						input := buf[:n]

						// 'q' or Ctrl+C
						if bytes.Contains(input, []byte{'q'}) || bytes.Contains(input, []byte{0x03}) {
							_ = unix.Kill(childPid, syscall.SIGTERM)
							_ = unix.Kill(0, syscall.SIGTERM)
							_ = unix.Kill(childPid, syscall.SIGCONT)
							time.Sleep(200 * time.Millisecond)
							_ = unix.Kill(childPid, syscall.SIGKILL)
							fmt.Print("\r\033[K\r\n")
							return 130
						}

						// Space: pause / unpause child and timer
						if bytes.Contains(input, []byte{' '}) {
							if paused {
								paused = false
								deadline = time.Now().Add(frozenRemaining)
								_ = unix.Kill(childPid, syscall.SIGCONT)
							} else {
								paused = true
								frozenRemaining = deadline.Sub(time.Now())
								if frozenRemaining < time.Second {
									frozenRemaining = time.Second
								}
								_ = unix.Kill(childPid, syscall.SIGSTOP)
							}
							continue
						}

						// Reset ('r')
						if bytes.Contains(input, []byte{'r'}) {
							paused = false
							budget = s.Timeout
							deadline = time.Now().Add(budget)
							_ = unix.Kill(childPid, syscall.SIGCONT)
							continue
						}

						// Up arrow / '+' / 'k': increase timeout
						if bytes.Contains(input, []byte("\x1b[A")) || bytes.Contains(input, []byte{'+'}) || bytes.Contains(input, []byte{'k'}) {
							if paused {
								frozenRemaining = duration.StepUp(frozenRemaining, budget, maxCeiling)
								budget = max(budget, frozenRemaining)
							} else {
								curRem := max(time.Second, deadline.Sub(time.Now()))
								newRem := duration.StepUp(curRem, budget, maxCeiling)
								diff := newRem - curRem
								budget += diff
								deadline = deadline.Add(diff)
							}
							continue
						}

						// Down arrow / '-' / 'j': decrease timeout
						if bytes.Contains(input, []byte("\x1b[B")) || bytes.Contains(input, []byte{'-'}) || bytes.Contains(input, []byte{'j'}) {
							if paused {
								frozenRemaining = duration.StepDown(frozenRemaining, budget)
							} else {
								curRem := max(time.Second, deadline.Sub(time.Now()))
								newRem := duration.StepDown(curRem, budget)
								diff := curRem - newRem
								if budget > diff {
									budget -= diff
								}
								deadline = deadline.Add(-diff)
							}
							continue
						}
					}
				}
			}
		}
	}
}

func renderSupervisorBar(remaining, total time.Duration, paused bool, budget time.Duration, cmdName string) {
	if total <= 0 {
		total = time.Second
	}
	if remaining < 0 {
		remaining = 0
	}

	ratio := float64(total-remaining) / float64(total)
	if ratio < 0 {
		ratio = 0
	} else if ratio > 1 {
		ratio = 1
	}

	pct := ratio * 100.0

	const barWidth = 20
	filled := int(ratio * float64(barWidth))
	if filled > barWidth {
		filled = barWidth
	}
	bar := make([]byte, barWidth)
	for i := 0; i < barWidth; i++ {
		if i < filled {
			bar[i] = '='
		} else if i == filled && filled < barWidth {
			bar[i] = '>'
		} else {
			bar[i] = ' '
		}
	}

	step := duration.DynamicStep(budget)
	stepStr := formatDurationCompact(step)
	remStr := formatDurationHMS(remaining)
	totStr := formatDurationHMS(total)

	statusPrefix := ""
	if paused {
		statusPrefix = "[PAUSED] "
	}

	// \r\033[K moves to start of line and clears to end, inline in the active window
	fmt.Printf("\r\033[K%s[%s] %5.1f%% %s / %s (step: ±%s)",
		statusPrefix, string(bar), pct, remStr, totStr, stepStr)
}

func formatDurationHMS(d time.Duration) string {
	d = d.Round(time.Second)
	totalSec := int(d.Seconds())
	h := totalSec / 3600
	m := (totalSec % 3600) / 60
	s := totalSec % 60
	if h > 0 {
		return fmt.Sprintf("%02d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%02d:%02d", m, s)
}

func formatDurationCompact(d time.Duration) string {
	if d >= 24*time.Hour {
		return fmt.Sprintf("%dd", d/(24*time.Hour))
	}
	if d >= time.Hour {
		return fmt.Sprintf("%dh", d/time.Hour)
	}
	if d >= time.Minute {
		return fmt.Sprintf("%dm", d/time.Minute)
	}
	return fmt.Sprintf("%ds", d/time.Second)
}

func max(a, b time.Duration) time.Duration {
	if a > b {
		return a
	}
	return b
}

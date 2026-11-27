package timer

import (
	"bytes"
	"fmt"
	"os"
	"time"

	"github.com/augustgerro/ttimer/internal/duration"
	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// StandaloneTimer manages inline interactive countdown in the current terminal row.
type StandaloneTimer struct {
	InitialDuration time.Duration
}

// Run executes the standalone countdown timer inline.
func (st *StandaloneTimer) Run() int {
	if st.InitialDuration < time.Second {
		fmt.Fprintf(os.Stderr, "ttimer: standalone duration must be at least 1s\n")
		return 125
	}

	stdinFd := int(os.Stdin.Fd())
	stdoutFd := int(os.Stdout.Fd())

	// Non-TTY fallback: silent sleep and exit 0
	if !term.IsTerminal(stdinFd) || !term.IsTerminal(stdoutFd) {
		time.Sleep(st.InitialDuration)
		return 0
	}

	oldState, err := term.MakeRaw(stdinFd)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ttimer: failed to enter raw mode: %v\n", err)
		return 125
	}
	defer func() {
		_ = term.Restore(stdinFd, oldState)
	}()

	budget := st.InitialDuration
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

	for {
		now := time.Now()
		var remaining time.Duration
		if paused {
			remaining = frozenRemaining
		} else {
			remaining = deadline.Sub(now)
			if remaining <= 0 {
				// Completed
				renderInline(0, budget, paused, budget)
				fmt.Print("\a\r\n") // Audio bell and clean newline
				return 0
			}
		}

		renderInline(remaining, budget, paused, budget)

		// Poll with 100ms timeout (~10Hz refresh)
		nEvents, err := unix.Poll(pollFds, 100)
		if err != nil && err != unix.EINTR {
			fmt.Print("\r\n")
			return 1
		}

		if nEvents > 0 && (pollFds[0].Revents&unix.POLLIN) != 0 {
			n, err := unix.Read(stdinFd, buf)
			if err == nil && n > 0 {
				input := buf[:n]

				// Check for quit keys
				if bytes.Contains(input, []byte{'q'}) || bytes.Contains(input, []byte{0x03}) { // 'q' or Ctrl+C
					fmt.Print("\r\n")
					return 130
				}

				// Check for pause (Space)
				if bytes.Contains(input, []byte{' '}) {
					if paused {
						paused = false
						deadline = time.Now().Add(frozenRemaining)
					} else {
						paused = true
						frozenRemaining = deadline.Sub(time.Now())
						if frozenRemaining < time.Second {
							frozenRemaining = time.Second
						}
					}
					continue
				}

				// Check for reset ('r')
				if bytes.Contains(input, []byte{'r'}) {
					paused = false
					budget = st.InitialDuration
					deadline = time.Now().Add(budget)
					continue
				}

				// Check for Up arrow (\x1b[A)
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

				// Check for Down arrow (\x1b[B)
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

func renderInline(remaining, total time.Duration, paused bool, budget time.Duration) {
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

	// \r\033[K moves to start of line and clears to the end, strictly inline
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

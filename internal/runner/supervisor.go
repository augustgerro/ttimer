package runner

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/augustgerro/ttimer/internal/duration"
	"github.com/augustgerro/ttimer/internal/ui"
	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// Supervisor runs a command with an optional timeout deadline, progress bar, and interactive controls.
type Supervisor struct {
	Timeout   time.Duration
	KillAfter time.Duration
	Command   string
	Args      []string
	Pomo      bool
	Goal      string
}

type outputTail struct {
	mu   sync.Mutex
	line string
}

var ansiStripRe = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)

func (ot *outputTail) Set(raw string) {
	clean := ansiStripRe.ReplaceAllString(raw, "")
	clean = strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\t' {
			return -1
		}
		return r
	}, clean)
	clean = strings.TrimSpace(clean)
	if clean == "" {
		return
	}
	runes := []rune(clean)
	if len(runes) > 72 {
		clean = string(runes[:71]) + "…"
	}
	ot.mu.Lock()
	ot.line = clean
	ot.mu.Unlock()
}

func (ot *outputTail) Get() string {
	ot.mu.Lock()
	defer ot.mu.Unlock()
	return ot.line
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

	var (
		oldTermios *unix.Termios
		outR       *os.File
		outW       *os.File
		tail       outputTail
		readerDone chan struct{}
	)

	if isTTY {
		// When interactive, route child stdin to /dev/null so child doesn't conflict
		// with keyboard input, and configure custom cbreak termios keeping ISIG enabled.
		cmd.Stdin = nil
		var err error
		oldTermios, err = ui.EnterCBreakMode(stdinFd)
		if err == nil {
			defer func() {
				_ = ui.RestoreTermios(stdinFd, oldTermios)
			}()
			if r, w, pipeErr := os.Pipe(); pipeErr == nil {
				outR, outW = r, w
				cmd.Stdout = outW
				cmd.Stderr = outW
			} else {
				cmd.Stdout = os.Stdout
				cmd.Stderr = os.Stderr
			}
		} else {
			isTTY = false
			cmd.Stdin = os.Stdin
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
		}
	} else {
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
	}

	lockAndSetPdeathsig(cmd)
	defer unlockOSThread()

	if err := cmd.Start(); err != nil {
		if outW != nil {
			_ = outW.Close()
		}
		if outR != nil {
			_ = outR.Close()
		}
		if isTTY && oldTermios != nil {
			_ = ui.RestoreTermios(stdinFd, oldTermios)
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

	if outW != nil {
		_ = outW.Close()
	}
	if outR != nil {
		readerDone = make(chan struct{})
		go func() {
			defer close(readerDone)
			scanner := bufio.NewScanner(outR)
			scanner.Split(scanLinesOrCR)
			buf := make([]byte, 0, 4096)
			scanner.Buffer(buf, 64*1024)
			for scanner.Scan() {
				tail.Set(scanner.Text())
			}
		}()
		defer func() {
			_ = outR.Close()
			select {
			case <-readerDone:
			case <-time.After(100 * time.Millisecond):
			}
		}()
	}

	childPid := cmd.Process.Pid

	// Ignore terminal stop signals in supervisor
	signal.Ignore(unix.SIGTTIN, unix.SIGTTOU)

	sigChan := make(chan os.Signal, 8)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT)
	defer signal.Stop(sigChan)

	winchCh := make(chan os.Signal, 1)
	if isTTY {
		signal.Notify(winchCh, syscall.SIGWINCH)
		defer signal.Stop(winchCh)
	}

	nowInit := time.Now()
	var deadline time.Time
	if s.Timeout > 0 {
		deadline = nowInit.Add(s.Timeout)
	}
	runStart := nowInit
	var elapsedAcc time.Duration
	paused := false
	var pausedAt time.Time

	remainingAt := func(now time.Time) time.Duration {
		if s.Timeout <= 0 {
			return 0
		}
		var rem time.Duration
		if paused {
			rem = deadline.Sub(pausedAt)
		} else {
			rem = deadline.Sub(now)
		}
		if rem < 0 {
			return 0
		}
		return rem
	}

	elapsedAt := func(now time.Time) time.Duration {
		if paused {
			return elapsedAcc
		}
		end := now
		if s.Timeout > 0 && end.After(deadline) {
			end = deadline
		}
		d := end.Sub(runStart)
		if d < 0 {
			d = 0
		}
		return elapsedAcc + d
	}

	cfg := ui.LoadConfig(s.Pomo, s.Command)
	var (
		parser     ui.KeyParser
		noteEditor ui.NoteEditor
		notes      []string
		showHelp   bool
		region     ui.InlineRegion
		loopTick   int
	)

	buf := make([]byte, 32)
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

	cmdBase := filepath.Base(s.Command)
	tag := cmdBase
	if s.Goal != "" {
		tag = cmdBase + " · " + s.Goal
	}

	renderTTY := func(now time.Time) {
		if !isTTY {
			return
		}
		termW, termH := ui.TermSize(stdoutFd)
		region.SetWidth(termW)
		maxW := termW - 1
		if maxW < 1 {
			maxW = 1
		}
		maxH := termH - 1
		if maxH < 1 {
			maxH = 1
		}

		lines := []string{
			ui.RenderProgressLine(ui.LineOptions{
				Config:     cfg,
				Elapsed:    elapsedAt(now),
				Remaining:  remainingAt(now),
				Paused:     paused,
				Tick:       loopTick / 2,
				BarWidth:   ui.DefaultBarWidth,
				MaxWidth:   maxW,
				Tag:        tag,
				TagPrefix:  "  ",
				TagColor:   ui.ANSIGreen,
				Indefinite: s.Timeout <= 0,
			}),
		}
		if lastOut := tail.Get(); lastOut != "" {
			prefix := cmdBase + " › "
			if maxOut := maxW - ui.VisibleWidth(prefix); maxOut >= 6 {
				preview := ui.TruncatePlain(lastOut, maxOut)
				lines = append(lines, ui.ANSIDim+prefix+ui.ANSIReset+ui.ANSIMuted+preview+ui.ANSIReset)
			}
		}
		if noteEditor.Active || len(notes) > 0 {
			if nl := ui.RenderNoteLine(notes, noteEditor.Active, string(noteEditor.Draft)); nl != "" {
				lines = append(lines, nl)
			}
		}
		if showHelp {
			lines = append(lines, ui.RenderHelpLine(cfg.PrimaryColor))
		}
		if len(lines) > maxH {
			lines = lines[:maxH]
		}
		region.Render(os.Stdout, lines)
	}

	cleanupRegionOnExit := func() {
		if !isTTY {
			return
		}
		if len(notes) > 0 {
			region.Finalize(os.Stdout, []string{ui.RenderNoteLine(notes, false, "")}, false)
		} else {
			region.Clear(os.Stdout)
		}
	}

	for {
		now := time.Now()
		if s.Timeout > 0 && !paused {
			rem := remainingAt(now)
			if rem <= 0 && !timedOut {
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
					// Default 1.5s grace period before SIGKILL if process ignores SIGTERM
					killArmed = true
					killTimer = time.NewTimer(1500 * time.Millisecond)
					killChan = killTimer.C
				}
			}
		}

		renderTTY(now)
		loopTick++

		select {
		case sig := <-sigChan:
			sysSig, ok := sig.(syscall.Signal)
			if !ok {
				continue
			}
			if isTTY {
				region.Clear(os.Stdout)
			}
			signal.Ignore(sysSig)
			_ = unix.Kill(childPid, sysSig)
			_ = unix.Kill(0, sysSig)
			if sysSig != syscall.SIGKILL && sysSig != syscall.SIGCONT {
				_ = unix.Kill(childPid, syscall.SIGCONT)
				_ = unix.Kill(0, syscall.SIGCONT)
			}

		case <-winchCh:
			continue

		case <-killChan:
			_ = unix.Kill(childPid, syscall.SIGKILL)
			_ = unix.Kill(0, syscall.SIGKILL)

		case <-ticker.C:
			// Check if child exited
			var ws syscall.WaitStatus
			rpid, err := syscall.Wait4(childPid, &ws, syscall.WNOHANG, nil)
			if err != nil {
				if errors.Is(err, syscall.ECHILD) {
					cleanupRegionOnExit()
					if timedOut {
						return 124
					}
					return 0
				}
				continue
			}
			if rpid == childPid {
				cleanupRegionOnExit()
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
						chunk := buf[:n]
						if noteEditor.Active {
							committed, done, cancelled := noteEditor.Feed(chunk)
							if done && committed != "" {
								notes = append(notes, committed)
							}
							if done || cancelled {
								parser = ui.KeyParser{}
							}
							continue
						}

						evNow := time.Now()
						for _, ev := range parser.Feed(chunk) {
							switch ev {
							case ui.KeyQuit:
								_ = unix.Kill(childPid, syscall.SIGTERM)
								_ = unix.Kill(0, syscall.SIGTERM)
								_ = unix.Kill(childPid, syscall.SIGCONT)
								time.Sleep(200 * time.Millisecond)
								_ = unix.Kill(childPid, syscall.SIGKILL)
								region.Finalize(os.Stdout, []string{ui.RenderStoppedLine()}, false)
								return 130
							case ui.KeyPause:
								if paused {
									if s.Timeout > 0 {
										deadline = deadline.Add(evNow.Sub(pausedAt))
									}
									runStart = evNow
									paused = false
									pausedAt = time.Time{}
									_ = unix.Kill(childPid, syscall.SIGCONT)
								} else {
									d := evNow.Sub(runStart)
									if d > 0 {
										elapsedAcc += d
									}
									paused = true
									pausedAt = evNow
									_ = unix.Kill(childPid, syscall.SIGSTOP)
								}
							case ui.KeyReset:
								paused = false
								pausedAt = time.Time{}
								elapsedAcc = 0
								runStart = evNow
								if s.Timeout > 0 {
									deadline = evNow.Add(s.Timeout)
								}
								_ = unix.Kill(childPid, syscall.SIGCONT)
							case ui.KeyUp:
								if s.Timeout > 0 {
									rem := remainingAt(evNow)
									tot := elapsedAt(evNow) + rem
									deadline = deadline.Add(duration.DynamicStep(tot))
								}
							case ui.KeyDown:
								if s.Timeout > 0 {
									rem := remainingAt(evNow)
									tot := elapsedAt(evNow) + rem
									newRem := duration.StepDown(rem, tot)
									ref := evNow
									if paused {
										ref = pausedAt
									}
									deadline = ref.Add(newRem)
								}
							case ui.KeyHelp:
								showHelp = !showHelp
							case ui.KeyLog:
								noteEditor.Start()
							}
						}
					}
				}
			}
		}
	}
}

func scanLinesOrCR(data []byte, atEOF bool) (advance int, token []byte, err error) {
	if atEOF && len(data) == 0 {
		return 0, nil, nil
	}
	for i, b := range data {
		if b == '\n' || b == '\r' {
			return i + 1, data[:i], nil
		}
	}
	if atEOF {
		return len(data), data, nil
	}
	return 0, nil, nil
}

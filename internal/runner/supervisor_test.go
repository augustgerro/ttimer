package runner_test

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/augustgerro/ttimer/internal/ui"
	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

var binaryPath string

func TestMain(m *testing.M) {
	tmpDir, err := os.MkdirTemp("", "ttimer-runner-test-*")
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to create temp dir: %v\n", err)
		os.Exit(1)
	}
	bin := filepath.Join(tmpDir, "ttimer")
	buildCmd := exec.Command("go", "build", "-o", bin, "../../cmd/ttimer")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "failed to build ttimer test binary: %v\n%s\n", err, string(out))
		_ = os.RemoveAll(tmpDir)
		os.Exit(1)
	}
	binaryPath = bin
	code := m.Run()
	_ = os.RemoveAll(tmpDir)
	os.Exit(code)
}

func TestStdioInheritance(t *testing.T) {
	cmd := exec.Command(binaryPath, "1s", "sh", "-c", "echo hello")
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if stdout.String() != "hello\n" {
		t.Fatalf("expected 'hello\\n', got %q", stdout.String())
	}
}

func TestTimeoutTriggered(t *testing.T) {
	cmd := exec.Command(binaryPath, "0.5s", "sleep", "2")
	err := cmd.Run()
	if err == nil {
		t.Fatalf("expected timeout exit error, got nil")
	}
	exitErr, ok := err.(*exec.ExitError)
	if !ok {
		t.Fatalf("expected ExitError, got %T", err)
	}
	if exitErr.ExitCode() != 124 {
		t.Fatalf("expected exit code 124, got %d", exitErr.ExitCode())
	}
}

func TestChildCatchesSIGTERM(t *testing.T) {
	// GNU timeout contract: even if child catches SIGTERM and exits 0, supervisor returns 124
	cmd := exec.Command(binaryPath, "0.5s", "sh", "-c", `trap "exit 0" TERM; sleep 2`)
	err := cmd.Run()
	if err == nil {
		t.Fatalf("expected exit code 124, got 0")
	}
	exitErr, ok := err.(*exec.ExitError)
	if !ok {
		t.Fatalf("expected ExitError, got %T", err)
	}
	if exitErr.ExitCode() != 124 {
		t.Fatalf("expected exit code 124, got %d", exitErr.ExitCode())
	}
}

func TestExitCodePassthrough(t *testing.T) {
	cmd := exec.Command(binaryPath, "5s", "sh", "-c", "exit 200")
	err := cmd.Run()
	exitErr, ok := err.(*exec.ExitError)
	if !ok {
		t.Fatalf("expected ExitError, got %v", err)
	}
	if exitErr.ExitCode() != 200 {
		t.Fatalf("expected exit code 200, got %d", exitErr.ExitCode())
	}
}

func TestZeroDurationDisablesTimeout(t *testing.T) {
	start := time.Now()
	cmd := exec.Command(binaryPath, "0", "sleep", "0.2")
	if err := cmd.Run(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	elapsed := time.Since(start)
	if elapsed < 150*time.Millisecond || elapsed > 2*time.Second {
		t.Fatalf("elapsed time %v out of expected range [150ms, 2s]", elapsed)
	}
}

func TestCommandErrors(t *testing.T) {
	// Not found -> 127
	cmd1 := exec.Command(binaryPath, "1s", "/nonexistent_binary_xyz")
	err1 := cmd1.Run()
	if exitErr, ok := err1.(*exec.ExitError); !ok || exitErr.ExitCode() != 127 {
		t.Fatalf("expected 127 for nonexistent binary, got %v", err1)
	}

	// Not executable -> 126
	cmd2 := exec.Command(binaryPath, "1s", ".")
	err2 := cmd2.Run()
	if exitErr, ok := err2.(*exec.ExitError); !ok || exitErr.ExitCode() != 126 {
		t.Fatalf("expected 126 for non-executable file, got %v", err2)
	}

	// Unknown flag -> 125
	cmd3 := exec.Command(binaryPath, "--bogus-flag", "1s", "true")
	err3 := cmd3.Run()
	if exitErr, ok := err3.(*exec.ExitError); !ok || exitErr.ExitCode() != 125 {
		t.Fatalf("expected 125 for invalid flag, got %v", err3)
	}

	// Standalone duration 0 -> 125
	cmd4 := exec.Command(binaryPath, "0")
	err4 := cmd4.Run()
	if exitErr, ok := err4.(*exec.ExitError); !ok || exitErr.ExitCode() != 125 {
		t.Fatalf("expected 125 for standalone duration 0, got %v", err4)
	}
}

func TestKillLadder(t *testing.T) {
	// Child ignores SIGTERM, should be killed by SIGKILL ladder (status 137 / signal 9)
	cmd := exec.Command(binaryPath, "-k", "0.2s", "0.4s", "sh", "-c", `trap "" TERM; sleep 5`)
	err := cmd.Run()
	if err == nil {
		t.Fatalf("expected process to be killed by SIGKILL")
	}
	exitErr, ok := err.(*exec.ExitError)
	if !ok {
		t.Fatalf("expected ExitError, got %T", err)
	}
	ws, ok := exitErr.Sys().(syscall.WaitStatus)
	if !ok {
		t.Fatalf("expected syscall.WaitStatus, got %T", exitErr.Sys())
	}
	if !ws.Signaled() || ws.Signal() != syscall.SIGKILL {
		t.Fatalf("expected WIFSIGNALED SIGKILL, got exit code %d (signaled: %v, sig: %v)", exitErr.ExitCode(), ws.Signaled(), ws.Signal())
	}
}

func TestSupervisorPTYMouseScriptUI(t *testing.T) {
	tmpDir := t.TempDir()
	mockScript := filepath.Join(tmpDir, "mouser.sh")
	scriptBody := "#!/bin/sh\necho 'keeping cursor active (tick 1)'\nsleep 30\n"
	if err := os.WriteFile(mockScript, []byte(scriptBody), 0755); err != nil {
		t.Fatalf("write mock mouser.sh: %v", err)
	}

	runCase := func(name string, sendByte byte, wantSubstr string) {
		t.Run(name, func(t *testing.T) {
			ptmx, tty, err := pty.Open()
			if err != nil {
				t.Fatalf("pty.Open: %v", err)
			}
			t.Cleanup(func() {
				_ = tty.Close()
				_ = ptmx.Close()
			})

			orig, err := ui.GetTermios(int(tty.Fd()))
			if err != nil {
				t.Fatalf("GetTermios: %v", err)
			}

			var (
				mu       sync.Mutex
				buf      bytes.Buffer
				notifyCh = make(chan struct{}, 1)
			)
			go func() {
				tmp := make([]byte, 1024)
				for {
					n, rErr := ptmx.Read(tmp)
					if n > 0 {
						mu.Lock()
						buf.Write(tmp[:n])
						mu.Unlock()
						select {
						case notifyCh <- struct{}{}:
						default:
						}
					}
					if rErr != nil {
						return
					}
				}
			}()

			cmd := exec.Command(binaryPath, "30m", mockScript)
			cmd.Env = append(os.Environ(), "TTIMER_ICON=mouse")
			cmd.Stdin = tty
			cmd.Stdout = tty
			cmd.Stderr = tty
			cmd.SysProcAttr = &syscall.SysProcAttr{
				Setsid:  true,
				Setctty: true,
			}
			if err := cmd.Start(); err != nil {
				t.Fatalf("cmd.Start: %v", err)
			}
			t.Cleanup(func() {
				if cmd.Process != nil && cmd.ProcessState == nil {
					_ = cmd.Process.Kill()
					_ = cmd.Wait()
				}
			})

			deadline := time.Now().Add(4 * time.Second)
			for {
				mu.Lock()
				out := buf.String()
				mu.Unlock()
				if strings.Contains(out, "mouser.sh") && strings.Contains(out, "keeping cursor active (tick 1)") {
					break
				}
				rem := time.Until(deadline)
				if rem <= 0 {
					t.Fatalf("timeout waiting for supervised UI + preview; got %q", out)
				}
				select {
				case <-notifyCh:
				case <-time.After(rem):
				}
			}

			active, err := ui.GetTermios(int(tty.Fd()))
			if err != nil {
				t.Fatalf("GetTermios active: %v", err)
			}
			if active.Lflag&unix.ICANON != 0 || active.Lflag&unix.ECHO != 0 || active.Lflag&unix.ISIG == 0 {
				t.Fatalf("unexpected active Lflag=%#x (want ICANON=0 ECHO=0 ISIG=1)", active.Lflag)
			}

			if _, err := ptmx.Write([]byte{sendByte}); err != nil {
				t.Fatalf("ptmx.Write: %v", err)
			}

			waitCh := make(chan error, 1)
			go func() { waitCh <- cmd.Wait() }()
			select {
			case err := <-waitCh:
				if sendByte == 'q' {
					var exitErr *exec.ExitError
					if !errors.As(err, &exitErr) || exitErr.ExitCode() != 130 {
						t.Fatalf("expected exit 130 on q, got %v", err)
					}
				}
			case <-time.After(4 * time.Second):
				t.Fatalf("timeout waiting for supervisor exit")
			}

			after, err := ui.GetTermios(int(tty.Fd()))
			if errors.Is(err, unix.ENOTTY) {
				after, err = ui.GetTermios(int(ptmx.Fd()))
			}
			if err != nil {
				t.Fatalf("GetTermios after: %v", err)
			}
			mask := uint64(unix.ICANON | unix.ECHO | unix.ISIG)
			if (uint64(after.Lflag) & mask) != (uint64(orig.Lflag) & mask) {
				t.Fatalf("termios not restored: got %#x, want %#x", after.Lflag, orig.Lflag)
			}

			if wantSubstr != "" {
				time.Sleep(50 * time.Millisecond)
				mu.Lock()
				out := buf.String()
				mu.Unlock()
				if !strings.Contains(out, wantSubstr) {
					t.Fatalf("expected %q in output, got %q", wantSubstr, out)
				}
			}
		})
	}

	runCase("QuitKey", 'q', "stopped")
	runCase("CtrlC", 0x03, "")
}

func TestSupervisorPTYNarrowWindowNoWrap(t *testing.T) {
	tmpDir := t.TempDir()
	mockScript := filepath.Join(tmpDir, "mouser.sh")
	scriptBody := "#!/bin/sh\necho '/usr/local/bin/mouser.sh keeping cursor active for testing'\nsleep 30\n"
	if err := os.WriteFile(mockScript, []byte(scriptBody), 0755); err != nil {
		t.Fatalf("write mock mouser.sh: %v", err)
	}

	ptmx, tty, err := pty.Open()
	if err != nil {
		t.Fatalf("pty.Open: %v", err)
	}
	t.Cleanup(func() {
		_ = tty.Close()
		_ = ptmx.Close()
	})

	if err := pty.Setsize(ptmx, &pty.Winsize{Rows: 24, Cols: 40}); err != nil {
		t.Fatalf("pty.Setsize: %v", err)
	}

	var (
		mu       sync.Mutex
		buf      bytes.Buffer
		notifyCh = make(chan struct{}, 1)
	)
	go func() {
		tmp := make([]byte, 1024)
		for {
			n, rErr := ptmx.Read(tmp)
			if n > 0 {
				mu.Lock()
				buf.Write(tmp[:n])
				mu.Unlock()
				select {
				case notifyCh <- struct{}{}:
				default:
				}
			}
			if rErr != nil {
				return
			}
		}
	}()

	cmd := exec.Command(binaryPath, "30m", mockScript)
	cmd.Env = append(os.Environ(), "TTIMER_ICON=mouse")
	cmd.Stdin = tty
	cmd.Stdout = tty
	cmd.Stderr = tty
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid:  true,
		Setctty: true,
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("cmd.Start: %v", err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil && cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})

	deadline := time.Now().Add(4 * time.Second)
	for {
		mu.Lock()
		out := buf.String()
		mu.Unlock()
		if strings.Contains(out, "🐭") && strings.Contains(out, "mouser.sh ›") {
			break
		}
		rem := time.Until(deadline)
		if rem <= 0 {
			t.Fatalf("timeout waiting for 🐭 and mouser.sh preview; got %q", out)
		}
		select {
		case <-notifyCh:
		case <-time.After(rem):
		}
	}

	// Let a few redraw ticks happen at 40 cols
	time.Sleep(350 * time.Millisecond)

	_, _ = ptmx.Write([]byte{'q'})
	waitCh := make(chan error, 1)
	go func() { waitCh <- cmd.Wait() }()
	select {
	case <-waitCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timeout waiting for exit")
	}

	mu.Lock()
	out := buf.String()
	mu.Unlock()

	// Every rendered frame segment between \r\x1b[K markers must fit within 39 visible columns.
	for _, part := range strings.Split(out, "\r\x1b[K") {
		if part == "" {
			continue
		}
		// Strip trailing control sequences like \r\n or \x1b[1A
		line := strings.Split(part, "\n")[0]
		line = strings.TrimRight(line, "\r")
		if vw := ui.VisibleWidth(line); vw > 39 {
			t.Fatalf("line exceeded 39 cols in 40-col PTY (got %d): %q", vw, line)
		}
	}
}

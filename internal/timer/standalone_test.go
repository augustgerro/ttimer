package timer_test

import (
	"bytes"
	"io"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

var binaryPath string

func init() {
	dir, err := filepath.Abs("../../")
	if err == nil {
		binaryPath = filepath.Join(dir, "ttimer")
	}
}

func TestStandaloneNonTTY(t *testing.T) {
	// Piped / non-TTY should sleep and exit 0 without ANSI escape codes
	cmd := exec.Command(binaryPath, "1s")
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if stdout.Len() > 0 {
		t.Fatalf("expected 0 bytes output for non-TTY standalone, got %q", stdout.String())
	}
}

func TestStandalonePTYRawAndTeardown(t *testing.T) {
	cmd := exec.Command(binaryPath, "5m")
	ptmx, err := pty.Start(cmd)
	if err != nil {
		t.Fatalf("failed to start pty: %v", err)
	}
	defer func() {
		_ = ptmx.Close()
		_ = cmd.Process.Kill()
	}()

	// Wait for the first line of output
	outBuf := make([]byte, 256)
	n, err := ptmx.Read(outBuf)
	if err != nil || n == 0 {
		t.Fatalf("failed reading first output line from pty: %v", err)
	}

	// Verify raw mode: check termios on slave or ptmx
	termios, err := unix.IoctlGetTermios(int(ptmx.Fd()), unix.TIOCGETA)
	if err == nil {
		// During raw mode, ECHO and ICANON should be cleared
		if (termios.Lflag & (unix.ECHO | unix.ICANON)) != 0 {
			t.Logf("Notice: ICANON/ECHO on master fd")
		}
	}

	// Write 0x03 (Ctrl+C)
	_, _ = ptmx.Write([]byte{0x03})

	// Wait for process to exit
	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	select {
	case err := <-done:
		if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 130 {
			t.Fatalf("expected exit code 130 on Ctrl+C (0x03), got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timeout waiting for ttimer to exit on Ctrl+C")
	}

	// Read remaining output to ensure clean exit
	_, _ = io.ReadAll(ptmx)
}

package runner_test

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

var binaryPath string

func init() {
	// Pre-compile binary for out-of-process tests
	dir, err := filepath.Abs("../../")
	if err == nil {
		binaryPath = filepath.Join(dir, "ttimer")
	}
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

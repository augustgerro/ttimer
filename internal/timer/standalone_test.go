package timer

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/augustgerro/ttimer/internal/duration"
	"github.com/augustgerro/ttimer/internal/ui"
	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

var testBinaryPath string

func TestMain(m *testing.M) {
	tmpDir, err := os.MkdirTemp("", "ttimer-test-*")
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
	testBinaryPath = bin
	code := m.Run()
	_ = os.RemoveAll(tmpDir)
	os.Exit(code)
}

func TestTimerStateStepBandsAndFloor(t *testing.T) {
	t0 := time.Unix(1_700_000_000, 0)

	// 12h timer: first ↓ subtracts 1h -> 11h; second ↓ subtracts 30m -> 10h30m.
	st12 := newTimerState(12*time.Hour, t0)
	st12.StepDown(t0)
	if got := st12.Remaining(t0); got != 11*time.Hour {
		t.Fatalf("12h first StepDown remaining = %v, want 11h", got)
	}
	st12.StepDown(t0)
	if got := st12.Remaining(t0); got != 10*time.Hour+30*time.Minute {
		t.Fatalf("12h second StepDown remaining = %v, want 10h30m", got)
	}

	// 24h timer: first ↓ subtracts 1h -> 23h (never collapses to 1s).
	st24 := newTimerState(24*time.Hour, t0)
	st24.StepDown(t0)
	if got := st24.Remaining(t0); got != 23*time.Hour {
		t.Fatalf("24h first StepDown remaining = %v, want 23h", got)
	}

	// 30m timer after 10m elapsed: current total is 30m (< 90m -> step 5m).
	st30 := newTimerState(30*time.Minute, t0)
	t10 := t0.Add(10 * time.Minute)
	st30.StepUp(t10)
	if got := st30.Remaining(t10); got != 25*time.Minute {
		t.Fatalf("30m StepUp remaining = %v, want 25m", got)
	}
	if got := st30.Elapsed(t10); got != 10*time.Minute {
		t.Fatalf("30m StepUp elapsed = %v, want 10m", got)
	}
	if got := st30.Total(t10); got != 35*time.Minute {
		t.Fatalf("30m StepUp total = %v, want 35m", got)
	}

	// 1s floor: StepDown clamps at 1s and repeated StepDown remains at 1s.
	stShort := newTimerState(30*time.Second, t0)
	t28 := t0.Add(28 * time.Second) // 2s remaining, 30s total -> step 5s
	stShort.StepDown(t28)
	if got := stShort.Remaining(t28); got != time.Second {
		t.Fatalf("StepDown floor = %v, want 1s", got)
	}
	stShort.StepDown(t28)
	if got := stShort.Remaining(t28); got != time.Second {
		t.Fatalf("repeated StepDown floor = %v, want 1s", got)
	}
}

func TestTimerStatePauseMovesDeadline(t *testing.T) {
	t0 := time.Unix(1_700_000_000, 0)
	st := newTimerState(30*time.Minute, t0)
	origDeadline := st.deadline

	t5 := t0.Add(5 * time.Minute)
	st.TogglePause(t5)
	if !st.paused {
		t.Fatalf("expected paused=true")
	}
	if !st.deadline.Equal(origDeadline) {
		t.Fatalf("deadline moved on pause: got %v, want %v", st.deadline, origDeadline)
	}

	t7 := t0.Add(7 * time.Minute)
	if !st.deadline.Equal(origDeadline) {
		t.Fatalf("deadline moved while paused: got %v, want %v", st.deadline, origDeadline)
	}
	if got := st.Remaining(t7); got != 25*time.Minute {
		t.Fatalf("remaining drifted while paused: got %v, want 25m", got)
	}
	if got := st.Elapsed(t7); got != 5*time.Minute {
		t.Fatalf("elapsed drifted while paused: got %v, want 5m", got)
	}

	// Resume 3 minutes later: deadline must shift forward by 3m.
	t8 := t0.Add(8 * time.Minute)
	st.TogglePause(t8)
	if st.paused {
		t.Fatalf("expected paused=false after resume")
	}
	wantDeadline := origDeadline.Add(3 * time.Minute)
	if !st.deadline.Equal(wantDeadline) {
		t.Fatalf("deadline after resume = %v, want %v", st.deadline, wantDeadline)
	}
	if got := st.Remaining(t8); got != 25*time.Minute {
		t.Fatalf("remaining after resume = %v, want 25m", got)
	}
	if got := st.Elapsed(t8); got != 5*time.Minute {
		t.Fatalf("elapsed after resume = %v, want 5m", got)
	}

	// StepUp/StepDown while paused are preserved after resume.
	t10 := t0.Add(10 * time.Minute)
	st.TogglePause(t10) // elapsed 7m, remaining 23m
	st.StepUp(t10)      // +5m -> remaining 28m
	t14 := t0.Add(14 * time.Minute)
	st.TogglePause(t14)
	if got := st.Remaining(t14); got != 28*time.Minute {
		t.Fatalf("remaining after paused StepUp + resume = %v, want 28m", got)
	}
	if got := st.Elapsed(t14); got != 7*time.Minute {
		t.Fatalf("elapsed after paused StepUp + resume = %v, want 7m", got)
	}
}

func TestTimerStateReset(t *testing.T) {
	t0 := time.Unix(1_700_000_000, 0)
	st := newTimerState(30*time.Minute, t0)

	t5 := t0.Add(5 * time.Minute)
	st.StepUp(t5)
	st.TogglePause(t5)

	t9 := t0.Add(9 * time.Minute)
	st.Reset(t9)
	if st.paused {
		t.Fatalf("expected paused=false after Reset")
	}
	if got := st.Elapsed(t9); got != 0 {
		t.Fatalf("elapsed after Reset = %v, want 0", got)
	}
	if got := st.Remaining(t9); got != 30*time.Minute {
		t.Fatalf("remaining after Reset = %v, want 30m", got)
	}
	if got := st.Total(t9); got != 30*time.Minute {
		t.Fatalf("total after Reset = %v, want 30m", got)
	}
	if !st.deadline.Equal(t9.Add(30 * time.Minute)) {
		t.Fatalf("deadline after Reset = %v, want %v", st.deadline, t9.Add(30*time.Minute))
	}
}

func TestGoalSessionAutoAdvanceAndRender(t *testing.T) {
	t0 := time.Unix(1_700_000_000, 0)
	goals := []duration.Goal{
		{Title: "Task A", Duration: 5 * time.Minute},
		{Title: "Task B", Duration: 10 * time.Minute},
		{Title: "Task C", Duration: 30 * time.Minute},
	}
	gs := newGoalSession(0, goals, t0)
	cfg := ui.LoadConfigFromEnv(func(string) string { return "" }, true, "")

	// While Task A is still running
	t4 := t0.Add(4 * time.Minute)
	adv, done := gs.AdvanceIfExpired(t4)
	if adv || done || gs.activeIdx != 0 {
		t.Fatalf("unexpected advance at 4m: adv=%v done=%v idx=%d", adv, done, gs.activeIdx)
	}

	// When Task A expires at 5m, it advances to Task B
	t5 := t0.Add(5 * time.Minute)
	adv, done = gs.AdvanceIfExpired(t5)
	if !adv || done || gs.activeIdx != 1 {
		t.Fatalf("expected advance to Task B: adv=%v done=%v idx=%d", adv, done, gs.activeIdx)
	}

	// Render at 9m36s into Task B (24s left of 10m -> 4% <= 5% warn!)
	tBWarn := t5.Add(9*time.Minute + 36*time.Second)
	lines := gs.RenderLines(cfg, tBWarn, 1, false, []string{"Found race"}, false, "", false, "", false, "", true, 80, 24)
	if len(lines) != 7 {
		// 1 bar + 1 divider + 3 task rows + 1 note + 1 help
		t.Fatalf("expected 7 rendered lines, got %d: %v", len(lines), lines)
	}
	if !strings.Contains(stripANSI(lines[0]), "Task B · speedup") {
		t.Fatalf("expected speedup tag on warn bar: %q", stripANSI(lines[0]))
	}
	if !strings.Contains(stripANSI(lines[1]), "────────") {
		t.Fatalf("expected horizontal divider on line 1: %q", stripANSI(lines[1]))
	}
	if !strings.Contains(stripANSI(lines[2]), "✓") || !strings.Contains(stripANSI(lines[2]), "Task A") {
		t.Fatalf("expected completed Task A row: %q", stripANSI(lines[2]))
	}
	if !strings.Contains(stripANSI(lines[3]), "▶") || !strings.Contains(stripANSI(lines[3]), "Task B") {
		t.Fatalf("expected active Task B row: %q", stripANSI(lines[3]))
	}
	if !strings.Contains(stripANSI(lines[4]), "○") || !strings.Contains(stripANSI(lines[4]), "Task C") {
		t.Fatalf("expected queued Task C row: %q", stripANSI(lines[4]))
	}
	if !strings.Contains(stripANSI(lines[5]), "✓ Found race") {
		t.Fatalf("expected note row: %q", stripANSI(lines[5]))
	}
	if !strings.Contains(stripANSI(lines[6]), "↑↓ ±step") {
		t.Fatalf("expected help row: %q", stripANSI(lines[6]))
	}

	// Expire Task B -> Task C -> allDone
	t15 := t5.Add(10 * time.Minute)
	adv, done = gs.AdvanceIfExpired(t15)
	if !adv || done || gs.activeIdx != 2 {
		t.Fatalf("expected advance to Task C: adv=%v done=%v idx=%d", adv, done, gs.activeIdx)
	}
	t45 := t15.Add(30 * time.Minute)
	adv, done = gs.AdvanceIfExpired(t45)
	if adv || !done {
		t.Fatalf("expected allDone at end of Task C: adv=%v done=%v", adv, done)
	}
}

func TestGoalSessionSelectAndRename(t *testing.T) {
	t0 := time.Unix(1_700_000_000, 0)
	goals := []duration.Goal{
		{Title: "Alpha", Duration: 1 * time.Minute},
		{Title: "Beta", Duration: 2 * time.Minute},
		{Title: "Gamma", Duration: 3 * time.Minute},
	}
	gs := newGoalSession(0, goals, t0)
	cfg := ui.LoadConfigFromEnv(func(string) string { return "" }, true, "")

	// Advance 15s into Alpha, then switch to Gamma (2): Alpha and Beta BOTH stay open!
	t15 := t0.Add(15 * time.Second)
	if !gs.SelectGoal(2, t15) || gs.ActiveTitle() != "Gamma" || gs.state.Remaining(t15) != 3*time.Minute {
		t.Fatalf("SelectGoal(2) failed: idx=%d title=%q", gs.activeIdx, gs.ActiveTitle())
	}
	if gs.done[0] || gs.done[1] || gs.done[2] {
		t.Fatalf("switching must NOT close tasks; got done=%v", gs.done)
	}
	lines := gs.RenderLines(cfg, t15, 0, false, nil, false, "", false, "", false, "", false, 80, 24)
	if !strings.Contains(stripANSI(lines[2]), "○") || !strings.Contains(stripANSI(lines[3]), "○") || !strings.Contains(stripANSI(lines[4]), "▶") {
		t.Fatalf("expected ○ Alpha, ○ Beta, ▶ Gamma; got %v", lines)
	}

	// Switch back to Alpha at t15+20s: Alpha resumes with 45s remaining!
	t35 := t15.Add(20 * time.Second)
	if !gs.SelectGoal(0, t35) || gs.ActiveTitle() != "Alpha" || gs.state.Remaining(t35) != 45*time.Second {
		t.Fatalf("Alpha remaining = %v, want 45s", gs.state.Remaining(t35))
	}

	// Close Alpha with CloseActive (→): marks ONLY Alpha done and moves to Beta (index 1)
	adv, allDone := gs.CloseActive(t35)
	if !adv || allDone || !gs.done[0] || gs.done[1] || gs.done[2] || gs.activeIdx != 1 {
		t.Fatalf("CloseActive on Alpha unexpected: adv=%v allDone=%v done=%v idx=%d", adv, allDone, gs.done, gs.activeIdx)
	}

	// Reopen Alpha with ReopenTask (←): uncloses Alpha and resumes at 45s!
	t40 := t35.Add(5 * time.Second)
	if !gs.ReopenTask(t40) || gs.done[0] || gs.activeIdx != 0 || gs.state.Remaining(t40) != 45*time.Second {
		t.Fatalf("ReopenTask failed: done=%v idx=%d rem=%v", gs.done, gs.activeIdx, gs.state.Remaining(t40))
	}

	// Closing all 3 tasks via CloseActive completes the session
	adv, allDone = gs.CloseActive(t40) // closes Alpha -> Beta
	if !adv || allDone {
		t.Fatalf("expected advance to Beta")
	}
	adv, allDone = gs.CloseActive(t40) // closes Beta -> Gamma
	if !adv || allDone {
		t.Fatalf("expected advance to Gamma")
	}
	adv, allDone = gs.CloseActive(t40) // closes Gamma -> allDone!
	if adv || !allDone {
		t.Fatalf("expected allDone after closing all 3 tasks: adv=%v allDone=%v", adv, allDone)
	}

	// Wrapping NextGoal / PrevGoal & RenameActive
	gs2 := newGoalSession(0, goals, t0)
	if !gs2.NextGoal(t0) || gs2.ActiveTitle() != "Beta" {
		t.Fatalf("NextGoal failed: idx=%d title=%q", gs2.activeIdx, gs2.ActiveTitle())
	}
	if !gs2.PrevGoal(t0) || gs2.ActiveTitle() != "Alpha" {
		t.Fatalf("PrevGoal failed: idx=%d title=%q", gs2.activeIdx, gs2.ActiveTitle())
	}
	if !gs2.RenameActive("Alpha v2") || gs2.ActiveTitle() != "Alpha v2" {
		t.Fatalf("RenameActive failed: title=%q", gs2.ActiveTitle())
	}
}

func TestGoalSessionHeightClamping(t *testing.T) {
	t0 := time.Unix(1_700_000_000, 0)
	goals := []duration.Goal{
		{Title: "One", Duration: 1 * time.Minute},
		{Title: "Two", Duration: 2 * time.Minute},
		{Title: "Three", Duration: 3 * time.Minute},
	}
	gs := newGoalSession(0, goals, t0)
	cfg := ui.LoadConfigFromEnv(func(string) string { return "" }, true, "")

	// Tiny 2-row viewport: progress bar must stay visible on Line 0
	lines2 := gs.RenderLines(cfg, t0, 0, false, nil, false, "", false, "", false, "", false, 80, 2)
	if len(lines2) != 1 || !strings.Contains(stripANSI(lines2[0]), "01:00 / 01:00") {
		t.Fatalf("expected only progress bar in 2-row height, got %d lines: %v", len(lines2), lines2)
	}

	// 4-row viewport: bar + divider + 2 task rows including active task
	gs.SelectGoal(2, t0)
	lines4 := gs.RenderLines(cfg, t0, 0, false, nil, false, "", false, "", false, "", false, 80, 4)
	if len(lines4) != 4 || !strings.Contains(stripANSI(lines4[0]), "03:00 / 03:00") {
		t.Fatalf("expected 4 lines with active progress bar on line 0, got %d: %v", len(lines4), lines4)
	}
	if !strings.Contains(stripANSI(lines4[3]), "Three") {
		t.Fatalf("expected active task Three in clamped window, got %q", stripANSI(lines4[3]))
	}
}

func TestKeyParserSplitCSI(t *testing.T) {
	var p ui.KeyParser

	// Split across 3 reads: ESC, [, A
	if ev := p.Feed([]byte{0x1b}); len(ev) != 0 {
		t.Fatalf("unexpected event after ESC: %v", ev)
	}
	if ev := p.Feed([]byte{'['}); len(ev) != 0 {
		t.Fatalf("unexpected event after ESC[: %v", ev)
	}
	if ev := p.Feed([]byte{'A'}); len(ev) != 1 || ev[0] != ui.KeyUp {
		t.Fatalf("expected [KeyUp], got %v", ev)
	}

	// Split across 2 reads: ESC[, B
	if ev := p.Feed([]byte("\x1b[")); len(ev) != 0 {
		t.Fatalf("unexpected event after ESC[: %v", ev)
	}
	if ev := p.Feed([]byte{'B'}); len(ev) != 1 || ev[0] != ui.KeyDown {
		t.Fatalf("expected [KeyDown], got %v", ev)
	}

	// SS3 sequences
	if ev := p.Feed([]byte("\x1bOA\x1bOB")); len(ev) != 2 || ev[0] != ui.KeyUp || ev[1] != ui.KeyDown {
		t.Fatalf("expected [KeyUp KeyDown] for SS3, got %v", ev)
	}

	// Coalesced burst with ignored CSI sequences and left/right arrows
	burst := []byte("\x1b[F\x1b[5~\x1b[A\x1b[B\x1b[C\x1b[D rq?a")
	ev := p.Feed(burst)
	want := []ui.KeyEvent{ui.KeyUp, ui.KeyDown, ui.KeyCloseTask, ui.KeyReopenTask, ui.KeyPause, ui.KeyReset, ui.KeyQuit, ui.KeyHelp, ui.KeyLog}
	if len(ev) != len(want) {
		t.Fatalf("burst events = %v, want %v", ev, want)
	}
	for i := range want {
		if ev[i] != want[i] {
			t.Fatalf("burst[%d] = %v, want %v", i, ev[i], want[i])
		}
	}

	// Standalone ESC followed by 'q' should emit KeyQuit
	if ev := p.Feed([]byte{0x1b, 'q'}); len(ev) != 1 || ev[0] != ui.KeyQuit {
		t.Fatalf("expected [KeyQuit] after ESC q, got %v", ev)
	}
}

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)

func stripANSI(s string) string {
	s = strings.TrimPrefix(s, "\r")
	return ansiRe.ReplaceAllString(s, "")
}

func extractBarRuneCount(t *testing.T, plain string) int {
	t.Helper()
	fields := strings.Fields(plain)
	if len(fields) < 2 {
		t.Fatalf("unexpected plain line format: %q", plain)
	}
	return utf8.RuneCountInString(fields[1])
}

func TestRenderLineStates(t *testing.T) {
	cfg := ui.LoadConfigFromEnv(func(string) string { return "" }, false, "")

	// Running state (<1h -> mm:ss, default ▶)
	runLine := ui.RenderProgressLine(ui.LineOptions{
		Config:    cfg,
		Elapsed:   676 * time.Second,
		Remaining: 1124 * time.Second,
		BarWidth:  ui.DefaultBarWidth,
	})
	if !strings.Contains(runLine, cfg.PrimaryColor+"▶") {
		t.Fatalf("expected primary ▶, got %q", runLine)
	}
	plainRun := stripANSI(runLine)
	if !strings.Contains(plainRun, "37.6%") || !strings.Contains(plainRun, "18:44 / 30:00") {
		t.Fatalf("unexpected running line: %q", plainRun)
	}
	if got := extractBarRuneCount(t, plainRun); got != 24 {
		t.Fatalf("running bar width = %d, want 24", got)
	}

	// >= 1h remaining -> h:mm:ss
	hourLine := stripANSI(ui.RenderProgressLine(ui.LineOptions{
		Config:    cfg,
		Elapsed:   0,
		Remaining: time.Hour,
		BarWidth:  ui.DefaultBarWidth,
	}))
	if !strings.Contains(hourLine, "1:00:00 / 1:00:00") {
		t.Fatalf("expected h:mm:ss for 1h remaining, got %q", hourLine)
	}

	// Last 5% (TTIMER_WARN_PCT=5): 4s / 100s = 4% -> ◔ warnColor, pct warnColor
	warnLine := ui.RenderProgressLine(ui.LineOptions{
		Config:    cfg,
		Elapsed:   96 * time.Second,
		Remaining: 4 * time.Second,
		BarWidth:  ui.DefaultBarWidth,
	})
	if !strings.Contains(warnLine, cfg.WarnColor+"◔") {
		t.Fatalf("expected warn ◔, got %q", warnLine)
	}
	if !strings.Contains(warnLine, cfg.WarnColor+" 96.0%"+ui.ANSIReset) {
		t.Fatalf("expected warn percent in last 5%%, got %q", warnLine)
	}

	// Paused -> single-column amber mark + "paused", never "❚❚"
	pausedLine := ui.RenderProgressLine(ui.LineOptions{
		Config:    cfg,
		Elapsed:   5 * time.Minute,
		Remaining: 25 * time.Minute,
		Paused:    true,
		BarWidth:  ui.DefaultBarWidth,
	})
	if strings.Contains(pausedLine, "❚❚") {
		t.Fatalf("paused line must not contain ❚❚: %q", pausedLine)
	}
	if !strings.Contains(pausedLine, ui.ANSIAmber+ui.PausedGlyph) || !strings.Contains(pausedLine, ui.ANSIAmber+"paused") {
		t.Fatalf("expected amber single-column glyph and 'paused', got %q", pausedLine)
	}
	if got := extractBarRuneCount(t, stripANSI(pausedLine)); got != 24 {
		t.Fatalf("paused bar width = %d, want 24", got)
	}

	// Done -> ✓ green, 24x━, 100.0%, "done"
	doneLine := ui.RenderProgressLine(ui.LineOptions{
		Config:   cfg,
		Elapsed:  30 * time.Minute,
		Done:     true,
		BarWidth: ui.DefaultBarWidth,
	})
	if !strings.Contains(doneLine, ui.ANSIGreen+"✓") || !strings.Contains(doneLine, ui.ANSIGreen+"done") {
		t.Fatalf("expected green ✓ and 'done', got %q", doneLine)
	}
	plainDone := stripANSI(doneLine)
	if !strings.Contains(plainDone, strings.Repeat("━", 24)) || !strings.Contains(plainDone, "100.0%") {
		t.Fatalf("unexpected done line: %q", plainDone)
	}

	// Stopped -> × muted, "stopped"
	stopped := ui.RenderStoppedLine()
	if !strings.Contains(stopped, ui.ANSIMuted+"× stopped"+ui.ANSIReset) {
		t.Fatalf("unexpected stopped line: %q", stopped)
	}

	// Bar rune count across boundary percentages
	for _, pct := range []float64{0, 1, 37.6, 99, 100} {
		bar := stripANSI(ui.RenderBar(pct, 24, cfg.PrimaryColor, cfg.HeadColor))
		if got := utf8.RuneCountInString(bar); got != 24 {
			t.Fatalf("RenderBar(%v) rune count = %d, want 24", pct, got)
		}
	}
}

func TestStandaloneNonTTY(t *testing.T) {
	// Piped stdout and stdin: sleep and exit 0 with no output.
	cmd := exec.Command(testBinaryPath, "1s")
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if stdout.Len() > 0 {
		t.Fatalf("expected 0 bytes output for non-TTY standalone, got %q", stdout.String())
	}

	// Piped stdin with PTY stdout: must still sleep without touching terminal mode or printing.
	ptmx, tty, err := pty.Open()
	if err != nil {
		t.Fatalf("pty.Open failed: %v", err)
	}
	t.Cleanup(func() {
		_ = tty.Close()
		_ = ptmx.Close()
	})
	origTermios, err := ui.GetTermios(int(tty.Fd()))
	if err != nil {
		t.Fatalf("GetTermios failed: %v", err)
	}

	cmd2 := exec.Command(testBinaryPath, "1s")
	cmd2.Stdin = bytes.NewReader(nil)
	cmd2.Stdout = tty
	cmd2.Stderr = tty
	if err := cmd2.Run(); err != nil {
		t.Fatalf("unexpected error with piped stdin + PTY stdout: %v", err)
	}
	afterTermios, err := ui.GetTermios(int(tty.Fd()))
	if err != nil {
		t.Fatalf("GetTermios after failed: %v", err)
	}
	if afterTermios.Lflag != origTermios.Lflag {
		t.Fatalf("termios Lflag changed when stdin was non-TTY: got %#x, want %#x", afterTermios.Lflag, origTermios.Lflag)
	}
}

type ptyCapture struct {
	mu       sync.Mutex
	buf      bytes.Buffer
	notifyCh chan struct{}
}

func startPTYCapture(t *testing.T, ptmx *os.File) *ptyCapture {
	t.Helper()
	c := &ptyCapture{
		notifyCh: make(chan struct{}, 1),
	}
	go func() {
		tmp := make([]byte, 1024)
		for {
			n, err := ptmx.Read(tmp)
			if n > 0 {
				c.mu.Lock()
				c.buf.Write(tmp[:n])
				c.mu.Unlock()
				select {
				case c.notifyCh <- struct{}{}:
				default:
				}
			}
			if err != nil {
				return
			}
		}
	}()
	return c
}

func (c *ptyCapture) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.String()
}

func (c *ptyCapture) waitFor(t *testing.T, timeout time.Duration, pred func(string) bool, desc string) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		s := c.String()
		if pred(s) {
			return s
		}
		rem := time.Until(deadline)
		if rem <= 0 {
			t.Fatalf("timeout waiting for %s; captured output: %q", desc, s)
		}
		select {
		case <-c.notifyCh:
		case <-time.After(rem):
		}
	}
}

func startInPTY(t *testing.T, extraEnv []string, args ...string) (ptmx, tty *os.File, orig *unix.Termios, cmd *exec.Cmd, cap *ptyCapture) {
	t.Helper()
	var err error
	ptmx, tty, err = pty.Open()
	if err != nil {
		t.Fatalf("pty.Open failed: %v", err)
	}
	t.Cleanup(func() {
		_ = tty.Close()
		_ = ptmx.Close()
	})

	orig, err = ui.GetTermios(int(tty.Fd()))
	if err != nil {
		t.Fatalf("GetTermios failed: %v", err)
	}

	cap = startPTYCapture(t, ptmx)

	cmd = exec.Command(testBinaryPath, args...)
	if len(extraEnv) > 0 {
		cmd.Env = append(os.Environ(), extraEnv...)
	}
	cmd.Stdin = tty
	cmd.Stdout = tty
	cmd.Stderr = tty
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid:  true,
		Setctty: true,
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("cmd.Start failed: %v", err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil && cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	return ptmx, tty, orig, cmd, cap
}

func waitExitCode(t *testing.T, cmd *exec.Cmd, timeout time.Duration) int {
	t.Helper()
	ch := make(chan error, 1)
	go func() { ch <- cmd.Wait() }()
	select {
	case err := <-ch:
		if err == nil {
			return 0
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.ExitCode()
		}
		t.Fatalf("cmd.Wait error: %v", err)
		return -1
	case <-time.After(timeout):
		t.Fatalf("timeout waiting for process to exit")
		return -1
	}
}

func assertTermiosRestored(t *testing.T, ptmx, tty *os.File, orig *unix.Termios) {
	t.Helper()
	after, err := ui.GetTermios(int(tty.Fd()))
	if errors.Is(err, unix.ENOTTY) {
		after, err = ui.GetTermios(int(ptmx.Fd()))
	}
	if err != nil {
		t.Fatalf("GetTermios after exit failed: %v", err)
	}
	mask := uint64(unix.ICANON | unix.ECHO | unix.ISIG)
	if (uint64(after.Lflag) & mask) != (uint64(orig.Lflag) & mask) {
		t.Fatalf("termios Lflag not restored: got %#x, want %#x", after.Lflag, orig.Lflag)
	}
}

func TestStandalonePTYCtrlCAndTermios(t *testing.T) {
	ptmx, tty, orig, cmd, cap := startInPTY(t, nil, "5m")

	cap.waitFor(t, 3*time.Second, func(s string) bool {
		return strings.Contains(s, "▶") && strings.Contains(s, "05:00")
	}, "initial running line")

	active, err := ui.GetTermios(int(tty.Fd()))
	if err != nil {
		t.Fatalf("GetTermios while running failed: %v", err)
	}
	if active.Lflag&unix.ICANON != 0 {
		t.Fatalf("expected ICANON disabled while running, got Lflag=%#x", active.Lflag)
	}
	if active.Lflag&unix.ECHO != 0 {
		t.Fatalf("expected ECHO disabled while running, got Lflag=%#x", active.Lflag)
	}
	if active.Lflag&unix.ISIG == 0 {
		t.Fatalf("expected ISIG enabled while running, got Lflag=%#x", active.Lflag)
	}

	if _, err := ptmx.Write([]byte{0x03}); err != nil {
		t.Fatalf("failed writing Ctrl+C: %v", err)
	}

	code := waitExitCode(t, cmd, 3*time.Second)
	if code != 130 {
		t.Fatalf("expected exit code 130 on Ctrl+C, got %d", code)
	}

	assertTermiosRestored(t, ptmx, tty, orig)

	time.Sleep(50 * time.Millisecond)
	out := cap.String()
	if !strings.HasSuffix(out, "\r\x1b[K") {
		t.Fatalf("expected output to end with cleared line \\r\\x1b[K on SIGINT, got %q", out)
	}
	if strings.Contains(out, "stopped") {
		t.Fatalf("SIGINT must clear line without printing 'stopped', got %q", out)
	}
}

func TestStandalonePTYQuitKey(t *testing.T) {
	ptmx, tty, orig, cmd, cap := startInPTY(t, nil, "5m")

	cap.waitFor(t, 3*time.Second, func(s string) bool {
		return strings.Contains(s, "▶")
	}, "initial running line")

	if _, err := ptmx.Write([]byte{'q'}); err != nil {
		t.Fatalf("failed writing 'q': %v", err)
	}

	code := waitExitCode(t, cmd, 3*time.Second)
	if code != 130 {
		t.Fatalf("expected exit code 130 on 'q', got %d", code)
	}

	assertTermiosRestored(t, ptmx, tty, orig)

	out := cap.waitFor(t, time.Second, func(s string) bool {
		return strings.Contains(s, "×") && strings.Contains(s, "stopped") && strings.HasSuffix(s, "\n")
	}, "stopped line")
	if !strings.Contains(out, ui.ANSIMuted+"× stopped"+ui.ANSIReset) {
		t.Fatalf("expected muted '× stopped', got %q", out)
	}
}

func TestStandalonePTYKeysAndSplitCSI(t *testing.T) {
	ptmx, tty, orig, cmd, cap := startInPTY(t, nil, "30m")

	cap.waitFor(t, 3*time.Second, func(s string) bool {
		return strings.Contains(s, "30:00")
	}, "30:00 initial render")

	// Send split CSI Up arrow across 3 writes: ESC, [, A
	for _, b := range []byte{0x1b, '[', 'A'} {
		if _, err := ptmx.Write([]byte{b}); err != nil {
			t.Fatalf("write byte %#x failed: %v", b, err)
		}
		time.Sleep(20 * time.Millisecond)
	}

	cap.waitFor(t, 3*time.Second, func(s string) bool {
		return strings.Contains(s, "35:00")
	}, "35:00 after split Up arrow")

	// Space to pause
	if _, err := ptmx.Write([]byte{' '}); err != nil {
		t.Fatalf("write Space failed: %v", err)
	}
	out := cap.waitFor(t, 3*time.Second, func(s string) bool {
		return strings.Contains(s, ui.PausedGlyph) && strings.Contains(s, "paused")
	}, "paused indicator")
	if strings.Contains(out, "❚❚") {
		t.Fatalf("output must not contain ❚❚, got %q", out)
	}

	// 'r' to reset
	if _, err := ptmx.Write([]byte{'r'}); err != nil {
		t.Fatalf("write 'r' failed: %v", err)
	}
	cap.waitFor(t, 3*time.Second, func(s string) bool {
		idx := strings.LastIndex(s, "paused")
		if idx < 0 {
			return false
		}
		tail := s[idx:]
		return strings.Contains(tail, "▶") && strings.Contains(tail, "30:00")
	}, "reset back to 30:00 running")

	// 'q' to exit cleanly
	if _, err := ptmx.Write([]byte{'q'}); err != nil {
		t.Fatalf("write 'q' failed: %v", err)
	}
	code := waitExitCode(t, cmd, 3*time.Second)
	if code != 130 {
		t.Fatalf("expected exit code 130 on 'q', got %d", code)
	}
	assertTermiosRestored(t, ptmx, tty, orig)
}

func TestStandalonePTYCompletionAndBell(t *testing.T) {
	ptmx, tty, orig, cmd, cap := startInPTY(t, nil, "1s")

	code := waitExitCode(t, cmd, 4*time.Second)
	if code != 0 {
		t.Fatalf("expected exit code 0 on completion, got %d", code)
	}

	assertTermiosRestored(t, ptmx, tty, orig)

	out := cap.waitFor(t, time.Second, func(s string) bool {
		return strings.Contains(s, "done") && strings.Contains(s, "\a")
	}, "done line with bell")
	if !strings.Contains(out, "✓") || !strings.Contains(out, "100.0%") {
		t.Fatalf("expected ✓ and 100.0%% in completion output, got %q", out)
	}
}

func TestStandalonePTYPomoDefaultAndEnv(t *testing.T) {
	ptmx, tty, orig, cmd, cap := startInPTY(
		t,
		[]string{"TTIMER_COLOR=cyan", "TTIMER_ICON=pomo"},
		"--pomo",
	)

	out := cap.waitFor(t, 3*time.Second, func(s string) bool {
		return strings.Contains(s, "25:00")
	}, "25:00 default pomo duration")
	if !strings.Contains(out, ui.ANSICyan) {
		t.Fatalf("expected TTIMER_COLOR=cyan in output, got %q", out)
	}

	_, _ = ptmx.Write([]byte{'q'})
	code := waitExitCode(t, cmd, 3*time.Second)
	if code != 130 {
		t.Fatalf("expected exit code 130 on 'q', got %d", code)
	}
	assertTermiosRestored(t, ptmx, tty, orig)
}

func TestStandalonePTYMultiGoalQueue(t *testing.T) {
	ptmx, tty, orig, cmd, cap := startInPTY(
		t,
		nil,
		"--pomo", "--goal", "First (1s); Second (1s)",
	)

	code := waitExitCode(t, cmd, 6*time.Second)
	if code != 0 {
		t.Fatalf("expected exit code 0 after multi-goal completion, got %d", code)
	}
	assertTermiosRestored(t, ptmx, tty, orig)

	out := cap.waitFor(t, time.Second, func(s string) bool {
		return strings.Contains(s, "done") && strings.Contains(s, "Second")
	}, "completed multi-goal output")
	if !strings.Contains(out, "First") || !strings.Contains(out, "Second") {
		t.Fatalf("expected both goals in output, got %q", out)
	}
}

func TestStandalonePTYHelpAndNote(t *testing.T) {
	ptmx, tty, orig, cmd, cap := startInPTY(t, nil, "10m")

	cap.waitFor(t, 3*time.Second, func(s string) bool {
		return strings.Contains(s, "10:00")
	}, "initial 10:00")

	// Toggle '?' help on
	_, _ = ptmx.Write([]byte{'?'})
	cap.waitFor(t, 2*time.Second, func(s string) bool {
		plain := stripANSI(s)
		return strings.Contains(plain, "±step") && strings.Contains(plain, "? hide")
	}, "inline help line")

	// Open 'a' note prompt and type a note (including 'q' which must NOT quit while editing)
	_, _ = ptmx.Write([]byte{'a'})
	cap.waitFor(t, 2*time.Second, func(s string) bool {
		return strings.Contains(stripANSI(s), "enter save")
	}, "inline note prompt")

	_, _ = ptmx.Write([]byte("quick fix\r"))
	cap.waitFor(t, 2*time.Second, func(s string) bool {
		plain := stripANSI(s)
		idx := strings.LastIndex(plain, "quick fix")
		return idx >= 0 && !strings.Contains(plain[idx:], "enter save")
	}, "saved note line")

	// Now 'q' quits
	_, _ = ptmx.Write([]byte{'q'})
	code := waitExitCode(t, cmd, 3*time.Second)
	if code != 130 {
		t.Fatalf("expected exit code 130 on 'q', got %d", code)
	}
	assertTermiosRestored(t, ptmx, tty, orig)
}

func TestStandalonePTYAddGoalInteractive(t *testing.T) {
	ptmx, tty, orig, cmd, cap := startInPTY(t, nil, "--pomo")

	cap.waitFor(t, 3*time.Second, func(s string) bool {
		return strings.Contains(stripANSI(s), "25:00")
	}, "25:00 pomo start")

	// Press 'g' to add a new goal interactively
	_, _ = ptmx.Write([]byte{'g'})
	cap.waitFor(t, 2*time.Second, func(s string) bool {
		return strings.Contains(stripANSI(s), "+ goal:")
	}, "interactive goal prompt")

	_, _ = ptmx.Write([]byte("Write tests (10m)\r"))
	cap.waitFor(t, 2*time.Second, func(s string) bool {
		plain := stripANSI(s)
		return strings.Contains(plain, "Pomodoro") && strings.Contains(plain, "Write tests") && strings.Contains(plain, "────────")
	}, "added goal in queue with divider")

	_, _ = ptmx.Write([]byte{'q'})
	code := waitExitCode(t, cmd, 3*time.Second)
	if code != 130 {
		t.Fatalf("expected exit code 130 on 'q', got %d", code)
	}
	assertTermiosRestored(t, ptmx, tty, orig)
}

func TestStandalonePTYResizeReflow(t *testing.T) {
	ptmx, tty, orig, cmd, cap := startInPTY(
		t,
		nil,
		"--pomo", "--goal", "Fix auth race (20s); Fix Landing page (30s); Develop a feature N (1m)",
	)

	if err := pty.Setsize(ptmx, &pty.Winsize{Rows: 24, Cols: 80}); err != nil {
		t.Fatalf("pty.Setsize 80x24 failed: %v", err)
	}

	cap.waitFor(t, 3*time.Second, func(s string) bool {
		return strings.Contains(stripANSI(s), "Develop a feature N")
	}, "initial 5-line multi-goal render")

	// Wait slightly so at least one frame was rendered at 80 cols before shrinking
	time.Sleep(150 * time.Millisecond)

	// Shrink PTY 80 -> 50: five 59-col lines reflow to 10 rows -> must emit \x1b[9A\r\x1b[J
	if err := pty.Setsize(ptmx, &pty.Winsize{Rows: 24, Cols: 50}); err != nil {
		t.Fatalf("pty.Setsize 50x24 failed: %v", err)
	}

	cap.waitFor(t, 2*time.Second, func(s string) bool {
		return strings.Contains(s, "\x1b[9A\r\x1b[J")
	}, "reflow-aware \\x1b[9A\\r\\x1b[J after shrink")

	_, _ = ptmx.Write([]byte{'q'})
	code := waitExitCode(t, cmd, 3*time.Second)
	if code != 130 {
		t.Fatalf("expected exit code 130 on 'q', got %d", code)
	}
	assertTermiosRestored(t, ptmx, tty, orig)
}

func TestStandalonePTYSwitchAndRenameTask(t *testing.T) {
	ptmx, tty, orig, cmd, cap := startInPTY(
		t,
		nil,
		"--pomo", "--goal", "Alpha (1m); Beta (2m); Gamma (3m)",
	)

	cap.waitFor(t, 3*time.Second, func(s string) bool {
		return strings.Contains(stripANSI(s), "01:00 / 01:00")
	}, "initial Alpha active")

	// Press '3' to jump directly from Alpha to Gamma: BOTH Alpha and Beta remain open ○!
	_, _ = ptmx.Write([]byte{'3'})
	cap.waitFor(t, 2*time.Second, func(s string) bool {
		plain := stripANSI(s)
		idx := strings.LastIndex(plain, "🍅")
		if idx < 0 {
			return false
		}
		frame := plain[idx:]
		return strings.Contains(frame, "03:00 / 03:00") && !strings.Contains(frame, "✓") &&
			strings.Contains(frame, "○") && strings.Contains(frame, "Alpha") && strings.Contains(frame, "Beta")
	}, "switched to Gamma leaving Alpha and Beta open")

	// Press → (\x1b[C) to close Gamma (✓) and move focus to Alpha
	_, _ = ptmx.Write([]byte("\x1b[C"))
	cap.waitFor(t, 2*time.Second, func(s string) bool {
		plain := stripANSI(s)
		idx := strings.LastIndex(plain, "🍅")
		if idx < 0 {
			return false
		}
		frame := plain[idx:]
		return strings.Contains(frame, "✓") && strings.Contains(frame, "Gamma") &&
			strings.Contains(frame, "▶") && strings.Contains(frame, "Alpha")
	}, "closed Gamma via right arrow")

	// Press ← (\x1b[D) to reopen Gamma (▶)
	_, _ = ptmx.Write([]byte("\x1b[D"))
	cap.waitFor(t, 2*time.Second, func(s string) bool {
		plain := stripANSI(s)
		idx := strings.LastIndex(plain, "🍅")
		if idx < 0 {
			return false
		}
		frame := plain[idx:]
		return !strings.Contains(frame, "✓") &&
			strings.Contains(frame, "▶") && strings.Contains(frame, "Gamma")
	}, "reopened Gamma via left arrow")

	// Press 'e' to rename Gamma (5 chars) -> backspace 5x + "Renamed\r"
	_, _ = ptmx.Write([]byte{'e'})
	cap.waitFor(t, 2*time.Second, func(s string) bool {
		return strings.Contains(stripANSI(s), "rename: Gamma")
	}, "inline rename prompt prefilled with Gamma")

	_, _ = ptmx.Write([]byte("\x7f\x7f\x7f\x7f\x7fRenamed\r"))
	cap.waitFor(t, 2*time.Second, func(s string) bool {
		plain := stripANSI(s)
		idx := strings.LastIndex(plain, "Renamed")
		return idx >= 0 && !strings.Contains(plain[idx:], "rename:")
	}, "renamed task visible in UI")

	_, _ = ptmx.Write([]byte{'q'})
	code := waitExitCode(t, cmd, 3*time.Second)
	if code != 130 {
		t.Fatalf("expected exit code 130 on 'q', got %d", code)
	}
	assertTermiosRestored(t, ptmx, tty, orig)
}

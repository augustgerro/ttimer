package ui

import (
	"bytes"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)

func stripANSI(s string) string {
	return ansiRe.ReplaceAllString(s, "")
}

func TestLoadConfigEnvAndAutoIcons(t *testing.T) {
	// Default non-pomo
	cfg := LoadConfigFromEnv(func(string) string { return "" }, false, "")
	if cfg.WarnPct != 5.0 {
		t.Fatalf("default WarnPct = %v, want 5", cfg.WarnPct)
	}
	if cfg.Icon.Preset != "default" || cfg.Icon.FrameAt(0) != "▶" {
		t.Fatalf("unexpected default icon: %+v", cfg.Icon)
	}
	if !strings.Contains(cfg.PrimaryColor, "\x1b[38;2;94;234;212m") {
		t.Fatalf("unexpected default primary color: %q", cfg.PrimaryColor)
	}

	// Default pomo
	pomoCfg := LoadConfigFromEnv(func(string) string { return "" }, true, "")
	if pomoCfg.Icon.Preset != "pomo" || pomoCfg.Icon.FrameAt(0) != "🍅" || pomoCfg.Icon.Width != 2 {
		t.Fatalf("expected 🍅 pomo icon, got %+v", pomoCfg.Icon)
	}
	if !strings.Contains(pomoCfg.PrimaryColor, "\x1b[38;2;255;107;107m") {
		t.Fatalf("expected coral primary color for pomo, got %q", pomoCfg.PrimaryColor)
	}

	// Auto command detection
	mouseCfg := LoadConfigFromEnv(func(string) string { return "" }, false, "./mouser.sh")
	if mouseCfg.Icon.Preset != "mouse" || mouseCfg.Icon.FrameAt(0) != "🐭" || mouseCfg.Icon.Width != 2 {
		t.Fatalf("expected 🐭 mouse icon for mouser.sh, got %+v", mouseCfg.Icon)
	}
	cogCfg := LoadConfigFromEnv(func(string) string { return "" }, false, "./ci/build.sh")
	if cogCfg.Icon.Preset != "cog" || cogCfg.Icon.FrameAt(0) != "⚙" {
		t.Fatalf("expected ⚙ cog icon for build.sh, got %+v", cogCfg.Icon)
	}
	spinCfg := LoadConfigFromEnv(func(string) string { return "spinner" }, false, "")
	if spinCfg.Icon.Preset != "spinner" || !spinCfg.Icon.Animated || spinCfg.Icon.FrameAt(0) != "⠋" {
		t.Fatalf("expected animated spinner icon, got %+v", spinCfg.Icon)
	}

	// Explicit env overrides including 0 warn disable and custom emoji
	env := map[string]string{
		"TTIMER_COLOR":      "cyan",
		"TTIMER_WARN_COLOR": "#f00",
		"TTIMER_WARN_PCT":   "0",
		"TTIMER_ICON":       "🍅",
	}
	customCfg := LoadConfigFromEnv(func(k string) string { return env[k] }, false, "")
	if customCfg.PrimaryColor != ANSICyan {
		t.Fatalf("expected ANSICyan, got %q", customCfg.PrimaryColor)
	}
	if customCfg.WarnColor != "\x1b[38;2;255;0;0m" {
		t.Fatalf("expected #f00 truecolor, got %q", customCfg.WarnColor)
	}
	if customCfg.WarnPct != 0 {
		t.Fatalf("expected WarnPct 0, got %v", customCfg.WarnPct)
	}
	if customCfg.Icon.Preset != "custom" || customCfg.Icon.FrameAt(0) != "🍅" {
		t.Fatalf("expected custom 🍅 icon, got %+v", customCfg.Icon)
	}
}

func TestKeyParserAndNoteEditor(t *testing.T) {
	var kp KeyParser
	evs := kp.Feed([]byte("\x1b[A\x1b[B\x1b[C\x1b[D\x1bOC\x1bOD\x1b[Z ?age\t19rq"))
	want := []KeyEvent{
		KeyUp, KeyDown, KeyCloseTask, KeyReopenTask, KeyCloseTask, KeyReopenTask, KeyPrevTask,
		KeyPause, KeyHelp, KeyLog, KeyAddGoal, KeyRename, KeyNextTask,
		KeyTask1, KeyTask9, KeyReset, KeyQuit,
	}
	if len(evs) != len(want) {
		t.Fatalf("got %v, want %v", evs, want)
	}
	for i := range want {
		if evs[i] != want[i] {
			t.Fatalf("evs[%d] = %v, want %v", i, evs[i], want[i])
		}
	}

	var ne NoteEditor
	ne.Start()
	if _, done, cancelled := ne.Feed([]byte("Locked mutex")); done || cancelled {
		t.Fatalf("unexpected commit/cancel while typing")
	}
	if _, done, cancelled := ne.Feed([]byte{0x7f, 'X'}); done || cancelled {
		t.Fatalf("unexpected commit/cancel on backspace")
	}
	committed, done, cancelled := ne.Feed([]byte{'\r'})
	if !done || cancelled || committed != "Locked muteX" {
		t.Fatalf("got (%q, done=%v, cancelled=%v), want ('Locked muteX', true, false)", committed, done, cancelled)
	}

	// StartWith pre-fills draft and allows backspace editing
	ne.StartWith("Alpha")
	if _, done, cancelled := ne.Feed([]byte{0x7f, 0x7f, 'g', 'a'}); done || cancelled {
		t.Fatalf("unexpected commit/cancel during StartWith edit")
	}
	committed, done, cancelled = ne.Feed([]byte{'\n'})
	if !done || cancelled || committed != "Alpga" {
		t.Fatalf("StartWith edit got (%q, done=%v, cancelled=%v), want ('Alpga', true, false)", committed, done, cancelled)
	}

	ne.Start()
	ne.Feed([]byte("discard me"))
	_, done, cancelled = ne.Feed([]byte{0x1b})
	if !cancelled || done || ne.Active {
		t.Fatalf("expected ESC to cancel note editor")
	}
}

func TestRenderProgressLineAndWarnThreshold(t *testing.T) {
	cfg := LoadConfigFromEnv(func(string) string { return "" }, false, "")

	// Running at 37.6% (1124s / 1800s -> 62.4% remaining, not warn)
	line := RenderProgressLine(LineOptions{
		Config:    cfg,
		Elapsed:   676 * time.Second,
		Remaining: 1124 * time.Second,
		BarWidth:  24,
	})
	plain := stripANSI(line)
	if !strings.Contains(plain, "37.6%") || !strings.Contains(plain, "18:44 / 30:00") {
		t.Fatalf("unexpected running line: %q", plain)
	}
	fields := strings.Fields(plain)
	if got := utf8.RuneCountInString(fields[1]); got != 24 {
		t.Fatalf("bar rune count = %d, want 24", got)
	}

	// 5% threshold: 24s / 600s = 4% <= 5% -> warn
	warnLine := RenderProgressLine(LineOptions{
		Config:        cfg,
		Elapsed:       576 * time.Second,
		Remaining:     24 * time.Second,
		BarWidth:      24,
		Tag:           "Fix Landing page",
		TagPrefix:     "  ",
		SpeedupSuffix: true,
	})
	if !strings.Contains(warnLine, cfg.WarnColor+"◔") {
		t.Fatalf("expected warn glyph ◔ in %q", warnLine)
	}
	if !strings.Contains(stripANSI(warnLine), "Fix Landing page · speedup") {
		t.Fatalf("expected speedup suffix in %q", stripANSI(warnLine))
	}

	// Paused: single-column ‖, never ❚❚
	pausedLine := RenderProgressLine(LineOptions{
		Config:    cfg,
		Elapsed:   5 * time.Minute,
		Remaining: 25 * time.Minute,
		Paused:    true,
		BarWidth:  24,
	})
	if strings.Contains(pausedLine, "❚❚") {
		t.Fatalf("must not use 2-col ❚❚: %q", pausedLine)
	}
	if !strings.Contains(pausedLine, ANSIAmber+PausedGlyph) || !strings.Contains(pausedLine, ANSIAmber+"paused") {
		t.Fatalf("expected amber paused line, got %q", pausedLine)
	}
}

func TestInlineRegionGrowShrinkClearFinalize(t *testing.T) {
	var buf bytes.Buffer
	var r InlineRegion

	r.Render(&buf, []string{"line1"})
	if len(r.lastLineWidths) != 1 {
		t.Fatalf("len(lastLineWidths) = %d, want 1", len(r.lastLineWidths))
	}

	buf.Reset()
	r.Render(&buf, []string{"line1", "line2", "line3"})
	if len(r.lastLineWidths) != 3 || !strings.Contains(buf.String(), "line3") {
		t.Fatalf("unexpected grow output: %q", buf.String())
	}

	// Shrink from 3 lines down to 1 line: should move up 2, clear extra lines, move back up 2
	buf.Reset()
	r.Render(&buf, []string{"only1"})
	if len(r.lastLineWidths) != 1 || !strings.Contains(buf.String(), "\x1b[2A") {
		t.Fatalf("unexpected shrink output: %q", buf.String())
	}

	buf.Reset()
	r.Finalize(&buf, []string{RenderStoppedLine()}, false)
	if len(r.lastLineWidths) != 0 || !strings.HasSuffix(buf.String(), "\n") {
		t.Fatalf("unexpected finalize output: %q", buf.String())
	}
}

func TestResponsiveBarRescalingAndNoWrap(t *testing.T) {
	cfg := LoadConfigFromEnv(func(string) string { return "" }, false, "mouser.sh")

	for _, maxW := range []int{80, 50, 45, 38, 30, 20} {
		line := RenderProgressLine(LineOptions{
			Config:    cfg,
			Elapsed:   676 * time.Second,
			Remaining: 1124 * time.Second,
			BarWidth:  DefaultBarWidth,
			MaxWidth:  maxW,
			Tag:       "mouser.sh",
			TagPrefix: "  ",
			TagColor:  ANSIGreen,
		})
		vw := VisibleWidth(line)
		if vw > maxW {
			t.Fatalf("MaxWidth=%d exceeded: VisibleWidth=%d line=%q", maxW, vw, stripANSI(line))
		}
		if maxW >= 45 && !strings.Contains(stripANSI(line), "mouser.sh") {
			t.Fatalf("expected mouser.sh tag at MaxWidth=%d, got %q", maxW, stripANSI(line))
		}
	}

	// Verify 1-col paused glyph is padded to 2 cols when icon is 2-col 🐭
	pausedLine := RenderProgressLine(LineOptions{
		Config:    cfg,
		Elapsed:   5 * time.Minute,
		Remaining: 25 * time.Minute,
		Paused:    true,
		BarWidth:  DefaultBarWidth,
	})
	if !strings.HasPrefix(stripANSI(pausedLine), PausedGlyph+"  ") {
		t.Fatalf("expected padded paused glyph to keep bar aligned, got %q", stripANSI(pausedLine))
	}
}

func TestInlineRegionTruncatesNarrowLines(t *testing.T) {
	var buf bytes.Buffer
	var r InlineRegion

	r.SetWidth(80)
	r.Render(&buf, []string{"short line", "another line"})

	buf.Reset()
	r.SetWidth(35) // maxWidth=34, resized=true
	r.Render(&buf, []string{
		"1234567890123456789012345678901234567890",
		ANSIMuted + "mouser.sh › /var/log/mouse/long-output" + ANSIReset,
	})
	out := buf.String()
	if !strings.Contains(out, "\x1b[J") {
		t.Fatalf("expected \\x1b[J clear on width change, got %q", out)
	}
	for _, seg := range strings.Split(out, "\n") {
		plain := stripANSI(strings.TrimPrefix(seg, "\r"))
		if vw := VisibleWidth(plain); vw > 34 {
			t.Fatalf("segment exceeded maxWidth 34 (got %d): %q", vw, plain)
		}
	}
}

func TestRightAlignTagAndDivider(t *testing.T) {
	cfg := LoadConfigFromEnv(func(string) string { return "" }, true, "")
	line := RenderProgressLine(LineOptions{
		Config:        cfg,
		Elapsed:       5 * time.Minute,
		Remaining:     20 * time.Minute,
		BarWidth:      20,
		AlignWidth:    72,
		RightAlignTag: true,
		Tag:           "Develop a feature N",
		TagColor:      ANSIMuted,
	})
	plain := stripANSI(line)
	if vw := VisibleWidth(plain); vw != 72 {
		t.Fatalf("expected right-aligned line width 72, got %d (%q)", vw, plain)
	}
	if !strings.HasSuffix(plain, "Develop a feature N") {
		t.Fatalf("expected flush-right tag, got %q", plain)
	}

	div := stripANSI(RenderDivider(72))
	if vw := VisibleWidth(div); vw != 72 {
		t.Fatalf("divider width = %d, want 72", vw)
	}
	if got := RuneWidth('☕'); got != 2 {
		t.Fatalf("RuneWidth('☕') = %d, want 2", got)
	}
}

func TestInlineRegionReflowCursorUpOnShrink(t *testing.T) {
	var buf bytes.Buffer
	var r InlineRegion

	line72 := strings.Repeat("x", 72)
	r.SetWidth(80)
	r.Render(&buf, []string{line72, line72, line72, line72, line72})

	// Shrink 80 -> 60: five 72-col lines reflow into 5 * ceil(72/60) = 10 physical rows -> up 9!
	buf.Reset()
	r.SetWidth(60)
	r.Render(&buf, []string{line72, line72, line72, line72, line72})
	if !strings.HasPrefix(buf.String(), "\x1b[9A\r\x1b[J") {
		t.Fatalf("expected \\x1b[9A\\r\\x1b[J on 80->60 shrink, got %q", buf.String())
	}

	// Shrink 60 -> 45: five 59-col lines reflow into 5 * ceil(59/45) = 10 physical rows -> up 9!
	buf.Reset()
	r.SetWidth(45)
	r.Render(&buf, []string{line72, line72, line72, line72, line72})
	if !strings.HasPrefix(buf.String(), "\x1b[9A\r\x1b[J") {
		t.Fatalf("expected \\x1b[9A\\r\\x1b[J on 60->45 shrink, got %q", buf.String())
	}

	// Widen 45 -> 80: 5 lines of 44 cols stay 5 rows -> up 4!
	buf.Reset()
	r.SetWidth(80)
	r.Render(&buf, []string{line72, line72, line72, line72, line72})
	if !strings.HasPrefix(buf.String(), "\x1b[4A\r\x1b[J") {
		t.Fatalf("expected \\x1b[4A\\r\\x1b[J on 45->80 widen, got %q", buf.String())
	}
}


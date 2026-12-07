package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/term"
)

// Icon describes the left-side status glyph or animation frames.
type Icon struct {
	Frames   []string
	Animated bool
	Preset   string
	Width    int
}

// TermSize returns the terminal width and height for fd, defaulting to 80x24 if unavailable.
func TermSize(fd int) (int, int) {
	w, h, err := term.GetSize(fd)
	if err != nil {
		return 80, 24
	}
	if w <= 0 {
		w = 80
	}
	if h <= 0 {
		h = 24
	}
	return w, h
}

// TermWidth returns the terminal column width for fd, defaulting to 80 if unavailable.
func TermWidth(fd int) int {
	w, _ := TermSize(fd)
	return w
}

// FrameAt returns the icon glyph for the given ~100ms UI tick.
func (ic Icon) FrameAt(tick int) string {
	if len(ic.Frames) == 0 {
		return "▶"
	}
	if !ic.Animated || len(ic.Frames) == 1 {
		return ic.Frames[0]
	}
	div := 2
	if ic.Preset == "pomo" {
		div = 5
	}
	if tick < 0 {
		tick = 0
	}
	return ic.Frames[(tick/div)%len(ic.Frames)]
}

// Config holds styling and warning settings loaded from TTIMER_* env vars.
type Config struct {
	PrimaryColor  string
	HeadColor     string
	WarnColor     string
	WarnHeadColor string
	WarnPct       float64
	Icon          Icon
}

// LoadConfig reads TTIMER_COLOR, TTIMER_WARN_PCT, TTIMER_WARN_COLOR, and TTIMER_ICON
// from the process environment.
func LoadConfig(pomo bool, cmdName string) Config {
	return LoadConfigFromEnv(os.Getenv, pomo, cmdName)
}

// LoadConfigFromEnv parses environment variables using the supplied lookup function.
func LoadConfigFromEnv(getenv func(string) string, pomo bool, cmdName string) Config {
	defaultPrimaryHex := "#5eead4"
	if pomo {
		defaultPrimaryHex = "#ff6b6b"
	}
	primary, head, _ := parseColor(defaultPrimaryHex)
	if v := strings.TrimSpace(getenv("TTIMER_COLOR")); v != "" {
		if p, h, ok := parseColor(v); ok {
			primary, head = p, h
		}
	}

	warnColor, warnHead, _ := parseColor("#ff6b6b")
	if v := strings.TrimSpace(getenv("TTIMER_WARN_COLOR")); v != "" {
		if w, wh, ok := parseColor(v); ok {
			warnColor, warnHead = w, wh
		}
	}

	warnPct := 5.0
	if v := strings.TrimSpace(getenv("TTIMER_WARN_PCT")); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil && f >= 0 && f <= 100 {
			warnPct = f
		}
	}

	icon := resolveIcon(strings.TrimSpace(getenv("TTIMER_ICON")), pomo, cmdName)

	return Config{
		PrimaryColor:  primary,
		HeadColor:     head,
		WarnColor:     warnColor,
		WarnHeadColor: warnHead,
		WarnPct:       warnPct,
		Icon:          icon,
	}
}

func resolveIcon(spec string, pomo bool, cmdName string) Icon {
	lower := strings.ToLower(spec)
	if lower == "" || lower == "auto" {
		if pomo {
			lower = "pomo"
		} else if cmdName != "" {
			base := strings.ToLower(filepath.Base(cmdName))
			switch {
			case strings.Contains(base, "mouse"):
				lower = "mouse"
			case strings.Contains(base, "build"), strings.Contains(base, "make"),
				strings.Contains(base, "ci"), strings.Contains(base, "test"),
				strings.Contains(base, "compile"):
				lower = "cog"
			default:
				lower = "default"
			}
		} else {
			lower = "default"
		}
	}

	var ic Icon
	switch lower {
	case "default":
		ic = Icon{Frames: []string{"▶"}, Animated: false, Preset: "default"}
	case "pomo":
		ic = Icon{Frames: []string{"🍅"}, Animated: false, Preset: "pomo"}
	case "mouse":
		ic = Icon{Frames: []string{"🐭"}, Animated: false, Preset: "mouse"}
	case "cog":
		ic = Icon{Frames: []string{"⚙"}, Animated: false, Preset: "cog"}
	case "spinner":
		ic = Icon{
			Frames:   []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"},
			Animated: true,
			Preset:   "spinner",
		}
	default:
		ic = Icon{Frames: []string{spec}, Animated: false, Preset: "custom"}
	}
	ic.Width = VisibleWidth(ic.FrameAt(0))
	if ic.Width < 1 {
		ic.Width = 1
	}
	return ic
}

func parseColor(spec string) (string, string, bool) {
	s := strings.TrimSpace(spec)
	if s == "" {
		return "", "", false
	}
	switch strings.ToLower(s) {
	case "cyan":
		return "\x1b[36m", "\x1b[96m", true
	case "green":
		return "\x1b[32m", "\x1b[92m", true
	case "red":
		return "\x1b[31m", "\x1b[91m", true
	case "blue":
		return "\x1b[34m", "\x1b[94m", true
	case "amber", "yellow":
		return "\x1b[33m", "\x1b[93m", true
	}

	if !strings.HasPrefix(s, "#") {
		return "", "", false
	}
	hex := s[1:]
	var r, g, b int
	switch len(hex) {
	case 3:
		rv, err1 := strconv.ParseUint(hex[0:1], 16, 8)
		gv, err2 := strconv.ParseUint(hex[1:2], 16, 8)
		bv, err3 := strconv.ParseUint(hex[2:3], 16, 8)
		if err1 != nil || err2 != nil || err3 != nil {
			return "", "", false
		}
		r, g, b = int(rv*17), int(gv*17), int(bv*17)
	case 6:
		rv, err1 := strconv.ParseUint(hex[0:2], 16, 8)
		gv, err2 := strconv.ParseUint(hex[2:4], 16, 8)
		bv, err3 := strconv.ParseUint(hex[4:6], 16, 8)
		if err1 != nil || err2 != nil || err3 != nil {
			return "", "", false
		}
		r, g, b = int(rv), int(gv), int(bv)
	default:
		return "", "", false
	}

	hr := r + int(float64(255-r)*0.35)
	hg := g + int(float64(255-g)*0.35)
	hb := b + int(float64(255-b)*0.35)
	mainSeq := fmt.Sprintf("\x1b[38;2;%d;%d;%dm", r, g, b)
	headSeq := fmt.Sprintf("\x1b[38;2;%d;%d;%dm", hr, hg, hb)
	return mainSeq, headSeq, true
}


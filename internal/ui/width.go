package ui

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// RuneWidth returns the approximate terminal display width of r (0, 1, or 2 cells).
func RuneWidth(r rune) int {
	if r < 0x20 || r == 0x7f || r == 0x200D || (r >= 0xFE00 && r <= 0xFE0F) {
		return 0
	}
	if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Cf, r) {
		return 0
	}
	if r >= 0x1F300 ||
		r == 0x231A || r == 0x231B || r == 0x23F0 || r == 0x23F3 ||
		r == 0x2615 || r == 0x26A1 || r == 0x2705 || r == 0x2728 || r == 0x274C ||
		(r >= 0x1100 && r <= 0x115F) ||
		(r >= 0x2E80 && r <= 0xA4CF) ||
		(r >= 0xAC00 && r <= 0xD7A3) ||
		(r >= 0xF900 && r <= 0xFAFF) ||
		(r >= 0xFE10 && r <= 0xFE6F) ||
		(r >= 0xFF00 && r <= 0xFF60) ||
		(r >= 0xFFE0 && r <= 0xFFE6) {
		return 2
	}
	return 1
}

// VisibleWidth returns the display column width of s, skipping CSI ANSI escapes.
func VisibleWidth(s string) int {
	w := 0
	i := 0
	for i < len(s) {
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			j := i + 2
			for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
				j++
			}
			if j < len(s) {
				i = j + 1
				continue
			}
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		w += RuneWidth(r)
		i += size
	}
	return w
}

// TruncatePlain truncates a plain-text string to at most maxCols visible columns,
// appending "…" if truncated (when maxCols >= 1).
func TruncatePlain(s string, maxCols int) string {
	if maxCols <= 0 {
		return ""
	}
	if VisibleWidth(s) <= maxCols {
		return s
	}
	if maxCols == 1 {
		return "…"
	}
	budget := maxCols - 1 // reserve 1 cell for "…"
	var sb strings.Builder
	cols := 0
	for _, r := range s {
		rw := RuneWidth(r)
		if cols+rw > budget {
			break
		}
		sb.WriteRune(r)
		cols += rw
	}
	sb.WriteRune('…')
	return sb.String()
}

// TruncateANSI preserves ANSI escape sequences while ensuring visible width <= maxCols.
func TruncateANSI(s string, maxCols int) string {
	if maxCols <= 0 {
		return ""
	}
	if VisibleWidth(s) <= maxCols {
		return s
	}
	var sb strings.Builder
	cols := 0
	hasEscape := false
	i := 0
	for i < len(s) {
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			j := i + 2
			for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
				j++
			}
			if j < len(s) {
				sb.WriteString(s[i : j+1])
				hasEscape = true
				i = j + 1
				continue
			}
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		rw := RuneWidth(r)
		if cols+rw > maxCols {
			break
		}
		sb.WriteRune(r)
		cols += rw
		i += size
	}
	if hasEscape {
		sb.WriteString(ANSIReset)
	}
	return sb.String()
}


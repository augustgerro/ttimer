package ui

import (
	"fmt"
	"io"
	"math"
	"strings"
	"time"
)

const (
	ANSIReset  = "\x1b[0m"
	ANSICyan   = "\x1b[36m"
	ANSIGreen  = "\x1b[32m"
	ANSIAmber  = "\x1b[33m"
	ANSIRed    = "\x1b[31m"
	ANSIMuted  = "\x1b[90m"
	ANSIDim    = "\x1b[2m"
	ANSIStrike = "\x1b[9m"

	PausedGlyph     = "‖" // U+2016 single-column mark (never ❚❚ which is 2 columns)
	DefaultBarWidth = 24
)

// LineOptions configures rendering of the main timer/supervisor progress line.
type LineOptions struct {
	Config        Config
	Elapsed       time.Duration
	Remaining     time.Duration
	Paused        bool
	Done          bool
	Tick          int
	BarWidth      int
	MaxWidth      int
	AlignWidth    int
	RightAlignTag bool
	Tag           string
	TagPrefix     string
	TagColor      string
	SpeedupSuffix bool
	Indefinite    bool
}

// CeilSeconds rounds d up to whole seconds, clamping <=0 to 0.
func CeilSeconds(d time.Duration) int64 {
	if d <= 0 {
		return 0
	}
	return int64((d + time.Second - 1) / time.Second)
}

// FormatTime formats a duration as mm:ss, or h:mm:ss once an hour remains.
func FormatTime(d time.Duration) string {
	s := CeilSeconds(d)
	h := s / 3600
	m := (s % 3600) / 60
	r := s % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, r)
	}
	return fmt.Sprintf("%02d:%02d", m, r)
}

// IsWarn returns true when remaining time is within warnPct% of current total.
func IsWarn(elapsed, remaining time.Duration, paused, done bool, warnPct float64) bool {
	if done || paused || warnPct <= 0 || remaining <= 0 {
		return false
	}
	total := elapsed + remaining
	if total <= 0 {
		return false
	}
	remPct := (float64(remaining) / float64(total)) * 100.0
	return remPct <= warnPct
}

// RenderBar renders a fixed-width progress bar using ━, ╸, and ─.
func RenderBar(pct float64, width int, fillColor, headColor string) string {
	if width <= 0 {
		width = DefaultBarWidth
	}
	if headColor == "" {
		headColor = fillColor
	}

	filledCount := int(math.Round((pct / 100.0) * float64(width)))
	if filledCount < 0 {
		filledCount = 0
	} else if filledCount > width {
		filledCount = width
	}

	if filledCount >= width {
		return fillColor + strings.Repeat("━", width) + ANSIReset
	}
	if filledCount <= 0 {
		return ANSIDim + strings.Repeat("─", width) + ANSIReset
	}
	return fillColor + strings.Repeat("━", filledCount-1) + ANSIReset +
		headColor + "╸" + ANSIReset +
		ANSIDim + strings.Repeat("─", width-filledCount) + ANSIReset
}

func padGlyph(glyph string, slotWidth int) string {
	gw := VisibleWidth(glyph)
	if gw < slotWidth {
		return strings.Repeat(" ", slotWidth-gw)
	}
	return ""
}

// RenderProgressLine formats a single progress line without leading \r\x1b[K,
// rescaling bar width and truncating tags to fit opts.MaxWidth when positive.
func RenderProgressLine(opts LineOptions) string {
	elapsed := opts.Elapsed
	if elapsed < 0 {
		elapsed = 0
	}
	remaining := opts.Remaining
	if remaining < 0 {
		remaining = 0
	}

	slotWidth := opts.Config.Icon.Width
	if slotWidth < 1 {
		slotWidth = VisibleWidth(opts.Config.Icon.FrameAt(0))
		if slotWidth < 1 {
			slotWidth = 1
		}
	}

	if opts.Indefinite {
		glyph := opts.Config.Icon.FrameAt(opts.Tick)
		glyphColor := opts.Config.PrimaryColor
		state := ""
		if opts.Paused {
			glyph = PausedGlyph
			glyphColor = ANSIAmber
			state = " " + ANSIAmber + "paused" + ANSIReset
		}
		line := glyphColor + glyph + ANSIReset + padGlyph(glyph, slotWidth) + " " + FormatTime(elapsed) + " " + ANSIDim + "elapsed" + ANSIReset + state
		if opts.Tag != "" {
			tc := opts.TagColor
			if tc == "" {
				tc = ANSIMuted
			}
			line += opts.TagPrefix + tc + opts.Tag + ANSIReset
		}
		if opts.MaxWidth > 0 {
			line = TruncateANSI(line, opts.MaxWidth)
		}
		return line
	}

	total := elapsed + remaining
	if total <= 0 {
		total = time.Second
	}

	done := opts.Done || remaining <= 0
	warn := IsWarn(elapsed, remaining, opts.Paused, done, opts.Config.WarnPct)

	pct := (float64(elapsed) / float64(total)) * 100.0
	if pct < 0 {
		pct = 0
	} else if pct > 100 || done {
		pct = 100
	}

	var glyph, glyphColor, fillColor, headColor, pctColor, timeColor, stateSuffix string
	stateCols := 0
	switch {
	case done:
		glyph = "✓"
		glyphColor = ANSIGreen
		fillColor = ANSIGreen
		headColor = ANSIGreen
		pctColor = ANSIGreen
		stateSuffix = " " + ANSIGreen + "done" + ANSIReset
		stateCols = 5
	case opts.Paused:
		glyph = PausedGlyph
		glyphColor = ANSIAmber
		fillColor = ANSIAmber
		headColor = ANSIAmber
		stateSuffix = " " + ANSIAmber + "paused" + ANSIReset
		stateCols = 7
	case warn:
		if opts.Config.Icon.Preset == "default" {
			glyph = "◔"
		} else {
			glyph = opts.Config.Icon.FrameAt(opts.Tick)
		}
		glyphColor = opts.Config.WarnColor
		fillColor = opts.Config.WarnColor
		headColor = opts.Config.WarnHeadColor
		pctColor = opts.Config.WarnColor
		timeColor = opts.Config.WarnColor
	default:
		glyph = opts.Config.Icon.FrameAt(opts.Tick)
		glyphColor = opts.Config.PrimaryColor
		fillColor = opts.Config.PrimaryColor
		headColor = opts.Config.HeadColor
	}

	pctPlain := fmt.Sprintf("%5.1f%%", pct)
	remPlain := FormatTime(remaining)
	totPlain := FormatTime(total)
	timeCols := 1 + len(remPlain) + 3 + len(totPlain) // " mm:ss / mm:ss"

	tagPlain := opts.Tag
	tagColor := opts.TagColor
	if tagColor == "" {
		tagColor = ANSIMuted
	}
	if warn && opts.SpeedupSuffix && tagPlain != "" {
		tagPlain = tagPlain + " · speedup"
		tagColor = opts.Config.WarnColor
	}
	tagPrefixCols := VisibleWidth(opts.TagPrefix)
	if opts.RightAlignTag && tagPrefixCols < 2 {
		tagPrefixCols = 2
	}

	desiredBar := opts.BarWidth
	if desiredBar <= 0 {
		desiredBar = DefaultBarWidth
	}
	barWidth := desiredBar
	showPct := true

	fixedNoTag := slotWidth + 1 + (1 + len(pctPlain)) + timeCols + stateCols
	limitW := opts.MaxWidth
	if opts.RightAlignTag && opts.AlignWidth > 0 && (limitW <= 0 || opts.AlignWidth < limitW) {
		limitW = opts.AlignWidth
	}

	if limitW > 0 {
		tagTotalCols := 0
		if tagPlain != "" {
			tagTotalCols = tagPrefixCols + VisibleWidth(tagPlain)
		}

		availBar := limitW - fixedNoTag - tagTotalCols
		if availBar >= desiredBar {
			barWidth = desiredBar
		} else if availBar >= 6 {
			barWidth = availBar
		} else if tagPlain != "" {
			// Shrink or drop tag to preserve at least a 6-cell bar
			maxTagCols := limitW - (fixedNoTag + 6 + tagPrefixCols)
			if maxTagCols >= 4 {
				tagPlain = TruncatePlain(tagPlain, maxTagCols)
				barWidth = 6
			} else {
				tagPlain = ""
				availNoTag := limitW - fixedNoTag
				if availNoTag >= 6 {
					barWidth = availNoTag
					if barWidth > desiredBar {
						barWidth = desiredBar
					}
				} else {
					showPct = false
					fixedNoPct := fixedNoTag - (1 + len(pctPlain))
					barWidth = limitW - fixedNoPct
					if barWidth < 4 {
						barWidth = 4
					}
					if barWidth > desiredBar {
						barWidth = desiredBar
					}
				}
			}
		} else {
			showPct = false
			fixedNoPct := fixedNoTag - (1 + len(pctPlain))
			barWidth = limitW - fixedNoPct
			if barWidth < 4 {
				barWidth = 4
			}
			if barWidth > desiredBar {
				barWidth = desiredBar
			}
		}
	}

	bar := RenderBar(pct, barWidth, fillColor, headColor)

	pctSeg := ""
	if showPct {
		pctStr := pctPlain
		if pctColor != "" {
			pctStr = pctColor + pctStr + ANSIReset
		}
		pctSeg = " " + pctStr
	}

	remStr := remPlain
	if timeColor != "" {
		remStr = timeColor + remStr + ANSIReset
	}

	tagSeg := ""
	if tagPlain != "" {
		prefix := opts.TagPrefix
		if opts.RightAlignTag {
			leftCols := slotWidth + 1 + barWidth + timeCols + stateCols
			if showPct {
				leftCols += 1 + len(pctPlain)
			}
			targetW := opts.AlignWidth
			if targetW <= 0 {
				targetW = opts.MaxWidth
			}
			if opts.MaxWidth > 0 && opts.MaxWidth < targetW {
				targetW = opts.MaxWidth
			}
			gap := targetW - leftCols - VisibleWidth(tagPlain)
			if gap < 2 {
				gap = 2
			}
			prefix = strings.Repeat(" ", gap)
		}
		tagSeg = prefix + tagColor + tagPlain + ANSIReset
	}

	line := glyphColor + glyph + ANSIReset + padGlyph(glyph, slotWidth) +
		" " + bar +
		pctSeg +
		" " + remStr + " " + ANSIDim + "/" + ANSIReset + " " + ANSIMuted + totPlain + ANSIReset +
		stateSuffix +
		tagSeg

	if opts.MaxWidth > 0 {
		line = TruncateANSI(line, opts.MaxWidth)
	}
	return line
}

// RenderStoppedLine returns the single-line quit marker without trailing newline.
func RenderStoppedLine() string {
	return ANSIMuted + "× stopped" + ANSIReset
}

// RenderDivider renders a dim horizontal separator rule of width columns.
func RenderDivider(width int) string {
	if width <= 0 {
		width = 1
	}
	return ANSIDim + strings.Repeat("─", width) + ANSIReset
}

// RenderGoalPromptLine renders the inline prompt when adding a goal via 'g'.
func RenderGoalPromptLine(draft string) string {
	return ANSICyan + "+ goal: " + ANSIReset + draft + ANSIMuted + "█" + ANSIReset +
		" " + ANSIDim + "(e.g. Write tests (10m) · enter add · esc cancel)" + ANSIReset
}

// RenderRenamePromptLine renders the inline prompt when renaming the active task via 'e'.
func RenderRenamePromptLine(draft string) string {
	return ANSICyan + "✎ rename: " + ANSIReset + draft + ANSIMuted + "█" + ANSIReset +
		" " + ANSIDim + "(enter save · esc cancel)" + ANSIReset
}

// RenderHelpLine renders the compact keybindings hint toggled by '?'.
func RenderHelpLine(accentColor string) string {
	if accentColor == "" {
		accentColor = ANSICyan
	}
	dot := " " + ANSIDim + "·" + ANSIReset + " "
	k := func(key, desc string) string {
		return accentColor + key + ANSIReset + " " + ANSIMuted + desc + ANSIReset
	}
	return k("↑↓", "±step") + dot +
		k("←→", "done") + dot +
		k("␣", "pause") + dot +
		k("a", "log") + dot +
		k("g/e", "task") + dot +
		k("1-9", "jump") + dot +
		k("?", "hide") + dot +
		k("q", "quit")
}

// RenderNoteLine renders either the active inline note prompt or saved session notes.
func RenderNoteLine(notes []string, editing bool, draft string) string {
	if editing {
		return ANSIGreen + "✓ " + ANSIReset + draft + ANSIMuted + "█" + ANSIReset +
			" " + ANSIDim + "(enter save · esc cancel)" + ANSIReset
	}
	if len(notes) == 0 {
		return ""
	}
	return ANSIGreen + "✓ " + ANSIReset + strings.Join(notes, " "+ANSIDim+"·"+ANSIReset+" ")
}

// InlineRegion manages in-place redraws of a variable-height block of terminal lines
// without using the alternate screen buffer. It tracks previous line widths so
// terminal resize reflows are erased cleanly.
type InlineRegion struct {
	lastLineWidths []int
	lastTermWidth  int
	curTermWidth   int
	maxWidth       int
	resized        bool
}

// SetWidth configures the maximum visible columns (termWidth - 1) to avoid line wrapping.
func (r *InlineRegion) SetWidth(termWidth int) {
	if termWidth <= 0 {
		return
	}
	newMax := termWidth - 1
	if newMax < 1 {
		newMax = 1
	}
	if r.curTermWidth != 0 && r.curTermWidth != termWidth && len(r.lastLineWidths) > 0 {
		r.resized = true
	}
	r.curTermWidth = termWidth
	r.maxWidth = newMax
}

func (r *InlineRegion) cursorUpRows() int {
	if len(r.lastLineWidths) == 0 {
		return 0
	}
	if r.curTermWidth > 0 && r.lastTermWidth > 0 && r.curTermWidth < r.lastTermWidth {
		totalRows := 0
		for _, lw := range r.lastLineWidths {
			if lw <= 0 {
				totalRows++
			} else {
				totalRows += (lw + r.curTermWidth - 1) / r.curTermWidth
			}
		}
		if totalRows <= 1 {
			return 0
		}
		return totalRows - 1
	}
	return len(r.lastLineWidths) - 1
}

// Render redraws lines in place starting at the top of the active region.
func (r *InlineRegion) Render(w io.Writer, lines []string) {
	if len(lines) == 0 {
		r.Clear(w)
		return
	}
	var sb strings.Builder
	if up := r.cursorUpRows(); up > 0 {
		fmt.Fprintf(&sb, "\x1b[%dA", up)
	}
	wasResized := r.resized
	if wasResized {
		sb.WriteString("\r\x1b[J")
		r.resized = false
	}
	newWidths := make([]int, len(lines))
	for i, line := range lines {
		if i > 0 {
			sb.WriteByte('\n')
		}
		if r.maxWidth > 0 {
			line = TruncateANSI(line, r.maxWidth)
		}
		newWidths[i] = VisibleWidth(line)
		sb.WriteString("\r\x1b[K")
		sb.WriteString(line)
	}
	if !wasResized && len(r.lastLineWidths) > len(lines) {
		extra := len(r.lastLineWidths) - len(lines)
		for i := 0; i < extra; i++ {
			sb.WriteString("\n\r\x1b[K")
		}
		fmt.Fprintf(&sb, "\x1b[%dA", extra)
	}
	r.lastLineWidths = newWidths
	if r.curTermWidth > 0 {
		r.lastTermWidth = r.curTermWidth
	}
	_, _ = io.WriteString(w, sb.String())
}

// Clear erases all lines previously rendered by this region and returns cursor to row 0 col 0.
func (r *InlineRegion) Clear(w io.Writer) {
	var sb strings.Builder
	up := r.cursorUpRows()
	if up > 0 {
		fmt.Fprintf(&sb, "\x1b[%dA", up)
	}
	if r.resized || up > 0 {
		sb.WriteString("\r\x1b[J")
	} else {
		sb.WriteString("\r\x1b[K")
	}
	r.lastLineWidths = nil
	r.lastTermWidth = 0
	r.resized = false
	_, _ = io.WriteString(w, sb.String())
}

// Finalize renders final lines, optionally rings the terminal bell, writes a newline, and resets state.
func (r *InlineRegion) Finalize(w io.Writer, lines []string, bell bool) {
	r.Render(w, lines)
	if bell {
		_, _ = io.WriteString(w, "\a\n")
	} else {
		_, _ = io.WriteString(w, "\n")
	}
	r.lastLineWidths = nil
	r.lastTermWidth = 0
	r.resized = false
}

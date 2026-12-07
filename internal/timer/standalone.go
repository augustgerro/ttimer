package timer

import (
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/augustgerro/ttimer/internal/duration"
	"github.com/augustgerro/ttimer/internal/ui"
	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// StandaloneTimer manages an inline interactive countdown in the current terminal.
type StandaloneTimer struct {
	InitialDuration time.Duration
	Pomo            bool
	Goals           []duration.Goal
}

type timerState struct {
	initial    time.Duration
	deadline   time.Time
	runStart   time.Time
	elapsedAcc time.Duration
	paused     bool
	pausedAt   time.Time
}

func newTimerState(initial time.Duration, now time.Time) *timerState {
	return &timerState{
		initial:  initial,
		deadline: now.Add(initial),
		runStart: now,
	}
}

func (s *timerState) Remaining(now time.Time) time.Duration {
	var rem time.Duration
	if s.paused {
		rem = s.deadline.Sub(s.pausedAt)
	} else {
		rem = s.deadline.Sub(now)
	}
	if rem < 0 {
		return 0
	}
	return rem
}

func (s *timerState) Elapsed(now time.Time) time.Duration {
	if s.paused {
		return s.elapsedAcc
	}
	end := now
	if end.After(s.deadline) {
		end = s.deadline
	}
	d := end.Sub(s.runStart)
	if d < 0 {
		d = 0
	}
	return s.elapsedAcc + d
}

func (s *timerState) Total(now time.Time) time.Duration {
	return s.Elapsed(now) + s.Remaining(now)
}

func (s *timerState) TogglePause(now time.Time) {
	if !s.paused {
		if s.Remaining(now) <= 0 {
			return
		}
		d := now.Sub(s.runStart)
		if d > 0 {
			s.elapsedAcc += d
		}
		s.paused = true
		s.pausedAt = now
		// Deadline intentionally stays unchanged while paused.
		return
	}
	pausedFor := now.Sub(s.pausedAt)
	if pausedFor > 0 {
		s.deadline = s.deadline.Add(pausedFor)
	}
	s.runStart = now
	s.paused = false
	s.pausedAt = time.Time{}
}

func (s *timerState) StepUp(now time.Time) {
	rem := s.Remaining(now)
	total := s.Elapsed(now) + rem
	step := duration.DynamicStep(total)
	s.deadline = s.deadline.Add(step)
}

func (s *timerState) StepDown(now time.Time) {
	rem := s.Remaining(now)
	total := s.Elapsed(now) + rem
	newRem := duration.StepDown(rem, total)
	ref := now
	if s.paused {
		ref = s.pausedAt
	}
	s.deadline = ref.Add(newRem)
}

func (s *timerState) Reset(now time.Time) {
	s.paused = false
	s.pausedAt = time.Time{}
	s.elapsedAcc = 0
	s.runStart = now
	s.deadline = now.Add(s.initial)
}

type goalSession struct {
	goals         []duration.Goal
	done          []bool
	states        []*timerState
	activeIdx     int
	lastClosedIdx int
	state         *timerState
}

func newGoalSession(initial time.Duration, goals []duration.Goal, now time.Time) *goalSession {
	if len(goals) == 0 {
		return &goalSession{
			lastClosedIdx: -1,
			state:         newTimerState(initial, now),
		}
	}
	copied := make([]duration.Goal, len(goals))
	copy(copied, goals)
	states := make([]*timerState, len(copied))
	states[0] = newTimerState(copied[0].Duration, now)
	return &goalSession{
		goals:         copied,
		done:          make([]bool, len(copied)),
		states:        states,
		activeIdx:     0,
		lastClosedIdx: -1,
		state:         states[0],
	}
}

func (gs *goalSession) AdvanceIfExpired(now time.Time) (advanced bool, allDone bool) {
	if len(gs.goals) > 0 && gs.done[gs.activeIdx] {
		return false, false
	}
	if gs.state.paused || gs.state.Remaining(now) > 0 {
		return false, false
	}
	if len(gs.goals) == 0 {
		return false, true
	}
	gs.done[gs.activeIdx] = true
	gs.lastClosedIdx = gs.activeIdx
	for offset := 1; offset < len(gs.goals); offset++ {
		nextIdx := (gs.activeIdx + offset) % len(gs.goals)
		if !gs.done[nextIdx] {
			gs.switchTo(nextIdx, now)
			return true, false
		}
	}
	return false, true
}

func (gs *goalSession) AddGoals(raw string, defaultDur time.Duration, pomo bool) error {
	added, err := duration.ParseGoals(raw, defaultDur)
	if err != nil {
		return err
	}
	if len(gs.goals) == 0 {
		baseTitle := "Timer"
		if pomo {
			baseTitle = "Pomodoro"
		}
		gs.goals = []duration.Goal{{Title: baseTitle, Duration: gs.state.initial}}
		gs.done = []bool{false}
		gs.states = []*timerState{gs.state}
		gs.activeIdx = 0
		gs.lastClosedIdx = -1
	}
	gs.goals = append(gs.goals, added...)
	gs.done = append(gs.done, make([]bool, len(added))...)
	gs.states = append(gs.states, make([]*timerState, len(added))...)
	return nil
}

func (gs *goalSession) switchTo(idx int, now time.Time) {
	gs.activeIdx = idx
	if gs.states[idx] == nil {
		gs.states[idx] = newTimerState(gs.goals[idx].Duration, now)
	}
	gs.state = gs.states[idx]
	if !gs.done[idx] && gs.state.paused && gs.state.Remaining(now) > 0 {
		gs.state.TogglePause(now)
	} else if gs.done[idx] && !gs.state.paused {
		gs.state.TogglePause(now)
	}
}

func (gs *goalSession) SelectGoal(idx int, now time.Time) bool {
	if idx < 0 || idx >= len(gs.goals) || idx == gs.activeIdx {
		return false
	}
	// Preserve current active task without closing it.
	if !gs.state.paused && gs.state.Remaining(now) > 0 {
		gs.state.TogglePause(now)
	}
	gs.switchTo(idx, now)
	return true
}

func (gs *goalSession) CloseActive(now time.Time) (advanced bool, allDone bool) {
	if len(gs.goals) == 0 {
		return false, false
	}
	if !gs.state.paused && gs.state.Remaining(now) > 0 {
		gs.state.TogglePause(now)
	}
	gs.done[gs.activeIdx] = true
	gs.lastClosedIdx = gs.activeIdx
	for offset := 1; offset < len(gs.goals); offset++ {
		nextIdx := (gs.activeIdx + offset) % len(gs.goals)
		if !gs.done[nextIdx] {
			gs.switchTo(nextIdx, now)
			return true, false
		}
	}
	return false, true
}

func (gs *goalSession) ReopenTask(now time.Time) bool {
	if len(gs.goals) == 0 {
		return false
	}
	target := -1
	switch {
	case gs.done[gs.activeIdx]:
		target = gs.activeIdx
	case gs.lastClosedIdx >= 0 && gs.lastClosedIdx < len(gs.goals) && gs.done[gs.lastClosedIdx]:
		target = gs.lastClosedIdx
	default:
		for offset := 1; offset <= len(gs.goals); offset++ {
			idx := (gs.activeIdx - offset + len(gs.goals)) % len(gs.goals)
			if gs.done[idx] {
				target = idx
				break
			}
		}
	}
	if target < 0 {
		return false
	}
	if target != gs.activeIdx {
		if !gs.state.paused && gs.state.Remaining(now) > 0 {
			gs.state.TogglePause(now)
		}
		gs.activeIdx = target
	}
	gs.done[target] = false
	if gs.states[target] == nil || gs.states[target].Remaining(now) <= 0 {
		gs.states[target] = newTimerState(gs.goals[target].Duration, now)
	} else if gs.states[target].paused {
		gs.states[target].TogglePause(now)
	}
	gs.state = gs.states[target]
	if gs.lastClosedIdx == target {
		gs.lastClosedIdx = -1
	}
	return true
}

func (gs *goalSession) NextGoal(now time.Time) bool {
	if len(gs.goals) <= 1 {
		return false
	}
	return gs.SelectGoal((gs.activeIdx+1)%len(gs.goals), now)
}

func (gs *goalSession) PrevGoal(now time.Time) bool {
	if len(gs.goals) <= 1 {
		return false
	}
	return gs.SelectGoal((gs.activeIdx-1+len(gs.goals))%len(gs.goals), now)
}

func (gs *goalSession) ActiveTitle() string {
	if len(gs.goals) == 0 {
		return ""
	}
	return gs.goals[gs.activeIdx].Title
}

func (gs *goalSession) RenameActive(title string) bool {
	trimmed := strings.TrimSpace(title)
	if trimmed == "" {
		return false
	}
	if len(gs.goals) == 0 {
		gs.goals = []duration.Goal{{Title: trimmed, Duration: gs.state.initial}}
		gs.done = []bool{false}
		gs.states = []*timerState{gs.state}
		gs.activeIdx = 0
		gs.lastClosedIdx = -1
		return true
	}
	gs.goals[gs.activeIdx].Title = trimmed
	return true
}

func (gs *goalSession) RenderLines(
	cfg ui.Config,
	now time.Time,
	tick int,
	done bool,
	notes []string,
	noteEditing bool,
	noteDraft string,
	goalEditing bool,
	goalDraft string,
	renameEditing bool,
	renameDraft string,
	showHelp bool,
	maxWidth int,
	maxHeight int,
) []string {
	elapsed := gs.state.Elapsed(now)
	rem := gs.state.Remaining(now)
	if done {
		rem = 0
	}

	lineCfg := cfg
	if len(gs.goals) > 0 && gs.goals[gs.activeIdx].IsBreak {
		lineCfg.Icon = ui.Icon{Frames: []string{"☕"}, Preset: "custom", Width: 2}
		lineCfg.PrimaryColor = ui.ANSIGreen
		lineCfg.HeadColor = ui.ANSIGreen
	}

	contentW := 68
	if len(gs.goals) > 1 {
		iconW := lineCfg.Icon.Width
		if iconW < 1 {
			iconW = 1
		}
		activeTitleW := ui.VisibleWidth(gs.goals[gs.activeIdx].Title)
		barLineMin := iconW + 1 + 20 + 7 + 14 + 2 + activeTitleW
		maxTitleW := 0
		for _, g := range gs.goals {
			if tw := ui.VisibleWidth(g.Title); tw > maxTitleW {
				maxTitleW = tw
			}
		}
		taskRowMin := 3 + maxTitleW + 4 + 13
		contentW = barLineMin
		if taskRowMin > contentW {
			contentW = taskRowMin
		}
		if contentW < 36 {
			contentW = 36
		}
		if contentW > 68 {
			contentW = 68
		}
	}
	if maxWidth > 0 && maxWidth < contentW {
		contentW = maxWidth
	}

	activeClosed := len(gs.done) > gs.activeIdx && gs.done[gs.activeIdx]
	opts := ui.LineOptions{
		Config:    lineCfg,
		Elapsed:   elapsed,
		Remaining: rem,
		Paused:    gs.state.paused && !done && !activeClosed,
		Done:      done || activeClosed,
		Tick:      tick,
		BarWidth:  ui.DefaultBarWidth,
		MaxWidth:  maxWidth,
	}

	if len(gs.goals) == 1 {
		opts.Tag = gs.goals[0].Title
		opts.TagPrefix = " " + ui.ANSIDim + "·" + ui.ANSIReset + " "
		opts.TagColor = "\x1b[39m"
	} else if len(gs.goals) > 1 {
		opts.BarWidth = 20
		opts.RightAlignTag = true
		opts.AlignWidth = contentW
		opts.Tag = gs.goals[gs.activeIdx].Title
		opts.TagColor = ui.ANSIMuted
		opts.SpeedupSuffix = true
	}

	lines := []string{ui.RenderProgressLine(opts)}

	hasNoteRow := noteEditing || len(notes) > 0
	showHelpRow := showHelp && !done
	extraRows := 0
	if goalEditing {
		extraRows++
	}
	if renameEditing {
		extraRows++
	}
	if hasNoteRow {
		extraRows++
	}
	if showHelpRow {
		extraRows++
	}
	if maxHeight > 0 && showHelpRow && 1+extraRows > maxHeight {
		showHelpRow = false
		extraRows--
	}

	if len(gs.goals) > 1 {
		availTasks := len(gs.goals)
		if maxHeight > 0 {
			availTasks = maxHeight - 2 - extraRows
			if availTasks < 1 && showHelpRow {
				showHelpRow = false
				extraRows--
				availTasks = maxHeight - 2 - extraRows
			}
		}
		if availTasks >= 1 {
			if availTasks > len(gs.goals) {
				availTasks = len(gs.goals)
			}
			startIdx := gs.activeIdx - availTasks/2
			if startIdx < 0 {
				startIdx = 0
			}
			if startIdx+availTasks > len(gs.goals) {
				startIdx = len(gs.goals) - availTasks
			}
			if startIdx < 0 {
				startIdx = 0
			}
			endIdx := startIdx + availTasks

			lines = append(lines, ui.RenderDivider(contentW))
			for i := startIdx; i < endIdx; i++ {
				g := gs.goals[i]
				var mark, markColor, titleStart, titleEnd, durText, durColor string
				isTaskDone := done || (i < len(gs.done) && gs.done[i])
				switch {
				case i == gs.activeIdx && !done:
					tot := gs.state.Total(now)
					if isTaskDone {
						mark = "✓"
						markColor = ui.ANSIGreen
						durColor = ui.ANSIMuted
						durText = ui.FormatTime(rem) + " / " + ui.FormatTime(tot)
						break
					}
					warn := ui.IsWarn(elapsed, rem, gs.state.paused, false, lineCfg.WarnPct)
					mark = "▶"
					if g.IsBreak {
						mark = "☕"
					}
					markColor = lineCfg.PrimaryColor
					durColor = ui.ANSIMuted
					if gs.state.paused {
						markColor = ui.ANSIAmber
					} else if warn {
						markColor = lineCfg.WarnColor
						durColor = lineCfg.WarnColor
					}
					durText = ui.FormatTime(rem) + " / " + ui.FormatTime(tot)
				case isTaskDone:
					mark = "✓"
					markColor = ui.ANSIGreen
					titleStart = ui.ANSIMuted + ui.ANSIStrike
					titleEnd = ui.ANSIReset
					durText = ui.FormatTime(g.Duration)
					durColor = ui.ANSIMuted
				default:
					mark = "○"
					markColor = ui.ANSIDim
					if g.IsBreak {
						mark = "☕"
						markColor = ui.ANSIGreen
					}
					titleStart = ui.ANSIMuted
					titleEnd = ui.ANSIReset
					dispDur := g.Duration
					if i < len(gs.states) && gs.states[i] != nil {
						dispDur = gs.states[i].Remaining(now)
					}
					durText = ui.FormatTime(dispDur)
					durColor = ui.ANSIMuted
				}

				markW := ui.VisibleWidth(mark)
				markPad := ""
				if markW < 2 {
					markPad = " "
				}
				const leftPrefixW = 3 // 2-col mark slot + 1 space
				durW := ui.VisibleWidth(durText)
				title := g.Title
				if maxTitleW := contentW - leftPrefixW - 2 - durW; maxTitleW >= 4 && ui.VisibleWidth(title) > maxTitleW {
					title = ui.TruncatePlain(title, maxTitleW)
				}
				gap := contentW - leftPrefixW - ui.VisibleWidth(title) - durW
				if gap < 2 {
					gap = 2
				}
				lines = append(lines,
					markColor+mark+ui.ANSIReset+markPad+" "+
						titleStart+title+titleEnd+
						strings.Repeat(" ", gap)+
						durColor+durText+ui.ANSIReset,
				)
			}
		}
	}

	if goalEditing {
		lines = append(lines, ui.RenderGoalPromptLine(goalDraft))
	}
	if renameEditing {
		lines = append(lines, ui.RenderRenamePromptLine(renameDraft))
	}
	if hasNoteRow {
		if nl := ui.RenderNoteLine(notes, noteEditing, noteDraft); nl != "" {
			lines = append(lines, nl)
		}
	}
	if showHelpRow {
		lines = append(lines, ui.RenderHelpLine(cfg.PrimaryColor))
	}
	if maxHeight > 0 && len(lines) > maxHeight {
		lines = lines[:maxHeight]
	}
	return lines
}

// Run executes the standalone countdown timer inline.
func (st *StandaloneTimer) Run() int {
	var totalSleep time.Duration
	if len(st.Goals) > 0 {
		for _, g := range st.Goals {
			if g.Duration < time.Second {
				fmt.Fprintf(os.Stderr, "ttimer: standalone duration must be at least 1s\n")
				return 125
			}
			totalSleep += g.Duration
		}
	} else {
		if st.InitialDuration < time.Second {
			fmt.Fprintf(os.Stderr, "ttimer: standalone duration must be at least 1s\n")
			return 125
		}
		totalSleep = st.InitialDuration
	}

	stdinFd := int(os.Stdin.Fd())
	stdoutFd := int(os.Stdout.Fd())
	stdoutIsTTY := term.IsTerminal(stdoutFd)

	// Non-TTY fallback: sleep for the duration and exit 0 without modifying terminal mode.
	if !term.IsTerminal(stdinFd) || !stdoutIsTTY {
		time.Sleep(totalSleep)
		return 0
	}

	oldTermios, err := ui.EnterCBreakMode(stdinFd)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ttimer: failed to configure terminal: %v\n", err)
		return 125
	}
	defer func() {
		_ = ui.RestoreTermios(stdinFd, oldTermios)
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT)
	defer signal.Stop(sigCh)

	winchCh := make(chan os.Signal, 1)
	signal.Notify(winchCh, syscall.SIGWINCH)
	defer signal.Stop(winchCh)

	sigR, sigW, err := os.Pipe()
	if err != nil {
		fmt.Fprintf(os.Stderr, "ttimer: failed to create signal pipe: %v\n", err)
		return 125
	}
	doneCh := make(chan struct{})
	defer func() {
		close(doneCh)
		_ = sigR.Close()
		_ = sigW.Close()
	}()
	go func() {
		for {
			select {
			case <-sigCh:
				_, _ = sigW.Write([]byte{1})
				return
			case <-winchCh:
				_, _ = sigW.Write([]byte{2})
			case <-doneCh:
				return
			}
		}
	}()

	cfg := ui.LoadConfig(st.Pomo, "")
	sess := newGoalSession(st.InitialDuration, st.Goals, time.Now())
	var parser ui.KeyParser
	var noteEditor ui.NoteEditor
	var goalEditor ui.NoteEditor
	var renameEditor ui.NoteEditor
	var notes []string
	var showHelp bool
	var region ui.InlineRegion
	tick := 0

	buf := make([]byte, 32)
	pollFds := []unix.PollFd{
		{Fd: int32(stdinFd), Events: unix.POLLIN},
		{Fd: int32(sigR.Fd()), Events: unix.POLLIN},
	}

	for {
		select {
		case <-sigCh:
			region.SetWidth(ui.TermWidth(stdoutFd))
			region.Clear(os.Stdout)
			return 130
		default:
		}

		now := time.Now()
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

		advanced, allDone := sess.AdvanceIfExpired(now)
		if advanced && stdoutIsTTY {
			_, _ = os.Stdout.WriteString("\a")
		}
		if allDone {
			lines := sess.RenderLines(cfg, now, tick, true, notes, false, "", false, "", false, "", false, maxW, maxH)
			region.Finalize(os.Stdout, lines, stdoutIsTTY)
			return 0
		}

		lines := sess.RenderLines(cfg, now, tick, false, notes, noteEditor.Active, string(noteEditor.Draft), goalEditor.Active, string(goalEditor.Draft), renameEditor.Active, string(renameEditor.Draft), showHelp, maxW, maxH)
		region.Render(os.Stdout, lines)
		tick++

		rem := sess.state.Remaining(now)
		timeoutMs := 100
		if !sess.state.paused && rem < 100*time.Millisecond {
			ms := int(rem / time.Millisecond)
			if ms < 1 {
				ms = 1
			}
			timeoutMs = ms
		}

		nEvents, err := unix.Poll(pollFds, timeoutMs)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			region.Clear(os.Stdout)
			_, _ = os.Stdout.WriteString("\n")
			return 1
		}

		if nEvents > 0 && (pollFds[1].Revents&unix.POLLIN) != 0 {
			var sigBuf [32]byte
			sn, _ := unix.Read(int(sigR.Fd()), sigBuf[:])
			for i := 0; i < sn; i++ {
				if sigBuf[i] == 1 {
					region.SetWidth(ui.TermWidth(stdoutFd))
					region.Clear(os.Stdout)
					return 130
				}
			}
			continue
		}

		if nEvents > 0 && (pollFds[0].Revents&(unix.POLLHUP|unix.POLLERR|unix.POLLNVAL)) != 0 && (pollFds[0].Revents&unix.POLLIN) == 0 {
			region.Clear(os.Stdout)
			_, _ = os.Stdout.WriteString("\n")
			return 130
		}

		if nEvents > 0 && (pollFds[0].Revents&unix.POLLIN) != 0 {
			n, rErr := unix.Read(stdinFd, buf)
			if rErr == unix.EINTR {
				continue
			}
			if rErr != nil || n == 0 {
				region.Clear(os.Stdout)
				_, _ = os.Stdout.WriteString("\n")
				return 130
			}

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
			if goalEditor.Active {
				committed, done, cancelled := goalEditor.Feed(chunk)
				if done && committed != "" {
					defaultDur := sess.state.initial
					if st.Pomo {
						defaultDur = 25 * time.Minute
					}
					_ = sess.AddGoals(committed, defaultDur, st.Pomo)
				}
				if done || cancelled {
					parser = ui.KeyParser{}
				}
				continue
			}
			if renameEditor.Active {
				committed, done, cancelled := renameEditor.Feed(chunk)
				if done && committed != "" {
					sess.RenameActive(committed)
				}
				if done || cancelled {
					parser = ui.KeyParser{}
				}
				continue
			}

			evNow := time.Now()
			for _, ev := range parser.Feed(chunk) {
				switch {
				case ev == ui.KeyQuit:
					region.Finalize(os.Stdout, []string{ui.RenderStoppedLine()}, false)
					return 130
				case ev == ui.KeyPause:
					sess.state.TogglePause(evNow)
				case ev == ui.KeyReset:
					sess.state.Reset(evNow)
				case ev == ui.KeyUp:
					sess.state.StepUp(evNow)
				case ev == ui.KeyDown:
					sess.state.StepDown(evNow)
				case ev == ui.KeyHelp:
					showHelp = !showHelp
				case ev == ui.KeyLog:
					noteEditor.Start()
				case ev == ui.KeyAddGoal:
					goalEditor.Start()
				case ev == ui.KeyRename:
					renameEditor.StartWith(sess.ActiveTitle())
				case ev == ui.KeyNextTask:
					sess.NextGoal(evNow)
				case ev == ui.KeyPrevTask:
					sess.PrevGoal(evNow)
				case ev == ui.KeyCloseTask:
					adv, doneAll := sess.CloseActive(evNow)
					if adv && stdoutIsTTY {
						_, _ = os.Stdout.WriteString("\a")
					}
					if doneAll {
						finalLines := sess.RenderLines(cfg, evNow, tick, true, notes, false, "", false, "", false, "", false, maxW, maxH)
						region.Finalize(os.Stdout, finalLines, stdoutIsTTY)
						return 0
					}
				case ev == ui.KeyReopenTask:
					sess.ReopenTask(evNow)
				case ev >= ui.KeyTask1 && ev <= ui.KeyTask9:
					sess.SelectGoal(int(ev-ui.KeyTask1), evNow)
				}
			}
		}
	}
}

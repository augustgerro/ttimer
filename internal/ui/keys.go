package ui

import (
	"strings"
	"unicode/utf8"
)

// KeyEvent represents a logical key action from raw terminal input.
type KeyEvent int

const (
	KeyUp KeyEvent = iota + 1
	KeyDown
	KeyPause
	KeyReset
	KeyQuit
	KeyHelp
	KeyLog
	KeyAddGoal
	KeyNextTask
	KeyPrevTask
	KeyCloseTask
	KeyReopenTask
	KeyRename
	KeyTask1
	KeyTask2
	KeyTask3
	KeyTask4
	KeyTask5
	KeyTask6
	KeyTask7
	KeyTask8
	KeyTask9
)

type parseState int

const (
	parseGround parseState = iota
	parseEsc
	parseCSI
	parseSS3
)

const maxCSIParamSize = 16

// KeyParser decodes terminal keystrokes including CSI/SS3 arrow sequences split across reads.
type KeyParser struct {
	state  parseState
	csiLen int
}

// Feed consumes raw bytes and emits decoded KeyEvents in order.
func (p *KeyParser) Feed(data []byte) []KeyEvent {
	var events []KeyEvent
	for _, b := range data {
		switch p.state {
		case parseGround:
			if ev := p.handleGround(b); ev != 0 {
				events = append(events, ev)
			}
		case parseEsc:
			switch b {
			case '[':
				p.state = parseCSI
				p.csiLen = 0
			case 'O':
				p.state = parseSS3
			case 0x1b:
				p.state = parseEsc
			default:
				p.state = parseGround
				if ev := p.handleGround(b); ev != 0 {
					events = append(events, ev)
				}
			}
		case parseSS3:
			p.state = parseGround
			switch b {
			case 'A':
				events = append(events, KeyUp)
			case 'B':
				events = append(events, KeyDown)
			case 'C':
				events = append(events, KeyCloseTask)
			case 'D':
				events = append(events, KeyReopenTask)
			case 0x1b:
				p.state = parseEsc
			}
		case parseCSI:
			switch {
			case b >= 0x20 && b <= 0x3f:
				p.csiLen++
				if p.csiLen > maxCSIParamSize {
					p.state = parseGround
				}
			case b >= 0x40 && b <= 0x7e:
				p.state = parseGround
				switch b {
				case 'A':
					events = append(events, KeyUp)
				case 'B':
					events = append(events, KeyDown)
				case 'C':
					events = append(events, KeyCloseTask)
				case 'D':
					events = append(events, KeyReopenTask)
				case 'Z':
					events = append(events, KeyPrevTask)
				}
			case b == 0x1b:
				p.state = parseEsc
			default:
				p.state = parseGround
			}
		}
	}
	return events
}

func (p *KeyParser) handleGround(b byte) KeyEvent {
	switch b {
	case 0x1b:
		p.state = parseEsc
		return 0
	case ' ':
		return KeyPause
	case 'r', 'R':
		return KeyReset
	case 'q', 'Q':
		return KeyQuit
	case '?':
		return KeyHelp
	case 'a', 'A':
		return KeyLog
	case 'g', 'G':
		return KeyAddGoal
	case 'e', 'E':
		return KeyRename
	case '\t':
		return KeyNextTask
	case '+', 'k':
		return KeyUp
	case '-', 'j':
		return KeyDown
	default:
		if b >= '1' && b <= '9' {
			return KeyTask1 + KeyEvent(b-'1')
		}
		return 0
	}
}

const maxNoteRunes = 120

// NoteEditor handles single-line inline achievement note input triggered by 'a'.
type NoteEditor struct {
	Active bool
	Draft  []rune
	escSeq int // 0=none, 1=saw ESC, 2=in CSI/SS3
}

// Start activates note editing with an empty draft.
func (n *NoteEditor) Start() {
	n.StartWith("")
}

// StartWith activates editing pre-populated with initial text.
func (n *NoteEditor) StartWith(initial string) {
	n.Active = true
	runes := []rune(initial)
	if len(runes) > maxNoteRunes {
		runes = runes[:maxNoteRunes]
	}
	n.Draft = append(n.Draft[:0], runes...)
	n.escSeq = 0
}

// Cancel exits note editing without saving.
func (n *NoteEditor) Cancel() {
	n.Active = false
	n.Draft = n.Draft[:0]
	n.escSeq = 0
}

// Feed processes raw bytes while editing a note.
// Returns (committedNote, true, false) on Enter, ("", false, true) on Esc.
func (n *NoteEditor) Feed(data []byte) (string, bool, bool) {
	if !n.Active {
		return "", false, false
	}

	// Lone ESC byte cancels immediately.
	if len(data) == 1 && data[0] == 0x1b && n.escSeq == 0 {
		n.Cancel()
		return "", false, true
	}

	i := 0
	for i < len(data) {
		b := data[i]
		if n.escSeq == 1 {
			if b == '[' || b == 'O' {
				n.escSeq = 2
				i++
				continue
			}
			n.Cancel()
			return "", false, true
		}
		if n.escSeq == 2 {
			i++
			if b >= 0x40 && b <= 0x7e {
				n.escSeq = 0
			}
			continue
		}

		switch b {
		case 0x1b:
			n.escSeq = 1
			i++
		case '\r', '\n':
			text := strings.TrimSpace(string(n.Draft))
			n.Cancel()
			return text, true, false
		case 0x7f, 0x08:
			if len(n.Draft) > 0 {
				n.Draft = n.Draft[:len(n.Draft)-1]
			}
			i++
		default:
			if b < 0x20 {
				i++
				continue
			}
			r, size := utf8.DecodeRune(data[i:])
			if r == utf8.RuneError && size == 1 {
				i++
				continue
			}
			if len(n.Draft) < maxNoteRunes {
				n.Draft = append(n.Draft, r)
			}
			i += size
		}
	}
	return "", false, false
}


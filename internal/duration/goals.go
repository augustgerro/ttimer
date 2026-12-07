package duration

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Goal represents a named task item with an assigned duration.
type Goal struct {
	Title    string
	Duration time.Duration
	IsBreak  bool
}

var goalDurationSuffixRe = regexp.MustCompile(`^(.*?)\s*\(([^()]+)\)\s*$`)

// ParseGoals parses a semicolon-separated list of goals with optional trailing
// "(<duration>)" segments, e.g. "Fix auth (5m); Landing page (10m)".
// When items omit durations, totalFallback is split evenly across them.
func ParseGoals(raw string, totalFallback time.Duration) ([]Goal, error) {
	parts := strings.Split(raw, ";")
	var goals []Goal
	var specifiedSum time.Duration
	unspecified := 0

	for _, part := range parts {
		seg := strings.TrimSpace(part)
		if seg == "" {
			continue
		}

		title := seg
		var dur time.Duration
		if m := goalDurationSuffixRe.FindStringSubmatch(seg); m != nil {
			d, err := Parse(strings.TrimSpace(m[2]))
			if err == nil {
				if d < time.Second {
					return nil, fmt.Errorf("goal duration must be at least 1s: %q", seg)
				}
				title = strings.TrimSpace(m[1])
				if title == "" {
					return nil, fmt.Errorf("empty goal title in %q", seg)
				}
				dur = d
				specifiedSum += d
			}
		}

		if dur == 0 {
			unspecified++
		}
		goals = append(goals, Goal{Title: title, Duration: dur})
	}

	if len(goals) == 0 {
		return nil, fmt.Errorf("goal list is empty")
	}

	if unspecified == 0 {
		return goals, nil
	}

	remaining := totalFallback - specifiedSum
	if totalFallback < time.Second || remaining <= 0 {
		return nil, fmt.Errorf("duration required to split across goals without explicit durations")
	}

	each := remaining / time.Duration(unspecified)
	if each < time.Second {
		return nil, fmt.Errorf("duration too short to split %v across %d goals (min 1s each)", remaining, unspecified)
	}
	rem := remaining - each*time.Duration(unspecified)

	seenUnspecified := 0
	for i := range goals {
		if goals[i].Duration == 0 {
			seenUnspecified++
			d := each
			if seenUnspecified == unspecified {
				d += rem
			}
			goals[i].Duration = d
		}
	}
	return goals, nil
}

// InsertBreaks inserts a "Relax break" goal of breakDur after cumulative non-break
// work reaches afterDur (default 25m). For a single goal >= afterDur, it appends
// a trailing relax break; for multi-goal queues, it inserts breaks between tasks
// whenever accumulated work reaches afterDur.
func InsertBreaks(goals []Goal, breakDur, afterDur time.Duration) []Goal {
	out := make([]Goal, len(goals))
	copy(out, goals)
	if breakDur < time.Second || len(out) == 0 {
		return out
	}
	if afterDur <= 0 {
		afterDur = 25 * time.Minute
	}

	if len(out) == 1 {
		if !out[0].IsBreak && out[0].Duration >= afterDur {
			out = append(out, Goal{
				Title:    "Relax break",
				Duration: breakDur,
				IsBreak:  true,
			})
		}
		return out
	}

	var res []Goal
	var acc time.Duration
	for i, g := range out {
		res = append(res, g)
		if g.IsBreak {
			acc = 0
			continue
		}
		acc += g.Duration
		if acc >= afterDur && i < len(out)-1 {
			res = append(res, Goal{
				Title:    "Relax break",
				Duration: breakDur,
				IsBreak:  true,
			})
			acc = 0
		}
	}
	return res
}


package duration

import (
	"testing"
	"time"
)

func TestParseGoalsExplicitDurations(t *testing.T) {
	goals, err := ParseGoals("Fix auth race (5m); Fix Landing page (10m); Develop a feature N (30m)", 0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(goals) != 3 {
		t.Fatalf("len(goals) = %d, want 3", len(goals))
	}
	want := []Goal{
		{Title: "Fix auth race", Duration: 5 * time.Minute},
		{Title: "Fix Landing page", Duration: 10 * time.Minute},
		{Title: "Develop a feature N", Duration: 30 * time.Minute},
	}
	for i := range want {
		if goals[i] != want[i] {
			t.Fatalf("goals[%d] = %+v, want %+v", i, goals[i], want[i])
		}
	}
}

func TestParseGoalsEvenSplit(t *testing.T) {
	goals, err := ParseGoals("A; B; C", 45*time.Minute)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(goals) != 3 {
		t.Fatalf("len(goals) = %d, want 3", len(goals))
	}
	for i, g := range goals {
		if g.Duration != 15*time.Minute {
			t.Fatalf("goals[%d].Duration = %v, want 15m", i, g.Duration)
		}
	}
}

func TestParseGoalsSingleWithParensNotDuration(t *testing.T) {
	goals, err := ParseGoals("Fix auth (v2)", 25*time.Minute)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(goals) != 1 || goals[0].Title != "Fix auth (v2)" || goals[0].Duration != 25*time.Minute {
		t.Fatalf("unexpected goal: %+v", goals)
	}
}

func TestParseGoalsMixedAndErrors(t *testing.T) {
	// Mixed with sufficient total
	goals, err := ParseGoals("Warmup (5m); Deep work; Review", 45*time.Minute)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if goals[0].Duration != 5*time.Minute || goals[1].Duration != 20*time.Minute || goals[2].Duration != 20*time.Minute {
		t.Fatalf("unexpected mixed split: %+v", goals)
	}

	// Missing fallback duration when goals omit durations
	if _, err := ParseGoals("A; B", 0); err == nil {
		t.Fatalf("expected error when no fallback duration supplied")
	}

	// Empty goal list
	if _, err := ParseGoals(" ; ; ", 10*time.Minute); err == nil {
		t.Fatalf("expected error for empty goal list")
	}

	// Goal duration < 1s
	if _, err := ParseGoals("Too short (0s)", 10*time.Minute); err == nil {
		t.Fatalf("expected error for <1s goal duration")
	}

	// Empty title with duration
	if _, err := ParseGoals(" (5m) ", 0); err == nil {
		t.Fatalf("expected error for empty title")
	}
}

func TestInsertBreaks(t *testing.T) {
	// Single 25m sprint + 5m break -> appends trailing break
	single25 := InsertBreaks([]Goal{{Title: "Pomodoro", Duration: 25 * time.Minute}}, 5*time.Minute, 25*time.Minute)
	if len(single25) != 2 || !single25[1].IsBreak || single25[1].Duration != 5*time.Minute {
		t.Fatalf("expected trailing break for 25m goal, got %+v", single25)
	}

	// Single 15m sprint (<25m) -> no break added
	single15 := InsertBreaks([]Goal{{Title: "Short", Duration: 15 * time.Minute}}, 5*time.Minute, 25*time.Minute)
	if len(single15) != 1 {
		t.Fatalf("expected no break for 15m goal, got %+v", single15)
	}

	// Multi-goal: 15m + 15m = 30m >= 25m -> break inserted after 2nd task before 3rd
	multi := InsertBreaks([]Goal{
		{Title: "A", Duration: 15 * time.Minute},
		{Title: "B", Duration: 15 * time.Minute},
		{Title: "C", Duration: 30 * time.Minute},
	}, 5*time.Minute, 25*time.Minute)
	if len(multi) != 4 || !multi[2].IsBreak || multi[3].Title != "C" {
		t.Fatalf("unexpected break placement in multi-goal: %+v", multi)
	}

	// Multi-goal totaling 20m < 25m -> no break inserted
	shortMulti := InsertBreaks([]Goal{
		{Title: "A", Duration: 5 * time.Minute},
		{Title: "B", Duration: 10 * time.Minute},
		{Title: "C", Duration: 5 * time.Minute},
	}, 5*time.Minute, 25*time.Minute)
	if len(shortMulti) != 3 {
		t.Fatalf("expected no break for <25m total, got %+v", shortMulti)
	}

	// breakDur == 0 -> unchanged
	noBreak := InsertBreaks([]Goal{{Title: "A", Duration: 30 * time.Minute}}, 0, 25*time.Minute)
	if len(noBreak) != 1 {
		t.Fatalf("expected unchanged goals when breakDur==0, got %+v", noBreak)
	}
}


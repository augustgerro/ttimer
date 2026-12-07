package duration

import (
	"testing"
	"time"
)

func TestDynamicStep(t *testing.T) {
	cases := []struct {
		total    time.Duration
		expected time.Duration
	}{
		{time.Second, 5 * time.Second},
		{30 * time.Second, 5 * time.Second},
		{59 * time.Second, 5 * time.Second},
		{59*time.Second + 999*time.Millisecond, 5 * time.Second},
		{time.Minute, time.Minute},
		{10 * time.Minute, time.Minute},
		{14*time.Minute + 59*time.Second, time.Minute},
		{15 * time.Minute, 5 * time.Minute},
		{30 * time.Minute, 5 * time.Minute},
		{89*time.Minute + 59*time.Second, 5 * time.Minute},
		{90 * time.Minute, 30 * time.Minute},
		{3 * time.Hour, 30 * time.Minute},
		{11*time.Hour + 59*time.Minute + 59*time.Second, 30 * time.Minute},
		{12 * time.Hour, time.Hour},
		{24 * time.Hour, time.Hour},
		{48 * time.Hour, time.Hour},
		{168 * time.Hour, time.Hour},
	}

	for _, tc := range cases {
		got := DynamicStep(tc.total)
		if got != tc.expected {
			t.Errorf("DynamicStep(%v) = %v, want %v", tc.total, got, tc.expected)
		}
		if got >= 24*time.Hour {
			t.Errorf("DynamicStep(%v) = %v, must never be >= 24h", tc.total, got)
		}
	}
}

func TestStepDownFloor(t *testing.T) {
	// 1s floor check
	total := 5 * time.Minute // step is 1m
	if got := StepDown(30*time.Second, total); got != time.Second {
		t.Errorf("StepDown(30s, 5m) = %v, want 1s floor", got)
	}
	if got := StepDown(time.Second, total); got != time.Second {
		t.Errorf("StepDown(1s, 5m) = %v, want 1s floor (no-op)", got)
	}
	if got := StepDown(500*time.Millisecond, total); got != time.Second {
		t.Errorf("StepDown(500ms, 5m) = %v, want 1s floor", got)
	}
	if got := StepDown(3*time.Second, 30*time.Second); got != time.Second {
		t.Errorf("StepDown(3s, 30s) = %v, want 1s floor", got)
	}
}

func TestStepDownMultiHour(t *testing.T) {
	// 12h timer: first ↓ subtracts 1h -> 11h; second ↓ subtracts 30m -> 10h30m.
	rem := 12 * time.Hour
	rem = StepDown(rem, rem)
	if rem != 11*time.Hour {
		t.Fatalf("12h first StepDown = %v, want 11h", rem)
	}
	rem = StepDown(rem, rem)
	if rem != 10*time.Hour+30*time.Minute {
		t.Fatalf("12h second StepDown = %v, want 10h30m", rem)
	}

	// 24h timer: first ↓ subtracts 1h -> 23h, must not collapse to 1s.
	rem24 := 24 * time.Hour
	got24 := StepDown(rem24, rem24)
	if got24 != 23*time.Hour {
		t.Fatalf("24h first StepDown = %v, want 23h", got24)
	}
}

func TestStepUpCeiling(t *testing.T) {
	total := 3 * time.Hour // step is 30m
	ceiling := 24 * time.Hour
	got := StepUp(23*time.Hour+45*time.Minute, total, ceiling)
	if got != ceiling {
		t.Errorf("StepUp overflow = %v, want ceiling %v", got, ceiling)
	}

	// Uncapped when maxCeiling <= 0
	gotUncapped := StepUp(24*time.Hour, 24*time.Hour, 0)
	if gotUncapped != 25*time.Hour {
		t.Errorf("StepUp uncapped (24h, 24h, 0) = %v, want 25h", gotUncapped)
	}
}

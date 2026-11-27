package duration

import (
	"testing"
	"time"
)

func TestDynamicStep(t *testing.T) {
	cases := []struct {
		budget   time.Duration
		expected time.Duration
	}{
		{30 * time.Second, 5 * time.Second},
		{59 * time.Second, 5 * time.Second},
		{time.Minute, time.Minute},
		{10 * time.Minute, time.Minute},
		{59 * time.Minute, time.Minute},
		{time.Hour, 5 * time.Minute},
		{3 * time.Hour, 5 * time.Minute},
		{11 * time.Hour, 5 * time.Minute},
		{12 * time.Hour, 30 * time.Minute},
		{24 * time.Hour, 30 * time.Minute},
	}

	for _, tc := range cases {
		got := DynamicStep(tc.budget)
		if got != tc.expected {
			t.Errorf("DynamicStep(%v) = %v, want %v", tc.budget, got, tc.expected)
		}
	}
}

func TestStepDownFloor(t *testing.T) {
	// 1s floor check
	budget := 5 * time.Minute // step is 1m
	if got := StepDown(30*time.Second, budget); got != time.Second {
		t.Errorf("StepDown(30s, 5m) = %v, want 1s floor", got)
	}
	if got := StepDown(time.Second, budget); got != time.Second {
		t.Errorf("StepDown(1s, 5m) = %v, want 1s floor (no-op)", got)
	}
	if got := StepDown(500*time.Millisecond, budget); got != time.Second {
		t.Errorf("StepDown(500ms, 5m) = %v, want 1s floor", got)
	}
}

func TestStepUpCeiling(t *testing.T) {
	budget := 3 * time.Hour // step is 5m
	ceiling := 24 * time.Hour
	got := StepUp(23*time.Hour+58*time.Minute, budget, ceiling)
	if got != ceiling {
		t.Errorf("StepUp overflow = %v, want ceiling %v", got, ceiling)
	}
}

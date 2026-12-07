package duration

import (
	"time"
)

// DynamicStep returns the step size based on current total duration (elapsed + remaining).
// - total < 1m: 5s
// - 1m <= total < 15m: 1m
// - 15m <= total < 90m: 5m
// - 90m <= total < 12h: 30m
// - total >= 12h: 1h (never a 1-day step)
func DynamicStep(total time.Duration) time.Duration {
	switch {
	case total < time.Minute:
		return 5 * time.Second
	case total < 15*time.Minute:
		return time.Minute
	case total < 90*time.Minute:
		return 5 * time.Minute
	case total < 12*time.Hour:
		return 30 * time.Minute
	default:
		return time.Hour
	}
}

// StepDown decrements remaining duration by DynamicStep(total), clamped to at least 1 second.
// If remaining is already <= 1s, it is a no-op returning 1s.
func StepDown(remaining, total time.Duration) time.Duration {
	if remaining <= time.Second {
		return time.Second
	}
	step := DynamicStep(total)
	newRem := remaining - step
	if newRem < time.Second {
		return time.Second
	}
	return newRem
}

// StepUp increments remaining duration by DynamicStep(total), capped at maxCeiling when maxCeiling > 0.
func StepUp(remaining, total, maxCeiling time.Duration) time.Duration {
	step := DynamicStep(total)
	newRem := remaining + step
	if maxCeiling > 0 && newRem > maxCeiling {
		return maxCeiling
	}
	return newRem
}

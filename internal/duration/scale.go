package duration

import (
	"time"
)

// DynamicStep returns the step size based on total session budget.
// - B < 1m: 5s
// - 1m <= B < 1h: 1m
// - 1h <= B < 12h: 5m
// - B >= 12h: 30m
func DynamicStep(budget time.Duration) time.Duration {
	switch {
	case budget < time.Minute:
		return 5 * time.Second
	case budget < time.Hour:
		return time.Minute
	case budget < 12*time.Hour:
		return 5 * time.Minute
	default:
		return 30 * time.Minute
	}
}

// StepDown decrements remaining duration by DynamicStep(budget), clamped to at least 1 second.
// If remaining is already <= 1s, it is a no-op returning 1s.
func StepDown(remaining, budget time.Duration) time.Duration {
	if remaining <= time.Second {
		return time.Second
	}
	step := DynamicStep(budget)
	newRem := remaining - step
	if newRem < time.Second {
		return time.Second
	}
	return newRem
}

// StepUp increments remaining duration by DynamicStep(budget), capped at maxCeiling.
func StepUp(remaining, budget, maxCeiling time.Duration) time.Duration {
	step := DynamicStep(budget)
	newRem := remaining + step
	if newRem > maxCeiling {
		return maxCeiling
	}
	return newRem
}

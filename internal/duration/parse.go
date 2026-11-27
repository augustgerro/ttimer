package duration

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"time"
)

// ErrInvalidDuration indicates invalid duration syntax or out-of-range value.
var ErrInvalidDuration = errors.New("invalid duration")

// Regex strictly matching decimal float with single optional lowercase suffix (s, m, h, d).
// Excludes scientific notation, hex, negative signs, multi-suffixes.
var durationRegex = regexp.MustCompile(`^(\+)?([0-9]+(\.[0-9]+)?)([smhd])?$`)

// Parse parses a GNU timeout-compatible duration string into time.Duration.
// Accepts: 0, 0s, 0.0, 0.5, 10, 10s, 60m, 3h, 1d.
// Rejects: negative numbers, multiple suffixes (500ms, 1h30m), uppercase (3H), NaN, Inf, exponent (1e2).
func Parse(s string) (time.Duration, error) {
	if s == "" {
		return 0, fmt.Errorf("%w: empty duration", ErrInvalidDuration)
	}

	matches := durationRegex.FindStringSubmatch(s)
	if matches == nil {
		return 0, fmt.Errorf("%w: %q does not match format [0-9]+(.[0-9]+)?[smhd]?", ErrInvalidDuration, s)
	}

	numStr := matches[2]
	suffix := matches[4]

	val, err := strconv.ParseFloat(numStr, 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) {
		return 0, fmt.Errorf("%w: unable to parse number in %q", ErrInvalidDuration, s)
	}

	var multiplier float64
	switch suffix {
	case "", "s":
		multiplier = 1.0
	case "m":
		multiplier = 60.0
	case "h":
		multiplier = 3600.0
	case "d":
		multiplier = 86400.0
	default:
		return 0, fmt.Errorf("%w: unknown suffix %q", ErrInvalidDuration, suffix)
	}

	seconds := val * multiplier
	if seconds == 0 {
		return 0, nil
	}

	// Max representable nanoseconds in time.Duration (math.MaxInt64 ~ 292 years)
	const maxSeconds = float64(math.MaxInt64 / int64(time.Second))
	if seconds > maxSeconds {
		return 0, fmt.Errorf("%w: %q exceeds maximum duration", ErrInvalidDuration, s)
	}

	return time.Duration(seconds * float64(time.Second)), nil
}

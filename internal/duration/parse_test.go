package duration

import (
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	tests := []struct {
		input    string
		expected time.Duration
		wantErr  bool
	}{
		{"0", 0, false},
		{"0s", 0, false},
		{"0.0", 0, false},
		{"0.5", 500 * time.Millisecond, false},
		{"0.5s", 500 * time.Millisecond, false},
		{"1", time.Second, false},
		{"10s", 10 * time.Second, false},
		{"5m", 5 * time.Minute, false},
		{"60m", 60 * time.Minute, false},
		{"1h", time.Hour, false},
		{"3h", 3 * time.Hour, false},
		{"1d", 24 * time.Hour, false},
		{"+10s", 10 * time.Second, false},

		// Invalid cases
		{"", 0, true},
		{"-5s", 0, true},
		{"500ms", 0, true}, // GNU timeout rejects 'ms'
		{"1h30m", 0, true}, // multiple suffixes rejected
		{"3H", 0, true},    // uppercase rejected
		{"1e2", 0, true},   // scientific notation rejected
		{"0x10", 0, true},  // hex rejected
		{"NaN", 0, true},
		{"Inf", 0, true},
		{"invalid", 0, true},
		{"99999999999999999999999d", 0, true}, // overflow
	}

	for _, tt := range tests {
		got, err := Parse(tt.input)
		if (err != nil) != tt.wantErr {
			t.Errorf("Parse(%q) error = %v, wantErr %v", tt.input, err, tt.wantErr)
			continue
		}
		if !tt.wantErr && got != tt.expected {
			t.Errorf("Parse(%q) = %v, want %v", tt.input, got, tt.expected)
		}
	}
}

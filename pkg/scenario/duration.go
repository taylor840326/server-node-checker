package scenario

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Duration bounds accepted for the --duration flag and scenario durations.
const (
	MinDuration = time.Minute
	MaxDuration = 168 * time.Hour
)

// ParseDuration parses a duration with an optional day suffix: "30m", "1h",
// "1h30m", "24h", "2d", "2d12h".
func ParseDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, fmt.Errorf("empty duration")
	}
	var total time.Duration
	work := s
	if i := strings.Index(work, "d"); i > 0 {
		prefix := work[:i]
		if isAllDigits(prefix) {
			n, err := strconv.Atoi(prefix)
			if err != nil {
				return 0, fmt.Errorf("invalid duration %q: %w", s, err)
			}
			total += time.Duration(n) * 24 * time.Hour
			work = work[i+1:]
		}
	}
	if work != "" {
		d, err := time.ParseDuration(work)
		if err != nil {
			return 0, fmt.Errorf("invalid duration %q: want integer+unit (s/m/h/d), e.g. 30m, 1h, 1h30m, 2d", s)
		}
		total += d
	}
	if total <= 0 {
		return 0, fmt.Errorf("invalid duration %q: must be positive", s)
	}
	return total, nil
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// ValidateDuration enforces the 1m..168h range.
func ValidateDuration(d time.Duration) error {
	if d < MinDuration || d > MaxDuration {
		return fmt.Errorf("duration %s out of range (allowed 1m to 168h)", FormatDuration(d))
	}
	return nil
}

// FormatDuration renders a duration in the compact CLI form (2d, 1h30m).
func FormatDuration(d time.Duration) string {
	if d%(24*time.Hour) == 0 {
		return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
	}
	return d.String()
}

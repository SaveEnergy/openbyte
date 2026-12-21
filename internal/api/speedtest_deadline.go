package api

import (
	"math"
	"time"
)

// Remaining time counts down. Refresh on the first I/O, then when another
// speedtestDeadlineRefreshPeriod has elapsed since the previous refresh.
const initialRefreshThreshold = time.Duration(math.MaxInt64)

// Use the loop's time.Until(end) sample. Relative to end, the idle cutoff
// is idle timeout minus time remaining. Only download writes have grace.
func speedtestIdleDeadline(end time.Time, remaining, grace time.Duration) time.Time {
	return end.Add(min(speedtestIOIdleTimeout-remaining, grace))
}

package api

import (
	"math"
	"net/http"
	"time"
)

// Remaining time counts down. Refresh on the first I/O, then when another
// speedtestDeadlineRefreshPeriod has elapsed since the previous refresh.
const initialRefreshThreshold = time.Duration(math.MaxInt64)

func speedtestIdleDeadline(absoluteDeadline time.Time) time.Time {
	idleDeadline := time.Now().Add(speedtestIOIdleTimeout)
	if idleDeadline.After(absoluteDeadline) {
		return absoluteDeadline
	}
	return idleDeadline
}

func refreshReadDeadline(controller *http.ResponseController, absoluteDeadline time.Time) error {
	if controller == nil {
		return nil
	}
	return controller.SetReadDeadline(speedtestIdleDeadline(absoluteDeadline))
}

func refreshWriteDeadline(controller *http.ResponseController, absoluteDeadline time.Time) error {
	if controller == nil {
		return nil
	}
	return controller.SetWriteDeadline(speedtestIdleDeadline(absoluteDeadline))
}

// Package counter implements checked arithmetic for local cache stores.
package counter

import (
	"errors"
	"math"
)

// Adjust adds or subtracts delta without negating math.MinInt64.
func Adjust(current, delta int64, subtract bool) (int64, error) {
	if subtract {
		if (delta > 0 && current < math.MinInt64+delta) || (delta < 0 && current > math.MaxInt64+delta) {
			return 0, errOverflow
		}
		return current - delta, nil
	}
	if (delta > 0 && current > math.MaxInt64-delta) || (delta < 0 && current < math.MinInt64-delta) {
		return 0, errOverflow
	}
	return current + delta, nil
}

var errOverflow = errors.New("cache counter overflow")

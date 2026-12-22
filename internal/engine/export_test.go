package engine

import (
	"testing"
	"time"
)

// LimitSpeed makes the speed test stop sooner, until the test ends.
func LimitSpeed(t *testing.T, long, all time.Duration) {
	t.Helper()
	oldLong, oldAll := longRead, wholeTest
	longRead, wholeTest = long, all
	t.Cleanup(func() { longRead, wholeTest = oldLong, oldAll })
}

package engine

import (
	"testing"
	"time"
)

// HostIn lets a test read many addresses at once.
var HostIn = hostIn

// LimitSpeed makes the speed test stop sooner, until the test ends.
func LimitSpeed(t *testing.T, long, all time.Duration) {
	t.Helper()
	oldLong, oldAll := longRead, wholeTest
	longRead, wholeTest = long, all
	t.Cleanup(func() { longRead, wholeTest = oldLong, oldAll })
}

// HurryWarmUp makes a warm up wait less after its last read, until the test ends.
func HurryWarmUp(t *testing.T) {
	t.Helper()
	old := calm
	calm = time.Millisecond
	t.Cleanup(func() { calm = old })
}

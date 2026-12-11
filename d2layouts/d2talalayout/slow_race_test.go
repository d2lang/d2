package d2talalayout

import (
	"os"
	"testing"
)

// skipSlowUnderRace skips a test that takes about secs seconds under the race
// detector, unless D2_SLOW=1; without -race the test always runs. ci.yml runs
// this package with -race and a 15-minute timeout, and on 2026-12-11 the
// package took 672 s there, so new tests that take seconds under -race skip
// there. The routes and curves they check are still drawn under -race by the
// package's cheaper tests of the same option.
func skipSlowUnderRace(t *testing.T, secs int) {
	t.Helper()
	if raceEnabled && os.Getenv("D2_SLOW") != "1" {
		t.Skipf("about %d s under -race; set D2_SLOW=1 to run it", secs)
	}
}

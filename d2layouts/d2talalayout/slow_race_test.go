package d2talalayout

import (
	"os"
	"testing"
)

// skipSlowUnderRace skips a test that takes about secs seconds under the race
// detector, unless D2_SLOW=1; without -race the test always runs. ci.yml runs
// this package with -race and a 15-minute timeout. With
// `go test -race -count=1 -json` at GOMAXPROCS=4 on an Apple M4, one run after
// another with nothing else running, the package took 339 and 347 s at
// d4eb674cc and 413 s with the bound placement and its tests (f77c3c348),
// which took 261 s of test time. The tests that call this are the eleven
// costliest of those and four keyworded tests the bound placement made dearer
// (1.3 to 2.2 times the instructions under -race). With them skipped the
// package takes 330 and 332 s. Most of the package's tests run one after
// another, so a sequential test costs the package all of its time and a
// parallel one about a quarter. Under -race the bound placement and the nested
// trial's choice still run in the package's other keyworded tests and in the
// cheaper bound placement tests.
func skipSlowUnderRace(t *testing.T, secs int) {
	t.Helper()
	if raceEnabled && os.Getenv("D2_SLOW") != "1" {
		t.Skipf("about %d s under -race; set D2_SLOW=1 to run it", secs)
	}
}

// SkipSlowUnderRace is skipSlowUnderRace for the package's external tests
// (package d2talalayout_test). Like it, it exists in test builds only.
var SkipSlowUnderRace = skipSlowUnderRace

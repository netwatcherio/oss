package alert

import (
	"sync"
	"time"
)

// standardRuleStreak is the run length for results that arrive about once a
// minute. See streakNeeded.
const standardRuleStreak = 3

// streakKey identifies one direction of one probe under one rule. The
// reporter separates the two directions of a bidirectional probe, which
// share a probe ID.
type streakKey struct {
	rule, probe, reporter uint
}

type streakState struct {
	breach, clear int
	needed        int
	last          time.Time
}

// streakStaleAfter is how long a direction's last result still counts. A
// direction that stopped reporting must not hold an alert open forever.
const streakStaleAfter = 20 * time.Minute

// The counters live in memory: a controller restart only delays the next
// alert or resolution by a few samples.
var streaks = struct {
	sync.Mutex
	m map[streakKey]*streakState
}{m: make(map[streakKey]*streakState)}

// streakNeeded is how many results in a row must agree before a rule on
// this result type fires, and before its alert resolves. One means every
// result decides on its own.
//
//   - Ping, simulated traffic and system results arrive about once a minute:
//     three in a row is about three minutes of sustained trouble or recovery.
//   - Traceroute, DNS and HTTP results are slower and a single failed lookup
//     or a five-packet trace with one drop is common: two in a row.
//   - Certificate and SNMP results, and route changes, are facts rather than
//     samples: one is enough.
func streakNeeded(probeType string, routeChange bool) int {
	if routeChange {
		return 1
	}
	switch probeType {
	case "PING", "TRAFFICSIM", "SYSINFO":
		return standardRuleStreak
	case "MTR", "DNS", "HTTP":
		return 2
	}
	return 1
}

// noteSample records one result and reports whether the run is now long
// enough to act on: to fire when breached, to resolve when not.
func noteSample(k streakKey, breached bool, needed int) bool {
	streaks.Lock()
	defer streaks.Unlock()
	st := streaks.m[k]
	if st == nil {
		st = &streakState{}
		streaks.m[k] = st
	}
	st.last = time.Now()
	st.needed = needed
	if breached {
		st.breach++
		st.clear = 0
		return st.breach >= needed
	}
	st.clear++
	st.breach = 0
	return st.clear >= needed
}

// otherReporterBreaching reports whether a different direction of the same
// probe is currently over the limit for this rule, in which case a clean
// result from this direction must not resolve the alert.
func otherReporterBreaching(rule, probe, reporter uint) bool {
	streaks.Lock()
	defer streaks.Unlock()
	for k, st := range streaks.m {
		if k.rule == rule && k.probe == probe && k.reporter != reporter && st.breach >= st.needed && time.Since(st.last) < streakStaleAfter {
			return true
		}
	}
	return false
}

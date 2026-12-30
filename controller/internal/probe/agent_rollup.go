package probe

import (
	"fmt"
	"sort"
	"strings"
)

// agentDraft holds what was measured for one agent until every agent has been
// read, so a path can be judged against the same path seen from other agents.
type agentDraft struct {
	agent   agentInfo
	online  bool
	entries []ProbeHealthEntry
	lat     []float64
	loss    []float64
	jitter  []float64
}

// SharedFault is a far end that is failing for most of the agents testing it.
// The fault belongs to that far end, not to each agent that can see it.
type SharedFault struct {
	Target    string `json:"target"`
	ProbeType string `json:"probe_type"`
	// Role is "destination" when agents fail to reach it and "source" when
	// it fails to reach the agents it tests.
	Role    string   `json:"role"`
	Failing int      `json:"failing"`
	Total   int      `json:"total"`
	Agents  []string `json:"agents"`
}

const (
	// sharedFaultMinAgents is how many agents must test a far end before a
	// failure there can be called shared. With two, either end could be at fault.
	sharedFaultMinAgents = 3
	// failingPathScore is the score under which a path counts as failing.
	failingPathScore = 35.0
)

const inboundSuffix = " (inbound)"

func scoredPath(e *ProbeHealthEntry) bool {
	return e.ProbeType != "SYSINFO" && e.Health.Grade != "unknown" && e.Health.Grade != ""
}

// markSharedFaults flags the paths that fail because of the far end: when at
// least two thirds of the agents testing a target fail to reach it, each of
// those failing paths is marked so it does not count against its own agent.
func markSharedFaults(drafts []agentDraft) []SharedFault {
	type ref struct{ draft, entry int }
	type group struct {
		target, probeType, role string
		agents                  map[uint]bool
		failing                 []ref
	}
	groups := map[string]*group{}
	for d := range drafts {
		for i := range drafts[d].entries {
			e := &drafts[d].entries[i]
			if !scoredPath(e) {
				continue
			}
			role, probeType, target := "destination", e.ProbeType, e.Target
			if strings.HasSuffix(probeType, inboundSuffix) {
				role = "source"
				probeType = strings.TrimSuffix(probeType, inboundSuffix)
				target = strings.TrimPrefix(target, "from ")
			}
			// One far end is one group, whichever test each agent bases its
			// score on.
			key := role + "|" + target
			g := groups[key]
			if g == nil {
				g = &group{target: target, probeType: probeType, role: role, agents: map[uint]bool{}}
				groups[key] = g
			}
			if e.Health.OverallHealth < failingPathScore && (len(g.failing) == 0 || probeType < g.probeType) {
				g.probeType = probeType
			}
			g.agents[drafts[d].agent.ID] = true
			if e.Health.OverallHealth < failingPathScore {
				g.failing = append(g.failing, ref{d, i})
			}
		}
	}

	var faults []SharedFault
	for _, g := range groups {
		failingAgents := map[uint]bool{}
		for _, r := range g.failing {
			failingAgents[drafts[r.draft].agent.ID] = true
		}
		total, failing := len(g.agents), len(failingAgents)
		if total < sharedFaultMinAgents || failing*3 < total*2 {
			continue
		}
		f := SharedFault{Target: g.target, ProbeType: g.probeType, Role: g.role, Failing: failing, Total: total}
		for _, r := range g.failing {
			drafts[r.draft].entries[r.entry].SharedFault = true
		}
		for id := range failingAgents {
			for d := range drafts {
				if drafts[d].agent.ID == id {
					f.Agents = append(f.Agents, drafts[d].agent.Name)
				}
			}
		}
		sort.Strings(f.Agents)
		faults = append(faults, f)
	}
	sort.Slice(faults, func(i, j int) bool {
		if faults[i].Failing != faults[j].Failing {
			return faults[i].Failing > faults[j].Failing
		}
		if faults[i].Target != faults[j].Target {
			return faults[i].Target < faults[j].Target
		}
		return faults[i].ProbeType < faults[j].ProbeType
	})
	return faults
}

// entryLabel names a path in a sentence: the far end, the test its score is
// built on, and the score. "from Calgary core (simulated traffic, 18/100)".
func entryLabel(e *ProbeHealthEntry) string {
	return fmt.Sprintf("%s (%s, %.0f/100)", e.Target, testWord(strings.TrimSuffix(e.ProbeType, inboundSuffix)), e.Health.OverallHealth)
}

// scoreAgentPaths scores an agent as the average of its own paths, limited by
// the worst of them. Averaging the scores, not the raw loss, keeps one dead
// path from reading as moderate loss on every path. components supplies the
// latency, loss and call-quality sub-scores shown beside the total.
func scoreAgentPaths(entries []ProbeHealthEntry, components HealthVector) HealthVector {
	var scores []float64
	var worst *ProbeHealthEntry
	shared, troubled := 0, 0
	for i := range entries {
		e := &entries[i]
		if !scoredPath(e) {
			continue
		}
		if e.SharedFault {
			shared++
			continue
		}
		scores = append(scores, e.Health.OverallHealth)
		if e.Health.OverallHealth < 55 {
			troubled++
		}
		if worst == nil || e.Health.OverallHealth < worst.Health.OverallHealth {
			worst = e
		}
	}
	if len(scores) == 0 {
		if shared == 0 {
			return components
		}
		return HealthVector{
			Grade: "unknown", RouteStability: 100, MosScore: 1.0,
			Summary: "Every path it tests ends somewhere that is offline or failing for most agents, so there is nothing of its own to score.",
		}
	}

	h := components
	h.OverallHealth = clampScore(avg(scores))
	h.LimitedBy = ""
	h.Factors = nil
	switch {
	case troubled == 0:
		h.Summary = fmt.Sprintf("All %d of its paths are fair or better.", len(scores))
		if len(scores) == 1 {
			h.Summary = "Its one path is fair or better."
		}
	default:
		h.Summary = fmt.Sprintf("%d of %d paths need attention; the worst is %s.", troubled, len(scores), entryLabel(worst))
	}
	// One path that gets nothing through must not vanish among healthy ones.
	if h.OverallHealth > worst.Health.OverallHealth+agentWorstPathHeadroom {
		h.OverallHealth = clampScore(worst.Health.OverallHealth + agentWorstPathHeadroom)
		h.LimitedBy = "worst_path"
		h.Summary = fmt.Sprintf("Held down by its worst path, %s. %s", entryLabel(worst), worst.Health.Summary)
	}
	h.Grade = gradeFromScore(h.OverallHealth)
	if shared > 0 {
		noun := "paths are"
		if shared == 1 {
			noun = "path is"
		}
		h.Summary = strings.TrimSpace(h.Summary) + fmt.Sprintf(" %d %s left out because the far end is offline or failing for most agents.", shared, noun)
	}
	return h
}

# Health scoring

How the controller turns measurements into a 0–100 health score and a grade.
The code is in `controller/internal/probe/health_score.go` (the model) and
`mtr_reach.go` (whether a traceroute arrived).

## The score

A path is scored from up to four parts:

| Part | Weight | From |
|---|---|---|
| Packet loss | 35% | ping, simulated traffic, or the destination hop of a traceroute |
| Latency and jitter | 30% | average, 95th percentile and jitter |
| Call quality | 20% | MOS worked out from delay, jitter and loss together |
| Route stability | 15% | share of traceroutes that took the usual route |

Grades: 90+ excellent, 75+ good, 55+ fair, 35+ poor, below that critical.

Four rules sit on top of the weighted mean:

1. **Only what was measured counts.** A path with no traceroute has no route
   stability part; the other weights are scaled up to fill the gap. It is not
   credited with a perfect 100.
2. **The weakest part limits the whole.** The score can be at most 20 points
   above the lower of the loss and latency parts, so good latency cannot
   average away heavy loss. 10% loss with perfect latency is "poor", not "fair".
3. **No replies is the worst case.** At 99.5% loss or more the score is 0.
   Latency was not measured, so it is not read as "0 ms, excellent".
4. **No data is "unknown"**, never a score.

Every score carries `confidence` (0–1, lower with fewer than 10 samples or
when a traceroute is the only witness), `limited_by` (the part that capped it)
and a one-sentence `summary`. Per-probe analysis also returns `factors`: each
part, its score, its weight and how many points it cost.

## Traceroutes that dead-end

The agent traces up to 30 hops. When the target never answers, the report is
the hops that replied followed by silence out to hop 30. The final entry of
such a report is a hop nobody answered from (0 ms, 100% loss). It is not the
destination and is never read as one.

A trace **arrived** when its final hop answered. For each target:

- Latency and jitter come only from traces that arrived.
- Loss is the destination's loss on the traces that arrived, with each trace
  that did not arrive counted as a total loss. One dead end in 500 traces adds
  0.2% loss; none arriving is 100%.

When no trace arrives, the verdict depends on the other tests, because ping
and simulated traffic only succeed if the target itself answers:

| Ping / simulated traffic | Verdict (`path_analysis.reachable`) | Effect |
|---|---|---|
| Getting through (under 50% loss) | `ignores_traceroute` | None. The target is up and only ignores traceroute probes. Info signal. |
| Failing too | `no` | Critical. The signal names the last hop that answered. |
| Not run against this target | `unconfirmed` | Score held at 40 (poor) with low confidence. It may be down or only ignoring the probes; the finding suggests adding a ping probe. |

The same rule applies in each view:

- **Connectivity matrix:** a dead-end MTR beside a healthy or degraded ping or
  traffic status becomes `blocked`, carries a `note`, and no longer decides
  the cell's overall status.
- **Health mesh:** no MTR penalty when the base test gets through.
- **Workspace analysis:** the MTR entry is left out of the agent's averages.

## Paths that go quiet or stop answering

A score averages a period. That hides two things, so every ping,
simulated-traffic and traceroute path is also checked for how its results *end*
(`path_outage.go`):

| Ends in | Meaning | Effect |
|---|---|---|
| **Unanswered**: results still arrive, but nothing in them got a reply | The far end stopped responding | The path scores 0, whatever the average says. "No replies for the last 25 minutes." |
| **Silent**: results stopped arriving | The agent running the test is offline, or the test was removed | The path is graded *unknown* and left out of scores. Its last figures describe a time that has passed, so they do not count as healthy. |

An outage is at least three results in a row and at least three minutes, so one
late or lost result does not trigger it. A path where nothing ever answered is
plain total loss and is scored as before.

When the far end is an agent that is offline, the outage is that agent's:

- On agent cards and the health summary, a path toward an offline agent is left
  out of the tester's score, like a fault at the far end.
- In the health mesh, paths to and from an offline agent score 0 and are charged
  to it alone. Its peers keep the score their other paths earn.

The probe page applies the same check to the period on screen
(`findOutage` in `panel/src/utils/metricGuide.ts`): the verdict reads "No results
from *agent* since 11:10" or "*target* stopped responding at 11:10", and the
figures after it describe the time before.

An agent-to-agent probe's page also shows ping and traceroute results from any
separate PING or MTR probe the same agent runs toward the same agent
(`pairProbeIds`). Agent scores count those paths, so the page has to show them.
When a path has both ping and simulated traffic, the verdict leads with the worse
of the two and states the other beside it.

Traceroutes get one extra rule, for the same reason dead ends do. Traces that
used to arrive and no longer do are an outage only when no other test contradicts
them: if ping or simulated traffic on the same path still gets through, the target
has only started ignoring traceroute probes and the score is left alone.
Traceroute results that stop being reported are an outage either way.

## Agent and workspace scores

An agent's score is the average of the scores of its own paths, then limited
to 40 points above its worst path, so one dead path among many healthy ones
still shows. `limited_by` is `worst_path` when that happens. The scores are
averaged, not the raw loss: an agent with four clean paths and one dead one
has one dead path, not 20% loss everywhere. The per-agent analysis
(`/analysis/agents/:id`) follows the same rule. An agent that is online but
has no results is `unknown`: it is shown as "—" and left out of the workspace
score rather than counted as 0.

### Faults at the far end

When a far end fails for most of the agents testing it, the fault is there,
not at each agent. A path is failing when it scores under 35. If at least
three agents test the same target with the same probe type and two thirds or
more of them are failing, those failing paths are marked `shared_fault` and
left out of each agent's score. The same rule runs the other way for an agent
that fails to reach most of the agents it tests. The workspace analysis lists
each case in `shared_faults` with the target, the probe type, and how many
agents are affected out of how many test it. An agent whose every path is a
shared fault has nothing of its own to score and is `unknown`.

### Workspace score

The workspace score is the average of the agents that are reporting and have
a score. Agents that are not reporting are counted beside the score, not
averaged into it as 0: a workspace with laptops that come and go would
otherwise never leave "critical". `confidence` is the share of agents the
score covers.

Two limits keep the number honest:

- While any agent is poor, critical or not reporting, the score is held at 89
  ("good"). `limited_by` is `worst_agent` or `offline`.
- While a destination is failing for most of the agents that test it, the
  score is held at 54 ("poor"). `limited_by` is `shared_destination`.

Its `summary` says how many reporting agents need attention, names the worst
one and any failing destination, and says how many agents are not reporting.
The `health_score` alert rule compares against this number.

The health summary view shows this score with its summary, the agents spread
across the grades, the detected issues folded so that one fault is one row,
and every agent ranked worst first with the reason for its score.

### Health mesh

The health mesh scores only the paths agents test toward each other. Each
directed path is scored from its traffic test, or its ping when there is no
traffic test, and traceroute can take off up to 15 points. An agent's mesh
score is the average of the paths that touch it, in either direction, limited
to 40 points above the worst.

A failing path (under 35) counts against one end only when the evidence
points there, and is marked `fault_at`:

- At least three agents test toward an agent and two thirds of them fail:
  the fault is at that destination. The same holds for an agent that fails to
  reach two thirds of at least three agents it tests: the fault is at the
  source.
- Otherwise, when most of one end's other paths are in trouble while most of
  the other end's paths in the same direction work, the fault is at the end
  in trouble. A site with a dead last mile does not mark down its hub.

With only two agents, or when both ends fail broadly, the path counts against
both. The mesh lists each agent at fault in `faults`, split by direction. The
mesh score is the average of its agents, held at 89 while any agent is poor
or worse and at 54 while an agent is at fault (`limited_by: agent_fault`).

The view shows the score and its reason, the agents at fault, a ring with one
band per path, each agent with the paths it tests and the paths that test it,
and every pair of agents with both directions side by side.

The agent page's "Health score" tile shows the controller's score for that
agent, so it matches the workspace health view. If the analysis cannot be
loaded it falls back to the average success rate of the agent's targets.

## Alerts on traceroute probes

- `end_hop_loss`: a trace that never reaches the destination counts as 100%
  loss, and the alert message says where it stopped. The alert cannot see
  other probes, so a target that only ignores traceroute still triggers it;
  alert on a ping probe for such targets.
- `end_hop_latency`: skipped for a trace that did not arrive. There is no
  latency to compare, and the padding's 0 ms is not treated as a reading.
- `worst_hop_loss` and `worst_hop_combined`: only hops that answered count. A
  router that never replies to traceroute is no longer a 100% worst hop.

## Network map and route analysis

A dead-end trace does not set the target's latency or loss on the map when
ping or traffic tests cover the same pair, and hops that never answer are
drawn as unknown, not critical.

Route analysis draws each agent's latest trace to each destination as one
lane of hops. Each hop carries its position in the trace, so a router that
did not answer leaves a visible gap, and its network name when a GeoIP
database with ASN data is loaded. The view reads the trace this way:

- A hop is marked for the delay it adds over the slowest hop before it (40 ms
  or more is flagged, 100 ms or more is flagged red), not for its total
  latency. Every hop after a slow link inherits the delay without causing it.
- Loss at a hop that later hops do not show is the router ignoring probes.
  It is drawn hollow and does not count against the route.
- A trace that ran to the hop limit is "no answer", with the last hop that
  replied, not 100% loss. Many hosts ignore traceroute, so ping decides
  whether the destination is down.
- A route that changed is described by how steady the new path is: settled on
  a new path, or switching between paths, which is usually load balancing.

## Tuning

The constants at the top of `health_score.go`: weights, `weakestLinkHeadroom`,
`totalLossPct`, `unconfirmedReachCap`, `fullConfidenceSamples`; and
`agentWorstPathHeadroom` in `analysis_workspace.go`.

## Not covered yet

- Route stability counts any change of hop as a different route, so
  per-packet load balancing reads as instability. Route-change alerts have
  the same limit, and a trace that only sometimes arrives reads as a change.
- Host load (CPU, memory) is scored on its own and does not lower an agent's
  score while it has network results.
- The agent page's A to F letter grade is only used in the fallback case.

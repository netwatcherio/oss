// internal/probe/connectivity_matrix.go
// Aggregation functions for workspace connectivity matrix visualization
package probe

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// ProbeStatusSummary represents the status of a single probe type for a connection
type ProbeStatusSummary struct {
	Type        string  `json:"type"`         // MTR, PING, TRAFFICSIM
	Status      string  `json:"status"`       // healthy, degraded, critical, unknown
	AvgLatency  float64 `json:"avg_latency"`  // ms
	PacketLoss  float64 `json:"packet_loss"`  // percentage
	Jitter      float64 `json:"jitter"`       // ms (where available)
	LastUpdated string  `json:"last_updated"` // ISO timestamp
	// Set when the status needs a word of explanation, e.g. a traceroute
	// that never reaches a target other tests can reach.
	Note string `json:"note,omitempty"`
	// excused: this status says nothing about the path (a traceroute the
	// target ignores while other tests get through), so it must not decide
	// the cell's overall status.
	excused bool
}

// ConnectivityMatrixEntry represents one cell in the connectivity matrix
type ConnectivityMatrixEntry struct {
	SourceAgentID   uint                 `json:"source_agent_id"`
	SourceAgentName string               `json:"source_agent_name"`
	TargetID        string               `json:"target_id"` // "agent:<id>" or IP/hostname
	TargetName      string               `json:"target_name"`
	TargetType      string               `json:"target_type"` // "agent" or "destination"
	ProbeStatus     []ProbeStatusSummary `json:"probe_status"`
	// WorstStatus is the path's status: the same score the health summary and
	// the mesh give it, as healthy, degraded or critical. One test reading
	// worse than the path as a whole (see ProbeStatusSummary.Note) does not
	// decide it.
	WorstStatus string  `json:"worst_status"`
	BestLatency float64 `json:"best_latency"` // latency of the test the score is built on (ms)
	WorstLoss   float64 `json:"worst_loss"`   // packet loss of that test (%)
	// Score, Grade and Summary are the path's health as every other view
	// reports it. BaseSource is the test the score is built on.
	Score      float64 `json:"score"`
	Grade      string  `json:"grade"`
	Summary    string  `json:"summary,omitempty"`
	BaseSource string  `json:"base_source,omitempty"`
	// History is the cell's status over the lookback window, oldest first
	// (PING + TrafficSim only). Omitted when no bucketed samples exist.
	History []HistoryBucket `json:"history,omitempty"`
}

// AgentSummary is a lightweight agent representation for the matrix
type AgentSummary struct {
	ID       uint   `json:"id"`
	Name     string `json:"name"`
	IsOnline bool   `json:"is_online"`
	// Location from the agent's latest NETINFO report (GeoIP of its public IP).
	// Nil when the agent has not reported coordinates.
	Geo *AgentGeo `json:"geo,omitempty"`
}

// AgentGeo is the subset of an agent's GeoIP data the panel needs to place it on a map.
type AgentGeo struct {
	Lat     float64 `json:"lat"`
	Lon     float64 `json:"lon"`
	City    string  `json:"city,omitempty"`
	Country string  `json:"country,omitempty"`
	ASN     uint    `json:"asn,omitempty"`
	ASNOrg  string  `json:"asn_org,omitempty"`
}

// agentGeoLookback bounds the NETINFO scan for agent locations. Agents report
// NETINFO infrequently, and location rarely changes, so look back a week.
const agentGeoLookback = 7 * 24 * time.Hour

// agentGeoFromNetInfo extracts usable coordinates; (0,0) means "unknown".
func agentGeoFromNetInfo(p *netInfoPayload) *AgentGeo {
	if p == nil || p.Geo == nil {
		return nil
	}
	g := p.Geo
	if g.Latitude == 0 && g.Longitude == 0 {
		return nil
	}
	if math.IsNaN(g.Latitude) || math.IsNaN(g.Longitude) || math.Abs(g.Latitude) > 90 || math.Abs(g.Longitude) > 180 {
		return nil
	}
	return &AgentGeo{
		Lat:     g.Latitude,
		Lon:     g.Longitude,
		City:    g.City,
		Country: g.Country,
		ASN:     g.ASN,
		ASNOrg:  g.ASNOrg,
	}
}

// TargetLabel represents a column header in the matrix
type TargetLabel struct {
	ID   string `json:"id"`   // "agent:<id>" or target string
	Name string `json:"name"` // Display label
	Type string `json:"type"` // "agent" or "destination"
}

// ConnectivityMatrix contains the complete matrix data for a workspace
type ConnectivityMatrix struct {
	SourceAgents []AgentSummary            `json:"source_agents"`
	TargetLabels []TargetLabel             `json:"target_labels"`
	Entries      []ConnectivityMatrixEntry `json:"entries"`
	GeneratedAt  time.Time                 `json:"generated_at"`
	WorkspaceID  uint                      `json:"workspace_id"`
	// History layout shared by every entry's History strip
	HistoryStart     time.Time `json:"history_start"`
	HistoryBucketSec int       `json:"history_bucket_sec"`
}

// GetWorkspaceConnectivityMatrix builds the connectivity matrix from probe data
func GetWorkspaceConnectivityMatrix(ctx context.Context, ch *sql.DB, pg *gorm.DB, workspaceID uint, lookbackMinutes int) (*ConnectivityMatrix, error) {
	if lookbackMinutes <= 0 {
		lookbackMinutes = 15
	}

	from := time.Now().UTC().Add(-time.Duration(lookbackMinutes) * time.Minute)

	// 1. Get all agents in this workspace
	agents, err := getWorkspaceAgents(ctx, pg, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("get agents: %w", err)
	}

	if len(agents) == 0 {
		return &ConnectivityMatrix{
			SourceAgents: []AgentSummary{},
			TargetLabels: []TargetLabel{},
			Entries:      []ConnectivityMatrixEntry{},
			GeneratedAt:  time.Now().UTC(),
			WorkspaceID:  workspaceID,
		}, nil
	}

	// Build agent lookup
	agentIDs := make([]uint, len(agents))
	agentByID := make(map[uint]agentInfo)
	for i, a := range agents {
		agentIDs[i] = a.ID
		agentByID[a.ID] = a
	}

	// Build source agents list, with locations from their latest NETINFO
	netInfo := netInfoForAgents(ctx, ch, agentIDs, time.Now().UTC().Add(-agentGeoLookback))
	sourceAgents := make([]AgentSummary, len(agents))
	for i, a := range agents {
		sourceAgents[i] = AgentSummary{
			ID:       a.ID,
			Name:     a.Name,
			IsOnline: time.Since(a.LastSeenAt) < time.Minute,
			Geo:      agentGeoFromNetInfo(netInfo[a.ID]),
		}
	}

	// 2. Get PING metrics
	pingMetrics, err := getWorkspacePingMetrics(ctx, ch, agentIDs, from)
	if err != nil {
		pingMetrics = make(map[string]pingStats)
	}

	// 3. Get TrafficSim metrics
	trafficMetrics, err := getWorkspaceTrafficSimMetrics(ctx, ch, agentIDs, from)
	if err != nil {
		trafficMetrics = make(map[string]trafficStats)
	}

	// 4. Get MTR metrics
	mtrMetrics, err := getWorkspaceMTRMetrics(ctx, ch, pg, agentIDs, from)
	if err != nil {
		mtrMetrics = make(map[string]mtrStats)
	}

	// 5. Build the matrix entries from the same scored paths the health
	// summary and the mesh use.
	paths := rollupPaths(agentByID, agentAddressIndex(agentByID, netInfo), pingMetrics, mtrMetrics, trafficMetrics)
	targetSet, entriesMap := buildMatrixEntries(paths, agentByID)

	// 6. Per-cell status history (best-effort: the matrix still renders without it)
	historyBuckets, historyBucketSec := historyLayout(lookbackMinutes)
	historyRows, err := getConnectivityHistory(ctx, ch, agentIDs, from, historyBucketSec)
	if err != nil {
		log.Printf("[ConnectivityMatrix] history query error: %v", err)
		historyRows = nil
	}

	// Convert maps to slices
	targetLabels := make([]TargetLabel, 0, len(targetSet))
	for _, t := range targetSet {
		targetLabels = append(targetLabels, t)
	}

	entries := make([]ConnectivityMatrixEntry, 0, len(entriesMap))
	for _, e := range entriesMap {
		entries = append(entries, *e)
	}

	applyHistory(historyRows, historyBuckets, agentByID, agentAddressIndex(agentByID, netInfo), entries)

	// Sort everything deterministically so the matrix layout is stable across refreshes
	// Source agents: online first, then alphabetical by name
	sort.SliceStable(sourceAgents, func(i, j int) bool {
		if sourceAgents[i].IsOnline != sourceAgents[j].IsOnline {
			return sourceAgents[i].IsOnline
		}
		return strings.ToLower(sourceAgents[i].Name) < strings.ToLower(sourceAgents[j].Name)
	})

	// Target labels: agents first, then destinations; alphabetical within each group
	sort.SliceStable(targetLabels, func(i, j int) bool {
		if targetLabels[i].Type != targetLabels[j].Type {
			return targetLabels[i].Type == "agent"
		}
		return strings.ToLower(targetLabels[i].Name) < strings.ToLower(targetLabels[j].Name)
	})

	// Entries: by source agent, then target
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].SourceAgentID != entries[j].SourceAgentID {
			return entries[i].SourceAgentID < entries[j].SourceAgentID
		}
		return entries[i].TargetID < entries[j].TargetID
	})

	return &ConnectivityMatrix{
		SourceAgents: sourceAgents,
		TargetLabels: targetLabels,
		Entries:      entries,
		GeneratedAt:  time.Now().UTC(),
		WorkspaceID:  workspaceID,

		HistoryStart:     from,
		HistoryBucketSec: historyBucketSec,
	}, nil
}

// mtrStats holds aggregated MTR metrics for a source-target pair
type mtrStats struct {
	// Latency and jitter of the destination hop, over the traces that arrived.
	AvgLatency float64
	// Loss to the destination, with each trace that never arrived counted as
	// a total loss (see effectiveTraceLoss).
	PacketLoss float64
	Jitter     float64
	Count      int
	// Traces whose final hop answered. 0 with Count > 0 is a dead end.
	Reached     int
	TargetAgent uint
	LastUpdated time.Time
	// How the period ends, when it ends in an outage: no traces arriving
	// at all, or traces that used to reach the target and no longer do.
	Outage *PathOutage
}

// probeTypeOrder defines the stable display order of probe bubbles
var probeTypeOrder = map[string]int{"PING": 0, "MTR": 1, "TRAFFICSIM": 2}

// statusSeverity ranks statuses so the worst can be selected (higher = worse)
var statusSeverity = map[string]int{"healthy": 0, "unknown": 1, "blocked": 1, "degraded": 2, "critical": 3}

// buildMatrixEntries turns scored paths into matrix cells, and the columns
// those cells sit in.
func buildMatrixEntries(paths map[pathKey]*pathRollup, agentByID map[uint]agentInfo) (map[string]TargetLabel, map[string]*ConnectivityMatrixEntry) {
	targets := make(map[string]TargetLabel)
	entries := make(map[string]*ConnectivityMatrixEntry)
	for _, p := range sortedPaths(paths) {
		if p.Base == "" {
			continue
		}
		targetID, targetType := p.Key.dest, "destination"
		if p.Key.agent > 0 {
			targetID, targetType = fmt.Sprintf("agent:%d", p.Key.agent), "agent"
		}
		name := p.Key.destName(agentByID)
		if _, ok := targets[targetID]; !ok {
			targets[targetID] = TargetLabel{ID: targetID, Name: name, Type: targetType}
		}

		h := p.settledHealth()
		status := statusFromHealth(h)
		e := &ConnectivityMatrixEntry{
			SourceAgentID:   p.Key.src,
			SourceAgentName: agentByID[p.Key.src].Name,
			TargetID:        targetID,
			TargetName:      name,
			TargetType:      targetType,
			WorstStatus:     status,
			BestLatency:     sanitizeFloat(p.Tests[p.Base].Metrics.AvgLatency),
			WorstLoss:       sanitizeFloat(p.Tests[p.Base].Metrics.PacketLoss),
			Score:           h.OverallHealth,
			Grade:           h.Grade,
			Summary:         h.Summary,
			BaseSource:      p.Base,
		}
		if note := p.traceNote(); note != "" && status != "unknown" && p.Outage == nil {
			e.Summary = strings.TrimSpace(e.Summary + " " + note)
		}

		for _, typ := range p.testTypes() {
			t := p.Tests[typ]
			ps := ProbeStatusSummary{
				Type:        typ,
				Status:      testStatus(t),
				AvgLatency:  sanitizeFloat(t.Metrics.AvgLatency),
				PacketLoss:  sanitizeFloat(t.Metrics.PacketLoss),
				Jitter:      sanitizeFloat(t.Metrics.JitterAvg),
				LastUpdated: time.Now().UTC().Format(time.RFC3339),
			}
			if !t.LastUpdated.IsZero() {
				ps.LastUpdated = t.LastUpdated.Format(time.RFC3339)
			}
			switch {
			case typ == p.Base:
				if typ == "MTR" && p.DeadEnd > 0 {
					ps.Note = "Traceroute never reaches the target. It may be down, or ignoring these probes."
				}
			case typ == "MTR" && p.DeadEnd > 0:
				ps.Status, ps.excused = "blocked", true
				ps.Note = "Traceroute does not reach the target, but other tests do: it is only ignoring traceroute probes."
			case typ == "PING" && t.Metrics.PacketLoss >= totalLossPct && status == "healthy":
				ps.Status, ps.excused = "blocked", true
				ps.Note = "Ping gets no replies while simulated traffic gets through: something on the path is filtering ICMP."
				e.WorstStatus = "blocked"
			case statusSeverity[ps.Status] > statusSeverity[status]:
				ps.excused = true
				ps.Note = fmt.Sprintf("Reads worse than the path as a whole: %s gets through, and the path is scored on that.", testWord(p.Base))
				if typ == "MTR" {
					ps.Note = fmt.Sprintf("Loss at the traceroute's last hop only: %s gets through, so the far end is most likely rationing its replies.", testWord(p.Base))
				}
			}
			e.ProbeStatus = append(e.ProbeStatus, ps)
		}
		sort.SliceStable(e.ProbeStatus, func(i, j int) bool {
			return probeTypeOrder[e.ProbeStatus[i].Type] < probeTypeOrder[e.ProbeStatus[j].Type]
		})
		entries[fmt.Sprintf("%d:%s", p.Key.src, targetID)] = e
	}
	return targets, entries
}

// testStatus is one test's own status, scored on its own figures.
func testStatus(t *pathTest) string {
	if t.Type == "MTR" {
		in := healthInput{Metrics: t.Metrics, RouteStability: noRouteData, Trace: &traceReach{Traces: t.Traces, Reached: t.Reached}}
		if t.Traces > 0 && t.Reached == 0 {
			in.Metrics = ProbeMetrics{}
		}
		return statusFromHealth(scoreHealth(in))
	}
	return statusFromHealth(computeHealthVector(t.Metrics, noRouteData))
}

// calculateProbeStatus is the status of a latency and loss reading, from the
// same score every path is graded with.
func calculateProbeStatus(latency, packetLoss float64) string {
	if math.IsNaN(latency) || math.IsNaN(packetLoss) {
		return "unknown"
	}
	return statusFromHealth(computeHealthVector(ProbeMetrics{AvgLatency: latency, PacketLoss: packetLoss, SampleCount: fullConfidenceSamples}, noRouteData))
}

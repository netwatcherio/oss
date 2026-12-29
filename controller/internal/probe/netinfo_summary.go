package probe

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"gorm.io/gorm"
)

// NetInfoSummary is the part of an agent's latest network report that list
// views show.
type NetInfoSummary struct {
	InternetProvider string `json:"internet_provider,omitempty"`
	PublicAddress    string `json:"public_address,omitempty"`
}

// netInfoSummaryWindow bounds the lookup. An agent that has not reported its
// network in this long has nothing current to show.
const netInfoSummaryWindow = 30 * 24 * time.Hour

// WorkspaceNetInfoSummaries returns the latest network summary for every
// agent in a workspace, keyed by agent ID, in one ClickHouse query. The
// workspace page used to ask for each agent's full report one request at a
// time, which made its load time grow with the number of agents.
func WorkspaceNetInfoSummaries(ctx context.Context, ch *sql.DB, pg *gorm.DB, workspaceID uint) (map[uint]NetInfoSummary, error) {
	agents, err := getWorkspaceAgents(ctx, pg, workspaceID)
	if err != nil {
		return nil, err
	}
	ids := make([]uint, len(agents))
	for i, a := range agents {
		ids[i] = a.ID
	}
	return latestNetInfoSummaries(ctx, ch, ids, time.Now().UTC().Add(-netInfoSummaryWindow))
}

// latestNetInfoSummaries reads each agent's newest NETINFO row. The inner
// query finds the newest timestamp per agent from small columns only; the
// outer one then reads the payload for just those rows, so the large payload
// column is not scanned for the whole window.
func latestNetInfoSummaries(ctx context.Context, ch *sql.DB, agentIDs []uint, from time.Time) (map[uint]NetInfoSummary, error) {
	if len(agentIDs) == 0 {
		return map[uint]NetInfoSummary{}, nil
	}
	ids, since := agentIDInList(agentIDs), chQuoteTime(from)
	q := fmt.Sprintf(`
SELECT agent_id, payload_raw
FROM probe_data
WHERE type = 'NETINFO'
  AND agent_id IN (%s)
  AND created_at >= %s
  AND (agent_id, created_at) IN (
      SELECT agent_id, max(created_at)
      FROM probe_data
      WHERE type = 'NETINFO'
        AND agent_id IN (%s)
        AND created_at >= %s
      GROUP BY agent_id
  )
`, ids, since, ids, since)

	rows, err := ch.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	latest := make(map[uint]*netInfoPayload, len(agentIDs))
	for rows.Next() {
		var agentID uint64
		var payloadRaw string
		if err := rows.Scan(&agentID, &payloadRaw); err != nil || payloadRaw == "" {
			continue
		}
		var p netInfoPayload
		if err := json.Unmarshal([]byte(payloadRaw), &p); err != nil {
			continue
		}
		p.NormalizeFromLegacy()
		latest[uint(agentID)] = &p
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return summariseNetInfo(latest), nil
}

func summariseNetInfo(latest map[uint]*netInfoPayload) map[uint]NetInfoSummary {
	out := make(map[uint]NetInfoSummary, len(latest))
	for id, p := range latest {
		if p == nil {
			continue
		}
		out[id] = NetInfoSummary{InternetProvider: p.GetISP(), PublicAddress: p.PublicAddress}
	}
	return out
}

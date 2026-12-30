package probe

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
)

// Limits for LatestByProbes, so one request cannot ask for an unbounded scan.
const (
	latestBatchMaxProbes     = 500
	latestBatchDefaultWindow = 7 * 24 * time.Hour
	latestBatchMaxWindow     = 31 * 24 * time.Hour
)

// ClampLatestWindow bounds how far back a batched latest lookup may reach.
func ClampLatestWindow(d time.Duration) time.Duration {
	if d <= 0 {
		return latestBatchDefaultWindow
	}
	if d > latestBatchMaxWindow {
		return latestBatchMaxWindow
	}
	return d
}

// WorkspaceProbeIDs returns which of the given probe IDs belong to the
// workspace, so a batched lookup cannot read another workspace's results.
func WorkspaceProbeIDs(ctx context.Context, pg *gorm.DB, workspaceID uint, probeIDs []uint) ([]uint, error) {
	if len(probeIDs) == 0 {
		return nil, nil
	}
	var ids []uint
	err := pg.WithContext(ctx).Model(&Probe{}).
		Where("workspace_id = ? AND id IN ?", workspaceID, probeIDs).
		Pluck("id", &ids).Error
	return ids, err
}

// LatestByProbes returns the newest row for every (type, probe, reporting
// agent) among the given probes and types, in one query. An agent page used
// to ask for these one request each, several per card.
//
// The inner query finds each group's newest timestamp from small columns
// only; the outer one then reads the payload for just those rows. The time
// bound keeps a probe with no results from scanning every partition.
func LatestByProbes(ctx context.Context, ch *sql.DB, probeIDs []uint, types []string, from time.Time) ([]ProbeData, error) {
	if len(probeIDs) == 0 || len(types) == 0 {
		return []ProbeData{}, nil
	}
	if len(probeIDs) > latestBatchMaxProbes {
		return nil, fmt.Errorf("%w: at most %d probes per request", ErrBadInput, latestBatchMaxProbes)
	}
	quoted := make([]string, len(types))
	for i, t := range types {
		if !Type(t).Valid() {
			return nil, fmt.Errorf("%w: unknown type %q", ErrBadInput, t)
		}
		quoted[i] = chQuoteString(t)
	}
	where := fmt.Sprintf("type IN (%s) AND probe_id IN (%s) AND created_at >= %s",
		strings.Join(quoted, ", "), agentIDInList(probeIDs), chQuoteTime(from))

	q := `
SELECT created_at, type, probe_id, agent_id, probe_agent_id, target, target_agent, payload_raw
FROM probe_data
WHERE ` + where + `
  AND (type, probe_id, agent_id, created_at) IN (
      SELECT type, probe_id, agent_id, max(created_at)
      FROM probe_data
      WHERE ` + where + `
      GROUP BY type, probe_id, agent_id
  )
LIMIT 1 BY type, probe_id, agent_id
`
	rows, err := ch.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []ProbeData{}
	for rows.Next() {
		var r ProbeData
		var typeStr, payload string
		if err := rows.Scan(&r.CreatedAt, &typeStr, &r.ProbeID, &r.AgentID, &r.ProbeAgentID,
			&r.Target, &r.TargetAgent, &payload); err != nil {
			return nil, err
		}
		r.Type = Type(typeStr)
		r.Payload = json.RawMessage(payload)
		out = append(out, r)
	}
	return out, rows.Err()
}

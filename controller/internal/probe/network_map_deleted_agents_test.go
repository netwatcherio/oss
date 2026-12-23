package probe

import (
	"context"
	"testing"

	"netwatcher-controller/internal/agent"
)

// Regression for netwatcherio/oss#30: soft-deleted agents must not appear in
// the network map. getWorkspaceAgents uses a raw Table("agents") query, which
// does not get GORM's automatic deleted_at filter.
func TestGetWorkspaceAgentsExcludesSoftDeleted(t *testing.T) {
	db := newTestDB(t)
	seedAgent(t, db, 1, "", false, 0)
	seedAgent(t, db, 2, "", false, 0)
	if err := db.Delete(&agent.Agent{}, 2).Error; err != nil {
		t.Fatalf("soft-delete agent: %v", err)
	}

	agents, err := getWorkspaceAgents(context.Background(), db, 1)
	if err != nil {
		t.Fatalf("getWorkspaceAgents: %v", err)
	}
	if len(agents) != 1 || agents[0].ID != 1 {
		t.Fatalf("want only agent 1, got %+v", agents)
	}
}

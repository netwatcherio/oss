package web

import (
	"testing"

	"github.com/gofiber/fiber/v2"
)

// Regression for netwatcherio/oss#31: GET /workspaces/:id/agents/global must
// be registered before the /:agentID group. Fiber matches in registration
// order, so otherwise "global" is captured as an agent ID and the request 404s.
func TestAgentsGlobalRouteRegisteredBeforeAgentID(t *testing.T) {
	app := fiber.New()
	panelAgents(app, nil, nil, nil, nil)

	const global = "/workspaces/:id/agents/global"
	const byID = "/workspaces/:id/agents/:agentID"
	globalIdx, byIDIdx := -1, -1
	for i, r := range app.GetRoutes(true) {
		if r.Method != fiber.MethodGet {
			continue
		}
		switch r.Path {
		case global:
			if globalIdx < 0 {
				globalIdx = i
			}
		case byID, byID + "/":
			if byIDIdx < 0 {
				byIDIdx = i
			}
		}
	}
	if globalIdx < 0 || byIDIdx < 0 {
		t.Fatalf("routes not found: global=%d byID=%d", globalIdx, byIDIdx)
	}
	if globalIdx > byIDIdx {
		t.Fatalf("%s (index %d) is registered after %s (index %d) and is shadowed", global, globalIdx, byID, byIDIdx)
	}
}

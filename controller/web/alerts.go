// web/alerts.go
package web

import (
	"database/sql"
	"fmt"
	"net/http"
	"strconv"

	"netwatcher-controller/internal/alert"
	"netwatcher-controller/internal/workspace"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

func panelAlerts(api fiber.Router, db *gorm.DB, ch *sql.DB) {
	wsStore := workspace.NewStore(db)

	// Global alert endpoints (across all user's workspaces)
	alerts := api.Group("/alerts")

	// GET /alerts - List all alerts for user's workspaces
	alerts.Get("/", func(c *fiber.Ctx) error {
		userID := getUserID(c)
		if userID == 0 {
			return c.SendStatus(http.StatusUnauthorized)
		}

		// Get user's workspace IDs
		workspaceIDs, err := getUserWorkspaceIDs(c.UserContext(), db, userID)
		if err != nil {
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}

		if len(workspaceIDs) == 0 {
			return c.JSON(NewListResponse([]alert.Alert{}))
		}

		// Get status filter
		var statusFilter *alert.Status
		if s := c.Query("status"); s != "" {
			status := alert.Status(s)
			statusFilter = &status
		}

		limit := 100
		if l, err := strconv.Atoi(c.Query("limit")); err == nil && l > 0 {
			limit = l
		}

		var allAlerts []alert.Alert
		for _, wsID := range workspaceIDs {
			a, err := alert.ListAlerts(c.UserContext(), db, &wsID, statusFilter, limit)
			if err != nil {
				continue
			}
			allAlerts = append(allAlerts, a...)
		}

		return c.JSON(NewListResponse(allAlerts))
	})

	// GET /alerts/count - Get count of active alerts
	alerts.Get("/count", func(c *fiber.Ctx) error {
		userID := getUserID(c)
		if userID == 0 {
			return c.SendStatus(http.StatusUnauthorized)
		}

		workspaceIDs, err := getUserWorkspaceIDs(c.UserContext(), db, userID)
		if err != nil {
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}

		count, err := alert.CountActiveAlerts(c.UserContext(), db, workspaceIDs)
		if err != nil {
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}

		return c.JSON(fiber.Map{"count": count})
	})

	// alertForUser loads an alert only if the caller belongs to its
	// workspace. Without this any signed-in user could read, acknowledge or
	// resolve any workspace's alerts by guessing IDs.
	alertForUser := func(c *fiber.Ctx) (*alert.Alert, int) {
		userID := getUserID(c)
		if userID == 0 {
			return nil, http.StatusUnauthorized
		}
		a, err := alert.GetAlertByID(c.UserContext(), db, uintParam(c, "id"))
		if err != nil {
			return nil, http.StatusNotFound
		}
		ids, err := getUserWorkspaceIDs(c.UserContext(), db, userID)
		if err != nil {
			return nil, http.StatusInternalServerError
		}
		for _, id := range ids {
			if id == a.WorkspaceID {
				return a, 0
			}
		}
		return nil, http.StatusNotFound
	}

	// GET /alerts/:id - Get single alert
	alerts.Get("/:id", func(c *fiber.Ctx) error {
		a, status := alertForUser(c)
		if a == nil {
			return c.SendStatus(status)
		}
		return c.JSON(a)
	})

	// PATCH /alerts/:id/acknowledge - Acknowledge alert
	alerts.Patch("/:id/acknowledge", func(c *fiber.Ctx) error {
		a, status := alertForUser(c)
		if a == nil {
			return c.SendStatus(status)
		}
		if err := alert.AcknowledgeAlert(c.UserContext(), db, a.ID, getUserID(c)); err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
		}
		return c.JSON(fiber.Map{"ok": true})
	})

	// PATCH /alerts/:id/resolve - Resolve alert
	alerts.Patch("/:id/resolve", func(c *fiber.Ctx) error {
		a, status := alertForUser(c)
		if a == nil {
			return c.SendStatus(status)
		}
		if err := alert.ResolveAlert(c.UserContext(), db, a.ID); err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
		}
		return c.JSON(fiber.Map{"ok": true})
	})

	// -------------------- Alert Rules (per workspace) --------------------
	rules := api.Group("/workspaces/:id/alert-rules")
	rules.Use(RequireWorkspaceAccess(wsStore))

	// GET /workspaces/:id/alert-rules - List rules for workspace
	rules.Get("/", func(c *fiber.Ctx) error {
		wsID := uintParam(c, "id")
		list, err := alert.ListRulesByWorkspace(c.UserContext(), db, wsID)
		if err != nil {
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}
		return c.JSON(NewListResponse(list))
	})

	// POST /workspaces/:id/alert-rules - Create rule (requires CanEdit)
	rules.Post("/", RequireRole(wsStore, CanEdit), func(c *fiber.Ctx) error {
		wsID := uintParam(c, "id")
		var input alert.CreateRuleInput
		if err := c.BodyParser(&input); err != nil {
			return c.SendStatus(http.StatusBadRequest)
		}
		input.WorkspaceID = wsID
		if err := checkRuleScope(c, db, wsID, input.ProbeID, input.AgentID); err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
		}

		rule, err := alert.CreateRule(c.UserContext(), db, input)
		if err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
		}

		return c.Status(http.StatusCreated).JSON(rule)
	})

	// GET /workspaces/:id/alert-rules/:ruleID - Get single rule
	rules.Get("/:ruleID", func(c *fiber.Ctx) error {
		rule := ruleInWorkspace(c, db)
		if rule == nil {
			return c.SendStatus(http.StatusNotFound)
		}
		return c.JSON(rule)
	})

	// PATCH /workspaces/:id/alert-rules/:ruleID - Update rule (requires CanEdit)
	rules.Patch("/:ruleID", RequireRole(wsStore, CanEdit), func(c *fiber.Ctx) error {
		existing := ruleInWorkspace(c, db)
		if existing == nil {
			return c.SendStatus(http.StatusNotFound)
		}
		var input alert.UpdateRuleInput
		if err := c.BodyParser(&input); err != nil {
			return c.SendStatus(http.StatusBadRequest)
		}
		input.ID = existing.ID
		if err := checkRuleScope(c, db, existing.WorkspaceID, input.ProbeID, input.AgentID); err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
		}

		rule, err := alert.UpdateRule(c.UserContext(), db, input)
		if err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
		}
		return c.JSON(rule)
	})

	// DELETE /workspaces/:id/alert-rules/:ruleID - Delete rule (requires CanManage)
	rules.Delete("/:ruleID", RequireRole(wsStore, CanManage), func(c *fiber.Ctx) error {
		existing := ruleInWorkspace(c, db)
		if existing == nil {
			return c.SendStatus(http.StatusNotFound)
		}
		if err := alert.DeleteRule(c.UserContext(), db, existing.ID); err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
		}
		return c.JSON(fiber.Map{"ok": true})
	})

	// GET /workspaces/:id/probes/:probeID/baseline - Get baseline stats for a probe
	api.Get("/workspaces/:id/probes/:probeID/baseline", func(c *fiber.Ctx) error {
		probeID := uintParam(c, "probeID")
		metric := alert.Metric(c.Query("metric", "latency"))
		windowDays := 7
		if wd, err := strconv.Atoi(c.Query("window", "7")); err == nil && wd > 0 {
			windowDays = wd
		}

		if ch == nil {
			return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "ClickHouse not available"})
		}

		stats, err := alert.GetProbeBaseline(c.UserContext(), ch, probeID, metric, windowDays)
		if err != nil {
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}
		if stats.Count == 0 {
			return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "No data available for baseline"})
		}
		return c.JSON(stats)
	})
}

// ruleInWorkspace loads the rule named in the path only if it belongs to the
// workspace named in the path. The workspace is what the caller's role was
// checked against, so a rule from another workspace must not be reachable
// through it.
func ruleInWorkspace(c *fiber.Ctx, db *gorm.DB) *alert.AlertRule {
	rule, err := alert.GetRuleByID(c.UserContext(), db, uintParam(c, "ruleID"))
	if err != nil || rule.WorkspaceID != uintParam(c, "id") {
		return nil
	}
	return rule
}

// checkRuleScope rejects a rule scoped to a probe or agent of another
// workspace. Zero and nil both mean "no scope".
func checkRuleScope(c *fiber.Ctx, db *gorm.DB, workspaceID uint, probeID, agentID *uint) error {
	exists := func(table string, id uint) bool {
		var n int64
		db.WithContext(c.UserContext()).Table(table).
			Where("id = ? AND workspace_id = ? AND deleted_at IS NULL", id, workspaceID).Count(&n)
		return n > 0
	}
	if agentID != nil && *agentID != 0 && !exists("agents", *agentID) {
		return fmt.Errorf("agent %d is not in this workspace", *agentID)
	}
	if probeID != nil && *probeID != 0 && !exists("probes", *probeID) {
		return fmt.Errorf("probe %d is not in this workspace", *probeID)
	}
	return nil
}

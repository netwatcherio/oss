package web

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"

	"netwatcher-controller/internal/admin"
	"netwatcher-controller/internal/agent"
	"netwatcher-controller/internal/deletion"
	"netwatcher-controller/internal/email"
	"netwatcher-controller/internal/probe"
	"netwatcher-controller/internal/users"
	"netwatcher-controller/internal/workspace"

	"github.com/gofiber/fiber/v2"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// RegisterAdminRoutes mounts admin API endpoints under /admin
// All routes require SITE_ADMIN role via AdminMiddleware
func RegisterAdminRoutes(api fiber.Router, db *gorm.DB, deletionStore *deletion.QueueStore, emailStore *email.QueueStore) {
	adminAPI := api.Group("/admin")
	adminAPI.Use(AdminMiddleware(db), adminAuditLog)

	// Stats
	adminAPI.Get("/stats", adminStatsHandler(db))
	adminAPI.Get("/workspace-stats", adminWorkspaceStatsHandler(db))

	// Users
	adminAPI.Get("/users", adminListUsersHandler(db))
	adminAPI.Get("/users/:id", adminGetUserHandler(db))
	adminAPI.Put("/users/:id", adminUpdateUserHandler(db))
	adminAPI.Delete("/users/:id", adminDeleteUserHandler(db))
	adminAPI.Put("/users/:id/role", adminSetUserRoleHandler(db))
	adminAPI.Post("/users/:id/reset-password", adminResetUserPasswordHandler(db, emailStore))

	// Workspaces
	adminAPI.Get("/workspaces", adminListWorkspacesHandler(db))
	adminAPI.Get("/workspaces/:id", adminGetWorkspaceHandler(db))
	adminAPI.Put("/workspaces/:id", adminUpdateWorkspaceHandler(db))
	adminAPI.Delete("/workspaces/:id", adminDeleteWorkspaceHandler(db, deletionStore))
	adminAPI.Post("/workspaces/:id/transfer-ownership", adminTransferOwnershipHandler(db))

	// Workspace members
	adminAPI.Get("/workspaces/:id/members", adminListMembersHandler(db))
	adminAPI.Post("/workspaces/:id/members", adminAddMemberHandler(db, emailStore))
	adminAPI.Put("/workspaces/:wID/members/:mID", adminUpdateMemberHandler(db))
	adminAPI.Delete("/workspaces/:wID/members/:mID", adminRemoveMemberHandler(db))

	// Agents
	adminAPI.Get("/agents", adminListAgentsHandler(db))
	adminAPI.Get("/agents/stats", adminAgentStatsHandler(db))

	// Global Agents
	adminAPI.Get("/global-agents", adminListGlobalAgentsHandler(db))
	adminAPI.Put("/agents/:id/global", adminSetAgentGlobalHandler(db))

	// Debug endpoints for session/connection diagnostics
	adminAPI.Get("/debug/connections", adminDebugConnectionsHandler(db))

	// Voice thresholds — admin-global override applied on top of
	// built-in defaults. Per-workspace overrides live in
	// `Workspace.Settings.voice_thresholds`.
	adminAPI.Get("/voice-thresholds", adminGetVoiceThresholdsHandler(db))
	adminAPI.Put("/voice-thresholds", adminSetVoiceThresholdsHandler(db))
	adminAPI.Delete("/voice-thresholds", adminClearVoiceThresholdsHandler(db))
	adminAPI.Get("/voice-thresholds/defaults", adminDefaultVoiceThresholdsHandler())
}

// adminAuditLog records who made each successful admin change. Reads are not logged.
func adminAuditLog(c *fiber.Ctx) error {
	err := c.Next()
	if c.Method() == fiber.MethodGet || err != nil || c.Response().StatusCode() >= http.StatusBadRequest {
		return err
	}
	log.WithFields(log.Fields{
		"admin_id": currentUserID(c),
		"method":   c.Method(),
		"path":     c.Path(),
	}).Info("[admin] change applied")
	return nil
}

// adminError maps store errors to a status the panel can act on. Anything
// unrecognised is a 500.
func adminError(c *fiber.Ctx, err error) error {
	status := http.StatusInternalServerError
	msg := err.Error()
	switch {
	case errors.Is(err, users.ErrNotFound), errors.Is(err, workspace.ErrNotFound), errors.Is(err, agent.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, users.ErrDuplicateEmail), errors.Is(err, admin.ErrOwnsWorkspaces), errors.Is(err, workspace.ErrOwnerMember):
		status = http.StatusConflict
	case errors.Is(err, workspace.ErrInvalidInput), errors.Is(err, workspace.ErrInvalidRole),
		errors.Is(err, workspace.ErrEmailRequired), errors.Is(err, workspace.ErrNameRequired):
		status = http.StatusBadRequest
	}
	return c.Status(status).JSON(fiber.Map{"error": msg})
}

// adminGetVoiceThresholdsHandler returns the current admin-global
// voice threshold override (or `null` if none is set). The response
// shape mirrors the effective-thresholds JSON so the UI can render
// the merged result by reading both endpoints.
func adminGetVoiceThresholdsHandler(db *gorm.DB) fiber.Handler {
	return func(c *fiber.Ctx) error {
		t, err := probe.GetAdminVoiceThresholds(db)
		if err != nil {
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}
		if t == nil {
			return c.JSON(voiceThresholdResponse{Source: "defaults", Effective: probe.VoiceDefaultThresholds})
		}
		return c.JSON(voiceThresholdResponse{Source: "admin", Override: t, Effective: probe.VoiceDefaultThresholds.MergeOverlay(t)})
	}
}

func adminSetVoiceThresholdsHandler(db *gorm.DB) fiber.Handler {
	return func(c *fiber.Ctx) error {
		var t probe.VoiceThresholds
		if err := c.BodyParser(&t); err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "invalid JSON body: " + err.Error()})
		}
		// Validate against what the override produces once merged, so a lone
		// "warning" can't exceed the default "critical" it inherits.
		effective := probe.VoiceDefaultThresholds.MergeOverlay(&t)
		if err := effective.Validate(); err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
		}
		if err := probe.SetAdminVoiceThresholds(db, &t); err != nil {
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}
		return c.JSON(voiceThresholdResponse{Source: "admin", Override: &t, Effective: effective})
	}
}

func adminClearVoiceThresholdsHandler(db *gorm.DB) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if err := probe.SetAdminVoiceThresholds(db, nil); err != nil {
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}
		return c.JSON(voiceThresholdResponse{Source: "defaults", Effective: probe.VoiceDefaultThresholds})
	}
}

// adminDefaultVoiceThresholdsHandler is a static endpoint that
// returns the built-in defaults — useful for the admin UI to
// render the "Reset to defaults" view.
func adminDefaultVoiceThresholdsHandler() fiber.Handler {
	return func(c *fiber.Ctx) error {
		return c.JSON(probe.VoiceDefaultThresholds)
	}
}

// voiceThresholdResponse is the shape returned by the
// voice-thresholds admin endpoints. The frontend uses `source` to
// decide whether to show a "this is overriding the default" badge
// and `effective` to render the merged view.
type voiceThresholdResponse struct {
	Source    string                 `json:"source"` // "defaults" | "admin"
	Override  *probe.VoiceThresholds `json:"override,omitempty"`
	Effective probe.VoiceThresholds  `json:"effective"`
}

// ==================== Stats ====================

func adminStatsHandler(db *gorm.DB) fiber.Handler {
	return func(c *fiber.Ctx) error {
		stats, err := admin.GetStats(context.Background(), db)
		if err != nil {
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}
		return c.JSON(stats)
	}
}

func adminWorkspaceStatsHandler(db *gorm.DB) fiber.Handler {
	return func(c *fiber.Ctx) error {
		stats, err := admin.GetWorkspaceStats(context.Background(), db)
		if err != nil {
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}
		return c.JSON(fiber.Map{"data": stats})
	}
}

// ==================== Users ====================

func adminListUsersHandler(db *gorm.DB) fiber.Handler {
	return func(c *fiber.Ctx) error {
		limit, offset := intParam(c, "limit", 50, 1, 200), intParam(c, "offset", 0, 0, 1<<30)
		usersList, total, err := admin.ListUsers(c.UserContext(), db, admin.UserFilter{
			Query:  c.Query("q"),
			Role:   c.Query("role"),
			Status: c.Query("status"),
			Limit:  limit,
			Offset: offset,
		})
		if err != nil {
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}

		return c.JSON(fiber.Map{
			"data":   usersList,
			"total":  total,
			"limit":  limit,
			"offset": offset,
		})
	}
}

func adminGetUserHandler(db *gorm.DB) fiber.Handler {
	return func(c *fiber.Ctx) error {
		id := uintParam(c, "id")
		user, err := users.Get(context.Background(), db, id)
		if err != nil {
			if err == users.ErrNotFound {
				return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "user not found"})
			}
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}
		return c.JSON(user)
	}
}

type adminUpdateUserInput struct {
	Email    *string `json:"email"`
	Name     *string `json:"name"`
	Verified *bool   `json:"verified"`
}

func adminUpdateUserHandler(db *gorm.DB) fiber.Handler {
	return func(c *fiber.Ctx) error {
		id := uintParam(c, "id")

		var input adminUpdateUserInput
		if err := c.BodyParser(&input); err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
		}

		if input.Verified != nil && !*input.Verified && currentUserID(c) == id {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "you can't un-verify your own account"})
		}

		// Update profile fields
		if input.Email != nil || input.Name != nil {
			profileInput := users.UpdateProfileInput{
				Email: input.Email,
				Name:  input.Name,
			}
			if err := users.UpdateProfile(context.Background(), db, id, profileInput); err != nil {
				return adminError(c, err)
			}
		}

		// Update verified status
		if input.Verified != nil {
			if err := users.SetVerified(context.Background(), db, id, *input.Verified); err != nil {
				return adminError(c, err)
			}
		}

		user, err := users.Get(context.Background(), db, id)
		if err != nil {
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}
		return c.JSON(user)
	}
}

func adminDeleteUserHandler(db *gorm.DB) fiber.Handler {
	return func(c *fiber.Ctx) error {
		id := uintParam(c, "id")

		// Prevent self-deletion
		currentUser := c.Locals("user").(*users.User)
		if currentUser.ID == id {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "cannot delete yourself"})
		}

		if err := admin.DeleteUser(c.UserContext(), db, id); err != nil {
			return adminError(c, err)
		}

		return c.JSON(fiber.Map{"ok": true})
	}
}

type adminSetRoleInput struct {
	Role string `json:"role"`
}

func adminSetUserRoleHandler(db *gorm.DB) fiber.Handler {
	return func(c *fiber.Ctx) error {
		id := uintParam(c, "id")

		var input adminSetRoleInput
		if err := c.BodyParser(&input); err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
		}

		role := strings.TrimSpace(input.Role)
		if role != "USER" && role != admin.SiteAdminRole {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "role must be USER or SITE_ADMIN"})
		}

		// Prevent self-demotion
		currentUser := c.Locals("user").(*users.User)
		if currentUser.ID == id && role != admin.SiteAdminRole {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "cannot demote yourself"})
		}

		if err := users.SetRole(context.Background(), db, id, role); err != nil {
			if err == users.ErrNotFound {
				return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "user not found"})
			}
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}

		user, _ := users.Get(context.Background(), db, id)
		return c.JSON(user)
	}
}

// adminResetUserPasswordHandler triggers a password reset email for the given
// user on behalf of an admin. Returns the same generic response as the
// user-facing forgot-password endpoint to preserve consistent UX semantics.
func adminResetUserPasswordHandler(db *gorm.DB, emailStore *email.QueueStore) fiber.Handler {
	return func(c *fiber.Ctx) error {
		id := uintParam(c, "id")

		target, err := users.Get(context.Background(), db, id)
		if err != nil {
			if err == users.ErrNotFound {
				return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "user not found"})
			}
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}

		if emailStore == nil {
			return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "email service unavailable"})
		}

		expiryHours := users.GetPasswordResetExpiryHours()
		resetToken, err := users.CreateToken(context.Background(), db, target.ID, users.TokenTypePasswordReset, expiryHours)
		if err != nil {
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "failed to create reset token"})
		}
		if err := emailStore.EnqueuePasswordReset(context.Background(), target.Email, target.Name, resetToken.Token, target.ID, expiryHours); err != nil {
			log.WithError(err).WithField("user_id", target.ID).Warn("admin: failed to enqueue password reset email")
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "failed to send reset email"})
		}

		return c.JSON(fiber.Map{
			"success": true,
			"message": "password reset email queued",
		})
	}
}

// ==================== Workspaces ====================

func adminListWorkspacesHandler(db *gorm.DB) fiber.Handler {
	return func(c *fiber.Ctx) error {
		limit, offset := intParam(c, "limit", 50, 1, 200), intParam(c, "offset", 0, 0, 1<<30)
		workspaces, total, err := admin.ListWorkspaces(c.UserContext(), db, admin.WorkspaceFilter{
			Query:  c.Query("q"),
			Limit:  limit,
			Offset: offset,
		})
		if err != nil {
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}

		return c.JSON(fiber.Map{
			"data":   workspaces,
			"total":  total,
			"limit":  limit,
			"offset": offset,
		})
	}
}

func adminGetWorkspaceHandler(db *gorm.DB) fiber.Handler {
	return func(c *fiber.Ctx) error {
		store := workspace.NewStore(db)
		id := uintParam(c, "id")

		ws, err := store.GetWorkspace(context.Background(), id)
		if err != nil {
			if err == workspace.ErrNotFound {
				return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "workspace not found"})
			}
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}

		members, err := admin.ListMembers(c.UserContext(), db, id)
		if err != nil {
			return adminError(c, err)
		}
		agents, agentTotal, err := admin.ListAgents(c.UserContext(), db, admin.AgentFilter{WorkspaceID: id, Limit: 200})
		if err != nil {
			return adminError(c, err)
		}

		return c.JSON(fiber.Map{
			"workspace":   ws,
			"members":     members,
			"agents":      agents,
			"agent_total": agentTotal,
		})
	}
}

func adminUpdateWorkspaceHandler(db *gorm.DB) fiber.Handler {
	return func(c *fiber.Ctx) error {
		store := workspace.NewStore(db)
		id := uintParam(c, "id")

		var input struct {
			Name        *string `json:"name"`
			Description *string `json:"description"`
		}
		if err := c.BodyParser(&input); err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
		}

		ws, err := store.UpdateWorkspace(context.Background(), id, workspace.UpdateWorkspaceInput{
			Name:        input.Name,
			Description: input.Description,
		})
		if err != nil {
			if errors.Is(err, workspace.ErrAlreadyExists) {
				return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "a workspace with that name already exists"})
			}
			return adminError(c, err)
		}
		return c.JSON(ws)
	}
}

func adminDeleteWorkspaceHandler(db *gorm.DB, deletionStore *deletion.QueueStore) fiber.Handler {
	return func(c *fiber.Ctx) error {
		store := workspace.NewStore(db)
		id := uintParam(c, "id")

		if err := store.DeleteWorkspace(context.Background(), deletionStore, id); err != nil {
			if err == workspace.ErrNotFound {
				return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "workspace not found"})
			}
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}
		return c.JSON(fiber.Map{"ok": true})
	}
}

// adminTransferOwnershipHandler hands a workspace to another existing user.
func adminTransferOwnershipHandler(db *gorm.DB) fiber.Handler {
	return func(c *fiber.Ctx) error {
		var input struct {
			UserID uint `json:"user_id"`
		}
		if err := c.BodyParser(&input); err != nil || input.UserID == 0 {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "user_id required"})
		}
		if _, err := users.Get(c.UserContext(), db, input.UserID); err != nil {
			return adminError(c, err)
		}
		if err := workspace.NewStore(db).TransferOwnership(c.UserContext(), uintParam(c, "id"), input.UserID); err != nil {
			return adminError(c, err)
		}
		return c.JSON(fiber.Map{"ok": true})
	}
}

// ==================== Workspace Members ====================

func adminListMembersHandler(db *gorm.DB) fiber.Handler {
	return func(c *fiber.Ctx) error {
		members, err := admin.ListMembers(c.UserContext(), db, uintParam(c, "id"))
		if err != nil {
			return adminError(c, err)
		}
		return c.JSON(fiber.Map{"data": members})
	}
}

type adminAddMemberInput struct {
	UserID uint   `json:"user_id"`
	Email  string `json:"email"`
	Role   string `json:"role"`
}

// adminAddMemberHandler adds an existing user straight away, or emails an
// invite when no account has that address.
func adminAddMemberHandler(db *gorm.DB, emailStore *email.QueueStore) fiber.Handler {
	return func(c *fiber.Ctx) error {
		ctx := c.UserContext()
		store := workspace.NewStore(db)

		var input adminAddMemberInput
		if err := c.BodyParser(&input); err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
		}
		role := workspace.Role(strings.ToUpper(input.Role))
		if !role.Valid() || role == workspace.RoleOwner {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "role must be VIEWER, USER or ADMIN; use transfer ownership to change the owner"})
		}
		ws, err := store.GetWorkspace(ctx, uintParam(c, "id"))
		if err != nil {
			return adminError(c, err)
		}
		if input.UserID != 0 {
			u, err := users.Get(ctx, db, input.UserID)
			if err != nil {
				return adminError(c, err)
			}
			input.Email = u.Email
		}

		member, err := InviteMemberWithEmail(ctx, db, store, emailStore, ws.ID, ws.Name, input.Email, role, currentUserID(c))
		if errors.Is(err, workspace.ErrAlreadyExists) {
			return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "that person is already a member or has a pending invite"})
		}
		if err != nil {
			return adminError(c, err)
		}
		return c.JSON(member)
	}
}

func adminUpdateMemberHandler(db *gorm.DB) fiber.Handler {
	return func(c *fiber.Ctx) error {
		var input struct {
			Role string `json:"role"`
		}
		if err := c.BodyParser(&input); err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
		}
		role := workspace.Role(strings.ToUpper(input.Role))
		member, err := workspace.NewStore(db).UpdateMemberRole(c.UserContext(), uintParam(c, "wID"), uintParam(c, "mID"), role)
		if err != nil {
			return adminError(c, err)
		}
		return c.JSON(member)
	}
}

func adminRemoveMemberHandler(db *gorm.DB) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if err := workspace.NewStore(db).RemoveMember(c.UserContext(), uintParam(c, "wID"), uintParam(c, "mID")); err != nil {
			return adminError(c, err)
		}
		return c.JSON(fiber.Map{"ok": true})
	}
}

// ==================== Agents ====================

func adminListAgentsHandler(db *gorm.DB) fiber.Handler {
	return func(c *fiber.Ctx) error {
		limit, offset := intParam(c, "limit", 50, 1, 200), intParam(c, "offset", 0, 0, 1<<30)
		agents, total, err := admin.ListAgents(c.UserContext(), db, admin.AgentFilter{
			Query:       c.Query("q"),
			Status:      c.Query("status"),
			Version:     c.Query("version"),
			WorkspaceID: uint(intParam(c, "workspace_id", 0, 0, 1<<30)),
			Limit:       limit,
			Offset:      offset,
		})
		if err != nil {
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}

		return c.JSON(fiber.Map{
			"data":   agents,
			"total":  total,
			"limit":  limit,
			"offset": offset,
		})
	}
}

func adminAgentStatsHandler(db *gorm.DB) fiber.Handler {
	return func(c *fiber.Ctx) error {
		stats, err := admin.GetWorkspaceStats(context.Background(), db)
		if err != nil {
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}
		return c.JSON(fiber.Map{"data": stats})
	}
}

// ==================== Debug ====================

// EnrichedConnection adds friendly names to connection info
type EnrichedConnection struct {
	AgentID       uint   `json:"agent_id"`
	AgentName     string `json:"agent_name"`
	WorkspaceID   uint   `json:"workspace_id"`
	WorkspaceName string `json:"workspace_name"`
	ConnID        string `json:"conn_id"`
	ClientIP      string `json:"client_ip"`
	ConnectedAt   string `json:"connected_at"`
}

// WorkspaceGroup groups connections by workspace
type WorkspaceGroup struct {
	WorkspaceID   uint                 `json:"workspace_id"`
	WorkspaceName string               `json:"workspace_name"`
	AgentCount    int                  `json:"agent_count"`
	Connections   []EnrichedConnection `json:"connections"`
}

// adminDebugConnectionsHandler returns active WebSocket connection info for debugging
func adminDebugConnectionsHandler(db *gorm.DB) fiber.Handler {
	return func(c *fiber.Ctx) error {
		hub := GetAgentHub()
		connections := hub.GetActiveConnections()

		// Collect all agent IDs and workspace IDs
		agentIDs := make([]uint, 0, len(connections))
		workspaceIDs := make([]uint, 0, len(connections))
		for _, conn := range connections {
			agentIDs = append(agentIDs, conn.AgentID)
			workspaceIDs = append(workspaceIDs, conn.WorkspaceID)
		}

		// Fetch agent names
		agentNames := make(map[uint]string)
		if len(agentIDs) > 0 {
			var agents []struct {
				ID   uint
				Name string
			}
			db.Table("agents").Select("id, name").Where("id IN ?", agentIDs).Find(&agents)
			for _, a := range agents {
				agentNames[a.ID] = a.Name
			}
		}

		// Fetch workspace names
		workspaceNames := make(map[uint]string)
		if len(workspaceIDs) > 0 {
			var workspaces []struct {
				ID   uint
				Name string
			}
			db.Table("workspaces").Select("id, name").Where("id IN ?", workspaceIDs).Find(&workspaces)
			for _, w := range workspaces {
				workspaceNames[w.ID] = w.Name
			}
		}

		// Build enriched connections and group by workspace
		groupMap := make(map[uint]*WorkspaceGroup)
		enriched := []EnrichedConnection{} // never null: the panel reads .length

		for _, conn := range connections {
			ec := EnrichedConnection{
				AgentID:       conn.AgentID,
				AgentName:     agentNames[conn.AgentID],
				WorkspaceID:   conn.WorkspaceID,
				WorkspaceName: workspaceNames[conn.WorkspaceID],
				ConnID:        conn.ConnID,
				ClientIP:      conn.ClientIP,
				ConnectedAt:   conn.ConnectedAt.Format("2006-01-02T15:04:05Z07:00"),
			}
			enriched = append(enriched, ec)

			// Group by workspace
			if _, exists := groupMap[conn.WorkspaceID]; !exists {
				groupMap[conn.WorkspaceID] = &WorkspaceGroup{
					WorkspaceID:   conn.WorkspaceID,
					WorkspaceName: workspaceNames[conn.WorkspaceID],
					Connections:   []EnrichedConnection{},
				}
			}
			groupMap[conn.WorkspaceID].Connections = append(groupMap[conn.WorkspaceID].Connections, ec)
			groupMap[conn.WorkspaceID].AgentCount++
		}

		// Convert map to slice
		groups := make([]WorkspaceGroup, 0, len(groupMap))
		for _, g := range groupMap {
			groups = append(groups, *g)
		}
		sort.Slice(groups, func(i, j int) bool {
			return strings.ToLower(groups[i].WorkspaceName) < strings.ToLower(groups[j].WorkspaceName)
		})

		return c.JSON(fiber.Map{
			"connected_count": len(connections),
			"workspace_count": len(groups),
			"connections":     enriched,
			"by_workspace":    groups,
		})
	}
}

// ==================== Global Agents ====================

func adminListGlobalAgentsHandler(db *gorm.DB) fiber.Handler {
	return func(c *fiber.Ctx) error {
		agents, err := admin.ListGlobalAgents(context.Background(), db)
		if err != nil {
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}
		return c.JSON(fiber.Map{"data": agents})
	}
}

func adminSetAgentGlobalHandler(db *gorm.DB) fiber.Handler {
	return func(c *fiber.Ctx) error {
		agentID := uintParam(c, "id")

		var input struct {
			IsGlobal             bool  `json:"is_global"`
			BidirectionalDefault *bool `json:"bidirectional_default"`
		}
		if err := c.BodyParser(&input); err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
		}

		// Default bidirectional to true if not specified
		bidirDefault := true
		if input.BidirectionalDefault != nil {
			bidirDefault = *input.BidirectionalDefault
		}

		if err := agent.SetGlobalStatus(context.Background(), db, agentID, input.IsGlobal, bidirDefault); err != nil {
			if err == agent.ErrNotFound {
				return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "agent not found"})
			}
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}

		// Return updated agent
		a, err := agent.GetAgentByID(context.Background(), db, agentID)
		if err != nil {
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}
		return c.JSON(a)
	}
}

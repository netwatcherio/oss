package admin

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"netwatcher-controller/internal/users"
	"netwatcher-controller/internal/workspace"

	"gorm.io/gorm"
)

// OnlineWindow is how recently an agent must have checked in to count as online.
const OnlineWindow = 5 * time.Minute

// UnknownVersion filters for agents that never reported a version.
const UnknownVersion = "unknown"

// ErrOwnsWorkspaces is returned when deleting a user would orphan workspaces.
var ErrOwnsWorkspaces = errors.New("this user still owns workspaces; transfer or delete those first")

// neverSeenBefore separates real check-ins from Go's zero time, which is what
// last_seen_at holds until an agent first connects.
var neverSeenBefore = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

func clampPage(limit, offset int) (int, int) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

// likePattern builds a case-insensitive "contains" pattern in which the
// user's own % and _ are literal. Use with `LIKE ? ESCAPE '!'`.
func likePattern(q string) string {
	q = strings.ToLower(strings.TrimSpace(q))
	return "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(q) + "%"
}

// -------------------- Users --------------------

// UserFilter narrows ListUsers. Zero values mean "any".
type UserFilter struct {
	Query  string
	Role   string // USER | SITE_ADMIN
	Status string // verified | unverified | pending
	Limit  int
	Offset int
}

// UserRow is a user plus what an admin needs to know before acting on them.
type UserRow struct {
	users.User      `gorm:"embedded"`
	Pending         bool  `json:"pending" gorm:"-"` // invited, hasn't set a password
	WorkspaceCount  int64 `json:"workspace_count"`
	OwnedWorkspaces int64 `json:"owned_workspaces"`
}

// ListUsers returns a page of users and the total matching the filter.
func ListUsers(ctx context.Context, db *gorm.DB, f UserFilter) ([]UserRow, int64, error) {
	limit, offset := clampPage(f.Limit, f.Offset)
	tx := db.WithContext(ctx).Table("users")

	if strings.TrimSpace(f.Query) != "" {
		p := likePattern(f.Query)
		tx = tx.Where("(LOWER(users.email) LIKE ? ESCAPE '!' OR LOWER(users.name) LIKE ? ESCAPE '!')", p, p)
	}
	if f.Role != "" {
		tx = tx.Where("users.role = ?", f.Role)
	}
	switch f.Status {
	case "verified":
		tx = tx.Where("users.verified = ?", true)
	case "unverified":
		tx = tx.Where("users.verified = ? AND users.password_hash <> ''", false)
	case "pending":
		tx = tx.Where("users.password_hash = ''")
	}

	var total int64
	if err := tx.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	rows := []UserRow{}
	err := tx.Session(&gorm.Session{}).
		Select(`users.*,
			(SELECT COUNT(*) FROM workspace_members m WHERE m.user_id = users.id AND m.deleted_at IS NULL) AS workspace_count,
			(SELECT COUNT(*) FROM workspaces w WHERE w.owner_id = users.id AND w.deleted_at IS NULL) AS owned_workspaces`).
		Order("users.id DESC").Limit(limit).Offset(offset).
		Scan(&rows).Error
	if err != nil {
		return nil, 0, err
	}
	for i := range rows {
		rows[i].Pending = rows[i].PasswordHash == ""
	}
	return rows, total, nil
}

// DeleteUser removes a user with their memberships, sessions and tokens.
// It refuses while the user still owns a workspace.
func DeleteUser(ctx context.Context, db *gorm.DB, id uint) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var owned int64
		if err := tx.Model(&workspace.Workspace{}).Where("owner_id = ?", id).Count(&owned).Error; err != nil {
			return err
		}
		if owned > 0 {
			return ErrOwnsWorkspaces
		}
		for _, m := range []any{&workspace.Member{}, &users.Session{}, &users.UserToken{}} {
			if err := tx.Where("user_id = ?", id).Delete(m).Error; err != nil {
				return err
			}
		}
		return users.Delete(ctx, tx, id)
	})
}

// -------------------- Workspaces --------------------

// WorkspaceFilter narrows ListWorkspaces.
type WorkspaceFilter struct {
	Query  string // name, description or owner email
	Limit  int
	Offset int
}

// WorkspaceRow is a workspace with its owner and usage counts.
type WorkspaceRow struct {
	ID           uint      `json:"id"`
	Name         string    `json:"name"`
	Description  string    `json:"description"`
	OwnerID      uint      `json:"owner_id"`
	OwnerEmail   string    `json:"owner_email"`
	OwnerName    string    `json:"owner_name"`
	MemberCount  int64     `json:"member_count"`
	AgentCount   int64     `json:"agent_count"`
	ActiveAgents int64     `json:"active_agents"`
	ProbeCount   int64     `json:"probe_count"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

const workspaceCounts = `
	(SELECT COUNT(*) FROM workspace_members m WHERE m.workspace_id = workspaces.id AND m.deleted_at IS NULL) AS member_count,
	(SELECT COUNT(*) FROM agents a WHERE a.workspace_id = workspaces.id AND a.deleted_at IS NULL) AS agent_count,
	(SELECT COUNT(*) FROM agents a WHERE a.workspace_id = workspaces.id AND a.deleted_at IS NULL AND a.last_seen_at > ?) AS active_agents,
	(SELECT COUNT(*) FROM probes p WHERE p.workspace_id = workspaces.id AND p.deleted_at IS NULL) AS probe_count`

// ListWorkspaces returns a page of workspaces and the total matching the filter.
func ListWorkspaces(ctx context.Context, db *gorm.DB, f WorkspaceFilter) ([]WorkspaceRow, int64, error) {
	limit, offset := clampPage(f.Limit, f.Offset)
	tx := db.WithContext(ctx).Table("workspaces").
		Joins("LEFT JOIN users ON users.id = workspaces.owner_id").
		Where("workspaces.deleted_at IS NULL")
	if strings.TrimSpace(f.Query) != "" {
		p := likePattern(f.Query)
		tx = tx.Where("(LOWER(workspaces.name) LIKE ? ESCAPE '!' OR LOWER(workspaces.description) LIKE ? ESCAPE '!' OR LOWER(users.email) LIKE ? ESCAPE '!')", p, p, p)
	}

	var total int64
	if err := tx.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	rows := []WorkspaceRow{}
	err := tx.Session(&gorm.Session{}).
		Select(`workspaces.id, workspaces.name, workspaces.description, workspaces.owner_id,
			COALESCE(users.email, '') AS owner_email, COALESCE(users.name, '') AS owner_name,
			workspaces.created_at, workspaces.updated_at,`+workspaceCounts, time.Now().Add(-OnlineWindow)).
		Order("workspaces.id DESC").Limit(limit).Offset(offset).
		Scan(&rows).Error
	return rows, total, err
}

// MemberRow is a workspace member with the linked account's current details.
// Members added by user ID have no email of their own.
type MemberRow struct {
	workspace.Member `gorm:"embedded"`
	UserEmail        string `json:"user_email"`
	UserName         string `json:"user_name"`
}

// ListMembers returns a workspace's members with account names and emails.
func ListMembers(ctx context.Context, db *gorm.DB, workspaceID uint) ([]MemberRow, error) {
	rows := []MemberRow{}
	err := db.WithContext(ctx).Table("workspace_members").
		Select("workspace_members.*, COALESCE(users.email, '') AS user_email, COALESCE(users.name, '') AS user_name").
		Joins("LEFT JOIN users ON users.id = workspace_members.user_id AND workspace_members.user_id <> 0").
		Where("workspace_members.workspace_id = ? AND workspace_members.deleted_at IS NULL", workspaceID).
		Order("workspace_members.id ASC").
		Scan(&rows).Error
	return rows, err
}

// -------------------- Agents --------------------

// AgentFilter narrows ListAgents. Zero values mean "any".
type AgentFilter struct {
	Query       string // agent name, location, workspace name or exact agent ID
	Status      string // online | offline | never
	Version     string // exact version, or UnknownVersion
	WorkspaceID uint
	Limit       int
	Offset      int
}

// ListAgents returns a page of agents across workspaces and the total matching the filter.
func ListAgents(ctx context.Context, db *gorm.DB, f AgentFilter) ([]AgentWithWorkspace, int64, error) {
	limit, offset := clampPage(f.Limit, f.Offset)
	cutoff := time.Now().Add(-OnlineWindow)
	tx := db.WithContext(ctx).Table("agents").
		Joins("LEFT JOIN workspaces ON workspaces.id = agents.workspace_id").
		Where("agents.deleted_at IS NULL")

	if q := strings.TrimSpace(f.Query); q != "" {
		p := likePattern(q)
		cond := "LOWER(agents.name) LIKE ? ESCAPE '!' OR LOWER(agents.location) LIKE ? ESCAPE '!' OR LOWER(workspaces.name) LIKE ? ESCAPE '!'"
		args := []any{p, p, p}
		if id, err := strconv.ParseUint(strings.TrimPrefix(q, "#"), 10, 32); err == nil {
			cond += " OR agents.id = ?"
			args = append(args, id)
		}
		tx = tx.Where("("+cond+")", args...)
	}
	switch f.Status {
	case "online":
		tx = tx.Where("agents.last_seen_at > ?", cutoff)
	case "offline":
		tx = tx.Where("agents.last_seen_at <= ? AND agents.last_seen_at >= ?", cutoff, neverSeenBefore)
	case "never":
		tx = tx.Where("(agents.last_seen_at IS NULL OR agents.last_seen_at < ?)", neverSeenBefore)
	}
	switch f.Version {
	case "":
	case UnknownVersion:
		tx = tx.Where("COALESCE(agents.version, '') = ''")
	default:
		tx = tx.Where("agents.version = ?", f.Version)
	}
	if f.WorkspaceID != 0 {
		tx = tx.Where("agents.workspace_id = ?", f.WorkspaceID)
	}

	var total int64
	if err := tx.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	rows := []AgentWithWorkspace{}
	err := tx.Session(&gorm.Session{}).
		Select(`agents.id, agents.workspace_id, COALESCE(workspaces.name, '') AS workspace_name, agents.name,
			agents.description, agents.version, agents.location, agents.last_seen_at, agents.initialized,
			agents.created_at, agents.is_global`).
		Order("agents.id DESC").Limit(limit).Offset(offset).
		Scan(&rows).Error
	for i := range rows {
		rows[i].IsOnline = rows[i].LastSeenAt.After(cutoff)
	}
	return rows, total, err
}

// VersionCount is how many agents run a given version ("" = never reported).
type VersionCount struct {
	Version string `json:"version"`
	Count   int64  `json:"count"`
}

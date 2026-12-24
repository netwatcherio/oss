package admin

import (
	"context"
	"os"
	"strings"
	"time"

	"netwatcher-controller/internal/users"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// SiteAdminRole is the role value that grants site-wide admin access
const SiteAdminRole = "SITE_ADMIN"

// Config holds admin bootstrap configuration
type Config struct {
	DefaultAdminEmail    string
	DefaultAdminPassword string
}

// LoadConfigFromEnv loads admin configuration from environment variables
func LoadConfigFromEnv() Config {
	return Config{
		DefaultAdminEmail:    getenv("DEFAULT_ADMIN_EMAIL", "admin@netwatcher.local"),
		DefaultAdminPassword: os.Getenv("DEFAULT_ADMIN_PASSWORD"),
	}
}

// BootstrapDefaultAdmin creates a default admin user if no users exist in the database.
// This is intended to be called at startup to ensure there's always a way to access the admin panel.
func BootstrapDefaultAdmin(ctx context.Context, db *gorm.DB, cfg Config) error {
	var count int64
	if err := db.WithContext(ctx).Model(&users.User{}).Count(&count).Error; err != nil {
		return err
	}

	if count > 0 {
		log.Debug("Users exist, skipping default admin bootstrap")
		return nil
	}

	// No users exist - check if we should create default admin
	if cfg.DefaultAdminPassword == "" {
		log.Warn("No users exist and DEFAULT_ADMIN_PASSWORD not set. " +
			"First registered user will have normal privileges. " +
			"Set DEFAULT_ADMIN_PASSWORD to create a default admin on startup.")
		return nil
	}

	email := strings.ToLower(strings.TrimSpace(cfg.DefaultAdminEmail))
	if email == "" {
		email = "admin@netwatcher.local"
	}

	log.WithField("email", email).Info("Creating default site admin user")

	// Create the admin user
	user, err := users.Register(ctx, db, users.RegisterInput{
		Email:    email,
		Password: cfg.DefaultAdminPassword,
		Name:     "Site Admin",
		Role:     SiteAdminRole,
	})
	if err != nil {
		return err
	}

	// Mark as verified
	if err := users.MarkVerified(ctx, db, user.ID); err != nil {
		log.WithError(err).Warn("Failed to mark default admin as verified")
	}

	log.WithFields(log.Fields{
		"id":    user.ID,
		"email": user.Email,
	}).Info("Default site admin created successfully")

	return nil
}

// IsSiteAdmin checks if a user has site admin privileges
func IsSiteAdmin(u *users.User) bool {
	return u != nil && u.Role == SiteAdminRole
}

// Stats holds system-wide statistics
type Stats struct {
	TotalUsers      int64          `json:"total_users"`
	AdminUsers      int64          `json:"admin_users"`
	PendingUsers    int64          `json:"pending_users"` // invited, no password yet
	TotalWorkspaces int64          `json:"total_workspaces"`
	TotalAgents     int64          `json:"total_agents"`
	ActiveAgents    int64          `json:"active_agents"`
	NeverSeenAgents int64          `json:"never_seen_agents"`
	TotalProbes     int64          `json:"total_probes"`
	Versions        []VersionCount `json:"versions"`
	GeneratedAt     time.Time      `json:"generated_at"`
}

// GetStats retrieves system-wide statistics
func GetStats(ctx context.Context, db *gorm.DB) (*Stats, error) {
	stats := &Stats{
		GeneratedAt: time.Now(),
	}

	// Count users
	if err := db.WithContext(ctx).Table("users").Count(&stats.TotalUsers).Error; err != nil {
		return nil, err
	}

	if err := db.WithContext(ctx).Table("users").Where("role = ?", SiteAdminRole).Count(&stats.AdminUsers).Error; err != nil {
		return nil, err
	}
	if err := db.WithContext(ctx).Table("users").Where("password_hash = ''").Count(&stats.PendingUsers).Error; err != nil {
		return nil, err
	}

	// Count workspaces
	if err := db.WithContext(ctx).Table("workspaces").Where("deleted_at IS NULL").Count(&stats.TotalWorkspaces).Error; err != nil {
		return nil, err
	}

	// Count agents
	if err := db.WithContext(ctx).Table("agents").Where("deleted_at IS NULL").Count(&stats.TotalAgents).Error; err != nil {
		return nil, err
	}

	// Count active agents
	fiveMinutesAgo := time.Now().Add(-OnlineWindow)
	if err := db.WithContext(ctx).Table("agents").Where("last_seen_at > ? AND deleted_at IS NULL", fiveMinutesAgo).Count(&stats.ActiveAgents).Error; err != nil {
		return nil, err
	}

	if err := db.WithContext(ctx).Table("agents").
		Where("(last_seen_at IS NULL OR last_seen_at < ?) AND deleted_at IS NULL", neverSeenBefore).
		Count(&stats.NeverSeenAgents).Error; err != nil {
		return nil, err
	}

	stats.Versions = []VersionCount{}
	if err := db.WithContext(ctx).Table("agents").
		Select("COALESCE(version, '') AS version, COUNT(*) AS count").
		Where("deleted_at IS NULL").Group("COALESCE(version, '')").Order("count DESC, version DESC").
		Scan(&stats.Versions).Error; err != nil {
		return nil, err
	}

	// Count probes
	if err := db.WithContext(ctx).Table("probes").Where("deleted_at IS NULL").Count(&stats.TotalProbes).Error; err != nil {
		return nil, err
	}

	return stats, nil
}

// WorkspaceStats holds per-workspace statistics
type WorkspaceStats struct {
	WorkspaceID   uint   `json:"workspace_id"`
	WorkspaceName string `json:"workspace_name"`
	MemberCount   int64  `json:"member_count"`
	AgentCount    int64  `json:"agent_count"`
	ActiveAgents  int64  `json:"active_agents"`
	ProbeCount    int64  `json:"probe_count"`
}

// GetWorkspaceStats retrieves statistics for all workspaces, by name.
func GetWorkspaceStats(ctx context.Context, db *gorm.DB) ([]WorkspaceStats, error) {
	result := []WorkspaceStats{}
	err := db.WithContext(ctx).Table("workspaces").
		Select("workspaces.id AS workspace_id, workspaces.name AS workspace_name,"+workspaceCounts, time.Now().Add(-OnlineWindow)).
		Where("workspaces.deleted_at IS NULL").
		Order("workspaces.name").
		Scan(&result).Error
	return result, err
}

// AgentWithWorkspace represents an agent with its workspace info for admin views
type AgentWithWorkspace struct {
	ID            uint      `json:"id"`
	WorkspaceID   uint      `json:"workspace_id"`
	WorkspaceName string    `json:"workspace_name"`
	Name          string    `json:"name"`
	Description   string    `json:"description"`
	Version       string    `json:"version"`
	Location      string    `json:"location"`
	LastSeenAt    time.Time `json:"last_seen_at"`
	Initialized   bool      `json:"initialized"`
	CreatedAt     time.Time `json:"created_at"`
	IsGlobal      bool      `json:"is_global"`
	IsOnline      bool      `json:"is_online" gorm:"-"`
}

func getenv(key, defaultValue string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return defaultValue
}

// -------------------- Global Agents --------------------

// GlobalAgentInfo represents a global agent with its workspace info for admin views
type GlobalAgentInfo struct {
	ID                   uint      `json:"id"`
	WorkspaceID          uint      `json:"workspace_id"`
	WorkspaceName        string    `json:"workspace_name"`
	Name                 string    `json:"name"`
	Description          string    `json:"description"`
	Version              string    `json:"version"`
	Location             string    `json:"location"`
	LastSeenAt           time.Time `json:"last_seen_at"`
	Initialized          bool      `json:"initialized"`
	CreatedAt            time.Time `json:"created_at"`
	IsOnline             bool      `json:"is_online" gorm:"-"`
	IsGlobal             bool      `json:"is_global"`
	BidirectionalDefault bool      `json:"bidirectional_default"`
	CrossWorkspaceProbes int64     `json:"cross_workspace_probes"` // Number of probes from other workspaces targeting this agent
}

// ListGlobalAgents returns all global agents with workspace info
func ListGlobalAgents(ctx context.Context, db *gorm.DB) ([]GlobalAgentInfo, error) {
	cutoff := time.Now().Add(-OnlineWindow)
	result := []GlobalAgentInfo{}
	err := db.WithContext(ctx).
		Table("agents").
		Select(`agents.id, agents.workspace_id, COALESCE(workspaces.name, '') AS workspace_name, agents.name,
			agents.description, agents.version, agents.location, agents.last_seen_at, agents.initialized,
			agents.created_at, agents.is_global, agents.bidirectional_default,
			(SELECT COUNT(*) FROM probe_targets t JOIN probes p ON p.id = t.probe_id
				WHERE t.agent_id = agents.id AND p.workspace_id <> agents.workspace_id
				AND p.deleted_at IS NULL AND t.deleted_at IS NULL) AS cross_workspace_probes`).
		Joins("LEFT JOIN workspaces ON workspaces.id = agents.workspace_id").
		Where("agents.is_global = ? AND agents.deleted_at IS NULL", true).
		Order("agents.name").
		Scan(&result).Error
	for i := range result {
		result[i].IsOnline = result[i].LastSeenAt.After(cutoff)
	}
	return result, err
}

package admin

import (
	"context"
	"errors"
	"testing"
	"time"

	"netwatcher-controller/internal/agent"
	"netwatcher-controller/internal/users"
	"netwatcher-controller/internal/workspace"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&users.User{}, &users.Session{}, &users.UserToken{}, &agent.Agent{}); err != nil {
		t.Fatal(err)
	}
	if err := workspace.NewStore(db).AutoMigrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		"CREATE TABLE probes (id INTEGER PRIMARY KEY, workspace_id INTEGER, deleted_at DATETIME)",
		"CREATE TABLE probe_targets (id INTEGER PRIMARY KEY, probe_id INTEGER, agent_id INTEGER, deleted_at DATETIME)",
	} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func create(t *testing.T, db *gorm.DB, rows ...any) {
	t.Helper()
	for _, r := range rows {
		if err := db.Create(r).Error; err != nil {
			t.Fatalf("seed %T: %v", r, err)
		}
	}
}

func seed(t *testing.T) *gorm.DB {
	db := newTestDB(t)
	now := time.Now()
	create(t, db,
		&users.User{ID: 1, Email: "owner@x.test", Name: "Owner", PasswordHash: "h", Verified: true},
		&users.User{ID: 2, Email: "plain_user@x.test", PasswordHash: "h"},
		&users.User{ID: 3, Email: "invited@x.test"},
		&users.User{ID: 4, Email: "root@x.test", PasswordHash: "h", Role: SiteAdminRole, Verified: true},
		&workspace.Workspace{ID: 10, Name: "Alpha", OwnerID: 1},
		&workspace.Workspace{ID: 11, Name: "Beta", OwnerID: 1, Description: "100% remote"},
		&workspace.Member{WorkspaceID: 10, UserID: 1, Role: workspace.RoleOwner},
		&workspace.Member{WorkspaceID: 10, UserID: 2, Role: workspace.RoleUser},
		&workspace.Member{WorkspaceID: 10, Email: "later@x.test", Role: workspace.RoleViewer},
		&agent.Agent{ID: 100, WorkspaceID: 10, Name: "edge", Version: "1.2", LastSeenAt: now, IsGlobal: true},
		&agent.Agent{ID: 101, WorkspaceID: 10, Name: "core", Version: "1.1", LastSeenAt: now.Add(-time.Hour)},
		&agent.Agent{ID: 102, WorkspaceID: 11, Name: "new"},
	)
	db.Exec("INSERT INTO probes (id, workspace_id) VALUES (1, 11), (2, 10)")
	db.Exec("INSERT INTO probe_targets (id, probe_id, agent_id) VALUES (1, 1, 100), (2, 2, 100)")
	return db
}

func TestListUsersFiltersAndCounts(t *testing.T) {
	db := seed(t)
	for _, tc := range []struct {
		name string
		f    UserFilter
		want []uint
	}{
		{"all", UserFilter{}, []uint{4, 3, 2, 1}},
		{"search", UserFilter{Query: "OWNER"}, []uint{1}},
		{"underscore is literal", UserFilter{Query: "n_u"}, []uint{2}},
		{"underscore does not match any char", UserFilter{Query: "o_n"}, nil},
		{"role", UserFilter{Role: SiteAdminRole}, []uint{4}},
		{"verified", UserFilter{Status: "verified"}, []uint{4, 1}},
		{"unverified excludes pending", UserFilter{Status: "unverified"}, []uint{2}},
		{"pending", UserFilter{Status: "pending"}, []uint{3}},
	} {
		rows, total, err := ListUsers(context.Background(), db, tc.f)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if int(total) != len(tc.want) || len(rows) != len(tc.want) {
			t.Fatalf("%s: got %d rows (total %d), want %v", tc.name, len(rows), total, tc.want)
		}
		for i := range rows {
			if rows[i].ID != tc.want[i] {
				t.Errorf("%s: row %d = %d, want %d", tc.name, i, rows[i].ID, tc.want[i])
			}
		}
	}
	rows, _, _ := ListUsers(context.Background(), db, UserFilter{Query: "owner"})
	if rows[0].OwnedWorkspaces != 2 || rows[0].WorkspaceCount != 1 {
		t.Errorf("owner counts = %d owned, %d member", rows[0].OwnedWorkspaces, rows[0].WorkspaceCount)
	}
}

func TestListWorkspacesSearchTotalAndOwner(t *testing.T) {
	db := seed(t)
	rows, total, err := ListWorkspaces(context.Background(), db, WorkspaceFilter{Limit: 1})
	if err != nil || total != 2 || len(rows) != 1 {
		t.Fatalf("page: rows=%d total=%d err=%v", len(rows), total, err)
	}
	rows, total, err = ListWorkspaces(context.Background(), db, WorkspaceFilter{Query: "alph"})
	if err != nil || total != 1 {
		t.Fatalf("search: total=%d err=%v", total, err)
	}
	if r := rows[0]; r.OwnerEmail != "owner@x.test" || r.MemberCount != 3 || r.AgentCount != 2 || r.ActiveAgents != 1 {
		t.Errorf("row = %+v", r)
	}
	if _, total, _ = ListWorkspaces(context.Background(), db, WorkspaceFilter{Query: "100%"}); total != 1 {
		t.Errorf("literal %% search total = %d, want 1", total)
	}
}

func TestListAgentsFilters(t *testing.T) {
	db := seed(t)
	for name, tc := range map[string]struct {
		f    AgentFilter
		want uint
	}{
		"online":    {AgentFilter{Status: "online"}, 100},
		"offline":   {AgentFilter{Status: "offline"}, 101},
		"never":     {AgentFilter{Status: "never"}, 102},
		"unknown v": {AgentFilter{Version: UnknownVersion}, 102},
		"version":   {AgentFilter{Version: "1.1"}, 101},
		"workspace": {AgentFilter{WorkspaceID: 11}, 102},
		"by id":     {AgentFilter{Query: "#101"}, 101},
		"ws name":   {AgentFilter{Query: "beta"}, 102},
	} {
		rows, total, err := ListAgents(context.Background(), db, tc.f)
		if err != nil || total != 1 || len(rows) != 1 || rows[0].ID != tc.want {
			t.Errorf("%s: rows=%+v total=%d err=%v, want agent %d", name, rows, total, err, tc.want)
		}
	}
}

func TestGlobalAgentsCountsOnlyOtherWorkspaces(t *testing.T) {
	rows, err := ListGlobalAgents(context.Background(), seed(t))
	if err != nil || len(rows) != 1 || rows[0].CrossWorkspaceProbes != 1 || !rows[0].IsOnline {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
}

func TestStats(t *testing.T) {
	s, err := GetStats(context.Background(), seed(t))
	if err != nil {
		t.Fatal(err)
	}
	if s.AdminUsers != 1 || s.PendingUsers != 1 || s.TotalAgents != 3 || s.ActiveAgents != 1 || s.NeverSeenAgents != 1 || len(s.Versions) != 3 {
		t.Errorf("stats = %+v", s)
	}
}

func TestDeleteUser(t *testing.T) {
	db := seed(t)
	ctx := context.Background()
	if err := DeleteUser(ctx, db, 1); !errors.Is(err, ErrOwnsWorkspaces) {
		t.Fatalf("deleting an owner: err = %v", err)
	}
	create(t, db, &users.Session{UserID: 2, Expiry: time.Now().Add(time.Hour)})
	if err := DeleteUser(ctx, db, 2); err != nil {
		t.Fatal(err)
	}
	var members, sessions int64
	db.Model(&workspace.Member{}).Where("user_id = 2").Count(&members)
	db.Model(&users.Session{}).Where("user_id = 2").Count(&sessions)
	if members != 0 || sessions != 0 {
		t.Errorf("left behind %d memberships, %d sessions", members, sessions)
	}
	if err := DeleteUser(ctx, db, 2); !errors.Is(err, users.ErrNotFound) {
		t.Errorf("second delete: err = %v", err)
	}
}

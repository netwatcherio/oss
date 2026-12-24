package workspace

import (
	"context"
	"errors"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	s := NewStore(db)
	if err := s.AutoMigrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	return s
}

func roleOf(t *testing.T, s *Store, ws, user uint) Role {
	t.Helper()
	m, err := s.GetMemberByUserID(context.Background(), ws, user)
	if err != nil {
		t.Fatalf("member %d: %v", user, err)
	}
	return m.Role
}

func TestTransferOwnershipLeavesOneOwner(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	ws, err := s.CreateWorkspace(ctx, CreateWorkspaceInput{Name: "A", OwnerID: 1})
	if err != nil {
		t.Fatal(err)
	}
	m, err := s.AddMember(ctx, AddMemberInput{WorkspaceID: ws.ID, UserID: 2, Role: RoleViewer})
	if err != nil {
		t.Fatal(err)
	}

	// Existing member is promoted, previous owner demoted.
	if err := s.TransferOwnership(ctx, ws.ID, 2); err != nil {
		t.Fatal(err)
	}
	if a, b := roleOf(t, s, ws.ID, 1), roleOf(t, s, ws.ID, 2); a != RoleAdmin || b != RoleOwner {
		t.Fatalf("roles after transfer: old=%s new=%s", a, b)
	}

	// The owner can't be demoted or removed.
	if _, err := s.UpdateMemberRole(ctx, ws.ID, m.ID, RoleUser); !errors.Is(err, ErrOwnerMember) {
		t.Errorf("demote owner: %v", err)
	}
	if err := s.RemoveMember(ctx, ws.ID, m.ID); !errors.Is(err, ErrOwnerMember) {
		t.Errorf("remove owner: %v", err)
	}

	// A stranger, and a previously removed member, can both receive it.
	if err := s.TransferOwnership(ctx, ws.ID, 3); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveMember(ctx, ws.ID, m.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.TransferOwnership(ctx, ws.ID, 2); err != nil {
		t.Fatal(err)
	}
	if roleOf(t, s, ws.ID, 2) != RoleOwner || roleOf(t, s, ws.ID, 3) != RoleAdmin {
		t.Error("removed member was not restored as owner")
	}
	if err := s.TransferOwnership(ctx, 999, 2); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing workspace: %v", err)
	}
}

func TestReinviteAfterRemoval(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	ws, _ := s.CreateWorkspace(ctx, CreateWorkspaceInput{Name: "A", OwnerID: 1})
	in := CreateInviteInput{WorkspaceID: ws.ID, Email: "p@x.test", Role: RoleUser}
	m, _, err := s.CreateInvite(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveMember(ctx, ws.ID, m.ID); err != nil {
		t.Fatal(err)
	}
	_, token, err := s.CreateInvite(ctx, in)
	if err != nil {
		t.Fatalf("re-invite: %v", err)
	}
	if _, err := s.GetMemberByInviteToken(ctx, token); err != nil {
		t.Errorf("new token unusable: %v", err)
	}
}

func TestUpdateWorkspaceNameErrors(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	a, _ := s.CreateWorkspace(ctx, CreateWorkspaceInput{Name: "A", OwnerID: 1})
	_, _ = s.CreateWorkspace(ctx, CreateWorkspaceInput{Name: "B", OwnerID: 1})
	blank, taken := "  ", "B"
	if _, err := s.UpdateWorkspace(ctx, a.ID, UpdateWorkspaceInput{Name: &blank}); !errors.Is(err, ErrNameRequired) {
		t.Errorf("blank name: %v", err)
	}
	if _, err := s.UpdateWorkspace(ctx, a.ID, UpdateWorkspaceInput{Name: &taken}); !errors.Is(err, ErrAlreadyExists) {
		t.Errorf("taken name: %v", err)
	}
	if ws, err := s.ListWorkspaces(ctx, ListWorkspacesFilter{Query: "a"}); err != nil || len(ws) != 1 {
		t.Errorf("search: %v %v", ws, err)
	}
}

func TestDeletedWorkspaceNameCanBeReused(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	// An existing install still has the old index, which counts deleted rows.
	if err := s.db.Exec("CREATE UNIQUE INDEX uniq_ws_name ON workspaces (name)").Error; err != nil {
		t.Fatal(err)
	}
	if err := s.AutoMigrate(ctx); err != nil {
		t.Fatal(err)
	}
	in := CreateWorkspaceInput{Name: "A", OwnerID: 1}
	a, err := s.CreateWorkspace(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateWorkspace(ctx, in); !errors.Is(err, ErrAlreadyExists) {
		t.Errorf("live name reused: %v", err)
	}
	if err := s.db.Delete(a).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateWorkspace(ctx, in); err != nil {
		t.Errorf("deleted name still taken: %v", err)
	}
}

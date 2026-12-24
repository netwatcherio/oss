package web

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"netwatcher-controller/internal/workspace"

	"github.com/glebarez/sqlite"
	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// Any member used to be able to hand a workspace to anyone. Only the owner may.
func TestTransferOwnershipRequiresOwner(t *testing.T) {
	ctx := context.Background()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	store := workspace.NewStore(db)
	if err := store.AutoMigrate(ctx); err != nil {
		t.Fatal(err)
	}
	ws, err := store.CreateWorkspace(ctx, workspace.CreateWorkspaceInput{Name: "A", OwnerID: 1})
	if err != nil {
		t.Fatal(err)
	}
	for uid, role := range map[uint]workspace.Role{2: workspace.RoleViewer, 3: workspace.RoleAdmin} {
		if _, err := store.AddMember(ctx, workspace.AddMemberInput{WorkspaceID: ws.ID, UserID: uid, Role: role}); err != nil {
			t.Fatal(err)
		}
	}

	for _, tc := range []struct {
		uid  uint
		want int
	}{{2, 403}, {3, 403}, {1, 200}} {
		app := fiber.New()
		app.Use(func(c *fiber.Ctx) error { c.Locals("userID", tc.uid); return c.Next() })
		panelWorkspaces(app, db, nil, nil, nil)
		req := httptest.NewRequest("POST", "/workspaces/1/transfer-ownership", strings.NewReader(`{"newOwnerUserId":2}`))
		req.Header.Set("Content-Type", "application/json")
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != tc.want {
			t.Errorf("user %d: status %d, want %d", tc.uid, res.StatusCode, tc.want)
		}
	}
}

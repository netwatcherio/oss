package web

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"netwatcher-controller/internal/users"
	"netwatcher-controller/internal/workspace"

	"github.com/glebarez/sqlite"
	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

func newInviteTestApp(t *testing.T) (*fiber.App, *gorm.DB, *workspace.Store) {
	t.Helper()
	t.Setenv("REQUIRE_EMAIL_VERIFICATION", "")
	t.Setenv("REGISTRATION_ENABLED", "")
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	store := workspace.NewStore(db)
	if err := store.AutoMigrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&users.User{}, &users.Session{}, &users.UserToken{}); err != nil {
		t.Fatal(err)
	}
	app := fiber.New()
	registerAuthRoutes(app, db, nil)
	RegisterInviteRoutes(app, db, nil)
	return app, db, store
}

func inviteCall(t *testing.T, app *fiber.App, method, path, bearer, body string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	res, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(res.Body)
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	return res.StatusCode, out
}

func memberUserID(t *testing.T, store *workspace.Store, wsID uint, email string) uint {
	t.Helper()
	ms, err := store.ListMembers(context.Background(), wsID)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range ms {
		if m.Email == email {
			return m.UserID
		}
	}
	t.Fatalf("no member row for %s", email)
	return 0
}

// Someone invited by email who signs up on the normal form, not through the
// link, ends up in the workspace.
func TestRegisterClaimsPendingInvite(t *testing.T) {
	app, _, store := newInviteTestApp(t)
	ctx := context.Background()
	ws, _ := store.CreateWorkspace(ctx, workspace.CreateWorkspaceInput{Name: "A", OwnerID: 99})
	if _, _, err := store.CreateInvite(ctx, workspace.CreateInviteInput{WorkspaceID: ws.ID, Email: "p@x.test", Role: workspace.RoleUser}); err != nil {
		t.Fatal(err)
	}
	status, _ := inviteCall(t, app, "POST", "/auth/register", "", `{"email":"P@x.test","password":"correct horse battery","name":"P"}`)
	if status != 200 {
		t.Fatalf("register: %d", status)
	}
	if memberUserID(t, store, ws.ID, "p@x.test") == 0 {
		t.Error("invite still pending after the invited address registered")
	}
}

// With verification required, the invite waits until the address is verified.
func TestRegisterDoesNotClaimWhileUnverified(t *testing.T) {
	app, _, store := newInviteTestApp(t)
	t.Setenv("REQUIRE_EMAIL_VERIFICATION", "true")
	ctx := context.Background()
	ws, _ := store.CreateWorkspace(ctx, workspace.CreateWorkspaceInput{Name: "A", OwnerID: 99})
	_, _, _ = store.CreateInvite(ctx, workspace.CreateInviteInput{WorkspaceID: ws.ID, Email: "p@x.test", Role: workspace.RoleUser})
	if status, _ := inviteCall(t, app, "POST", "/auth/register", "", `{"email":"p@x.test","password":"correct horse battery"}`); status != 200 {
		t.Fatalf("register: %d", status)
	}
	if memberUserID(t, store, ws.ID, "p@x.test") != 0 {
		t.Error("unverified account claimed the invite")
	}
}

// An address that already has an account cannot be signed in through the
// invite link; it accepts while signed in, and only its own invite.
func TestInviteLinkForExistingAccount(t *testing.T) {
	app, _, store := newInviteTestApp(t)
	ctx := context.Background()
	ws, _ := store.CreateWorkspace(ctx, workspace.CreateWorkspaceInput{Name: "A", OwnerID: 99})

	_, reg := inviteCall(t, app, "POST", "/auth/register", "", `{"email":"p@x.test","password":"correct horse battery"}`)
	owner, _ := reg["token"].(string)
	_, reg2 := inviteCall(t, app, "POST", "/auth/register", "", `{"email":"other@x.test","password":"correct horse battery"}`)
	other, _ := reg2["token"].(string)
	if owner == "" || other == "" {
		t.Fatal("register returned no token")
	}
	_, token, err := store.CreateInvite(ctx, workspace.CreateInviteInput{WorkspaceID: ws.ID, Email: "p@x.test", Role: workspace.RoleUser})
	if err != nil {
		t.Fatal(err)
	}

	status, info := inviteCall(t, app, "GET", "/invite/"+token, "", "")
	if status != 200 || info["account_exists"] != true {
		t.Fatalf("info: %d %v", status, info)
	}
	status, out := inviteCall(t, app, "POST", "/invite/"+token+"/complete", "", `{"name":"x","password":"another long password"}`)
	if status != 409 || out["code"] != "account_exists" || out["token"] != nil {
		t.Fatalf("complete for an existing account: %d %v", status, out)
	}
	if status, out := inviteCall(t, app, "POST", "/invite/"+token+"/accept", other, ""); status != 403 || out["code"] != "email_mismatch" {
		t.Fatalf("accept as another account: %d %v", status, out)
	}
	if status, _ := inviteCall(t, app, "POST", "/invite/"+token+"/accept", "", ""); status != 401 {
		t.Fatalf("accept signed out: %d", status)
	}
	if status, out := inviteCall(t, app, "POST", "/invite/"+token+"/accept", owner, ""); status != 200 {
		t.Fatalf("accept: %d %v", status, out)
	}
	if memberUserID(t, store, ws.ID, "p@x.test") == 0 {
		t.Error("invite still pending after accept")
	}
}

// A brand-new address still completes sign-up through the link.
func TestInviteLinkForNewAccount(t *testing.T) {
	app, _, store := newInviteTestApp(t)
	ctx := context.Background()
	ws, _ := store.CreateWorkspace(ctx, workspace.CreateWorkspaceInput{Name: "A", OwnerID: 99})
	_, token, _ := store.CreateInvite(ctx, workspace.CreateInviteInput{WorkspaceID: ws.ID, Email: "n@x.test", Role: workspace.RoleUser})
	status, info := inviteCall(t, app, "GET", "/invite/"+token, "", "")
	if status != 200 || info["account_exists"] != false {
		t.Fatalf("info: %d %v", status, info)
	}
	status, out := inviteCall(t, app, "POST", "/invite/"+token+"/complete", "", `{"name":"N","password":"correct horse battery"}`)
	if status != 200 || out["token"] == nil {
		t.Fatalf("complete: %d %v", status, out)
	}
	if memberUserID(t, store, ws.ID, "n@x.test") == 0 {
		t.Error("member not linked")
	}
}

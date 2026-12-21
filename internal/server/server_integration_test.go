package server_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/business-lens/business-lens/internal/aiclient"
	"github.com/business-lens/business-lens/internal/config"
	"github.com/business-lens/business-lens/internal/server"
	"github.com/business-lens/business-lens/internal/testdb"
)

func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	return newTestServerAI(t, nil)
}

// newTestServerAI builds a test server with an injected AI generator (nil when
// the analyst is not exercised). A fixed dev encryption key is set so the
// credential cipher is available for source tests.
func newTestServerAI(t *testing.T, ai aiclient.Generator) *httptest.Server {
	t.Helper()
	st, cleanup := testdb.Setup(t)
	t.Cleanup(cleanup)
	cfg := config.Config{
		Environment:       "test",
		SessionTTL:        time.Hour,
		InvitationTTL:     time.Hour,
		DataEncryptionKey: []byte("business-lens-dev-insecure-key!!"),
	}
	srv := server.New(st, slog.New(slog.NewTextHandler(io.Discard, nil)), cfg, ai)
	ts := httptest.NewServer(srv.Routes())
	t.Cleanup(ts.Close)
	return ts
}

func newClient(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookiejar: %v", err)
	}
	return &http.Client{Jar: jar}
}

// req performs a JSON request and returns the status code and decoded body.
func req(t *testing.T, c *http.Client, method, url string, body any) (int, map[string]any) {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	httpReq, err := http.NewRequest(method, url, r)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if body != nil {
		httpReq.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.Do(httpReq)
	if err != nil {
		t.Fatalf("do %s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	var out map[string]any
	raw, _ := io.ReadAll(resp.Body)
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	return resp.StatusCode, out
}

func TestAuthAndRBACFlow(t *testing.T) {
	ts := newTestServer(t)

	admin := newClient(t)

	// Unauthenticated access is rejected.
	if status, _ := req(t, admin, http.MethodGet, ts.URL+"/v1/me", nil); status != http.StatusUnauthorized {
		t.Fatalf("GET /v1/me unauthenticated = %d, want 401", status)
	}

	// Signup creates the org and an admin session.
	status, me := req(t, admin, http.MethodPost, ts.URL+"/v1/auth/signup", map[string]string{
		"email": "admin@acme.test", "password": "password1234", "name": "Admin", "organization_name": "Acme",
	})
	if status != http.StatusCreated {
		t.Fatalf("signup = %d (%v)", status, me)
	}
	if me["role"] != "admin" {
		t.Fatalf("signup role = %v, want admin", me["role"])
	}

	// Admin invites a viewer.
	status, inviteResp := req(t, admin, http.MethodPost, ts.URL+"/v1/invitations", map[string]string{
		"email": "viewer@acme.test", "role": "viewer",
	})
	if status != http.StatusCreated {
		t.Fatalf("create invitation = %d (%v)", status, inviteResp)
	}
	inviteToken, _ := inviteResp["token"].(string)
	if inviteToken == "" {
		t.Fatal("invitation token missing from response")
	}

	// The viewer accepts in a fresh session.
	viewer := newClient(t)
	status, vme := req(t, viewer, http.MethodPost, ts.URL+"/v1/auth/accept-invitation", map[string]string{
		"token": inviteToken, "name": "Viewer", "password": "password1234",
	})
	if status != http.StatusOK {
		t.Fatalf("accept invitation = %d (%v)", status, vme)
	}
	if vme["role"] != "viewer" {
		t.Fatalf("accepted role = %v, want viewer", vme["role"])
	}

	// A viewer may NOT invite members (lacks members.manage).
	if status, _ := req(t, viewer, http.MethodPost, ts.URL+"/v1/invitations", map[string]string{
		"email": "x@acme.test", "role": "viewer",
	}); status != http.StatusForbidden {
		t.Fatalf("viewer create invitation = %d, want 403", status)
	}

	// Find the viewer's user id from the admin's member listing.
	_, members := req(t, admin, http.MethodGet, ts.URL+"/v1/members", nil)
	viewerID := ""
	for _, m := range members["members"].([]any) {
		mm := m.(map[string]any)
		if mm["email"] == "viewer@acme.test" {
			viewerID = mm["user_id"].(string)
		}
	}
	if viewerID == "" {
		t.Fatal("viewer not found in member list")
	}

	// Admin promotes the viewer to admin.
	if status, body := req(t, admin, http.MethodPatch, ts.URL+"/v1/members/"+viewerID, map[string]string{
		"role": "admin",
	}); status != http.StatusOK {
		t.Fatalf("promote = %d (%v)", status, body)
	}

	// ROLE CHANGE TAKES EFFECT IMMEDIATELY: the SAME viewer session can now
	// invite members, with no re-login.
	if status, body := req(t, viewer, http.MethodPost, ts.URL+"/v1/invitations", map[string]string{
		"email": "y@acme.test", "role": "analyst",
	}); status != http.StatusCreated {
		t.Fatalf("promoted viewer create invitation = %d (%v), want 201", status, body)
	}

	// Audit is readable by an admin and records the privileged actions.
	status, audit := req(t, admin, http.MethodGet, ts.URL+"/v1/audit", nil)
	if status != http.StatusOK {
		t.Fatalf("get audit = %d", status)
	}
	entries, _ := audit["entries"].([]any)
	seen := map[string]bool{}
	for _, e := range entries {
		seen[e.(map[string]any)["action"].(string)] = true
	}
	for _, want := range []string{"auth.signup", "invitation.created", "member.role_changed"} {
		if !seen[want] {
			t.Errorf("audit missing %q; saw %v", want, seen)
		}
	}

	// Logout clears the session.
	if status, _ := req(t, admin, http.MethodPost, ts.URL+"/v1/auth/logout", nil); status != http.StatusOK {
		t.Fatalf("logout = %d", status)
	}
	if status, _ := req(t, admin, http.MethodGet, ts.URL+"/v1/me", nil); status != http.StatusUnauthorized {
		t.Fatalf("GET /v1/me after logout = %d, want 401", status)
	}
}

func TestLoginWrongPassword(t *testing.T) {
	ts := newTestServer(t)
	c := newClient(t)
	req(t, c, http.MethodPost, ts.URL+"/v1/auth/signup", map[string]string{
		"email": "a@b.test", "password": "password1234", "name": "A", "organization_name": "Org",
	})
	fresh := newClient(t)
	if status, _ := req(t, fresh, http.MethodPost, ts.URL+"/v1/auth/login", map[string]string{
		"email": "a@b.test", "password": "wrongpassword",
	}); status != http.StatusUnauthorized {
		t.Fatalf("login wrong password = %d, want 401", status)
	}
}

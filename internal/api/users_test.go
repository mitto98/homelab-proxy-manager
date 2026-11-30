package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mitto98/homelab-proxy-manager/internal/auth"
)

const adminPassword = "correct horse battery"

// setupAdmin creates the first admin through the API and returns a signed-in client.
func setupAdmin(t *testing.T, ts *httptest.Server) *http.Client {
	t.Helper()
	c := client()
	body := fmt.Sprintf(`{"username":"admin","password":%q}`, adminPassword)
	if got := do(t, c, "POST", ts.URL+"/api/setup", body).StatusCode; got != 201 {
		t.Fatalf("setup: %d", got)
	}
	return c
}

// login returns a client signed in as the user, failing the test otherwise.
func login(t *testing.T, ts *httptest.Server, username, password string) *http.Client {
	t.Helper()
	c := client()
	body := fmt.Sprintf(`{"username":%q,"password":%q}`, username, password)
	if got := do(t, c, "POST", ts.URL+"/api/auth/login", body).StatusCode; got != 200 {
		t.Fatalf("login %s: %d", username, got)
	}
	return c
}

func loginStatus(t *testing.T, ts *httptest.Server, username, password string) int {
	t.Helper()
	body := fmt.Sprintf(`{"username":%q,"password":%q}`, username, password)
	return do(t, client(), "POST", ts.URL+"/api/auth/login", body).StatusCode
}

type apiErr struct {
	Error string `json:"error"`
	Field string `json:"field"`
}

func decodeErr(t *testing.T, res *http.Response) apiErr {
	t.Helper()
	var e apiErr
	if err := json.NewDecoder(res.Body).Decode(&e); err != nil {
		t.Fatal(err)
	}
	return e
}

type userJSON struct {
	ID        int64  `json:"id"`
	Username  string `json:"username"`
	Role      string `json:"role"`
	CreatedAt string `json:"createdAt"`
}

func createUser(t *testing.T, ts *httptest.Server, admin *http.Client, name, password, role string) userJSON {
	t.Helper()
	body := fmt.Sprintf(`{"username":%q,"password":%q,"role":%q}`, name, password, role)
	res := do(t, admin, "POST", ts.URL+"/api/users", body)
	if res.StatusCode != 201 {
		t.Fatalf("create %s: %d %+v", name, res.StatusCode, decodeErr(t, res))
	}
	var u userJSON
	if err := json.NewDecoder(res.Body).Decode(&u); err != nil {
		t.Fatal(err)
	}
	return u
}

func TestSetupPasswordMinimum(t *testing.T) {
	for _, tc := range []struct {
		password string
		want     int
	}{
		{"elevenchars", 400},
		{"twelve chars", 201},
		{strings.Repeat("x", 73), 400},
	} {
		ts := newServer(t)
		body := fmt.Sprintf(`{"username":"admin","password":%q}`, tc.password)
		res := do(t, client(), "POST", ts.URL+"/api/setup", body)
		if res.StatusCode != tc.want {
			t.Errorf("%d characters: got %d, want %d", len(tc.password), res.StatusCode, tc.want)
		}
		if tc.want == 400 {
			if e := decodeErr(t, res); e.Field != "password" {
				t.Errorf("field = %q", e.Field)
			}
		}
	}
}

// A password set before the 12-character rule must keep working at login.
func TestLoginDoesNotRejectShortPasswords(t *testing.T) {
	ts, st := newServerAt(t, t.TempDir())
	hash, _ := auth.HashPassword("short-8")
	if _, err := st.CreateFirstUser(context.Background(), "old", hash); err != nil {
		t.Fatal(err)
	}
	if got := loginStatus(t, ts, "old", "short-8"); got != 200 {
		t.Fatalf("login with an 8-character password: %d", got)
	}
	if got := loginStatus(t, ts, "old", "wrong-pw"); got != 401 {
		t.Fatalf("wrong password: %d", got)
	}
}

func TestUsersCRUD(t *testing.T) {
	ts := newServer(t)
	admin := setupAdmin(t, ts)

	// Created with a padded name; stored trimmed; case-insensitive unique.
	v := createUser(t, ts, admin, "  Vera  ", "viewer password", "viewer")
	if v.Username != "Vera" || v.Role != "viewer" || v.CreatedAt == "" || v.ID == 0 {
		t.Fatalf("created = %+v", v)
	}
	res := do(t, admin, "POST", ts.URL+"/api/users", `{"username":"VERA","password":"another password","role":"viewer"}`)
	if e := decodeErr(t, res); res.StatusCode != 409 || e.Field != "username" {
		t.Errorf("duplicate: %d %+v", res.StatusCode, e)
	}

	// The list never carries hashes, in any spelling.
	res = do(t, admin, "GET", ts.URL+"/api/users", "")
	raw, _ := io.ReadAll(res.Body)
	var list []userJSON
	if err := json.Unmarshal(raw, &list); err != nil || len(list) != 2 || list[0].Username != "admin" || list[1].ID != v.ID {
		t.Fatalf("list = %s (%v)", raw, err)
	}
	for _, banned := range []string{"hash", "$2a$", "$2b$", "assword"} {
		if strings.Contains(string(raw), banned) {
			t.Errorf("list leaks %q: %s", banned, raw)
		}
	}
	res = do(t, admin, "GET", fmt.Sprintf("%s/api/users/%d", ts.URL, v.ID), "")
	raw, _ = io.ReadAll(res.Body)
	if res.StatusCode != 200 || strings.Contains(string(raw), "$2") || strings.Contains(string(raw), "assword") {
		t.Errorf("get: %d %s", res.StatusCode, raw)
	}

	// Promote, then back.
	url := fmt.Sprintf("%s/api/users/%d", ts.URL, v.ID)
	res = do(t, admin, "PUT", url, `{"role":"admin"}`)
	var got userJSON
	json.NewDecoder(res.Body).Decode(&got)
	if res.StatusCode != 200 || got.Role != "admin" {
		t.Errorf("promote: %d %+v", res.StatusCode, got)
	}
	if got := do(t, admin, "PUT", url, `{"role":"viewer"}`).StatusCode; got != 200 {
		t.Errorf("demote with two admins: %d", got)
	}

	if got := do(t, admin, "DELETE", url, "").StatusCode; got != 204 {
		t.Errorf("delete: %d", got)
	}
	for _, m := range []string{"GET", "DELETE"} {
		if got := do(t, admin, m, url, "").StatusCode; got != 404 {
			t.Errorf("%s deleted user: %d", m, got)
		}
	}
	if got := do(t, admin, "PUT", url, `{"role":"viewer"}`).StatusCode; got != 404 {
		t.Errorf("PUT deleted user: %d", got)
	}
}

func TestCreateUserValidation(t *testing.T) {
	ts := newServer(t)
	admin := setupAdmin(t, ts)
	good := "a long enough password"
	for name, tc := range map[string]struct{ body, field string }{
		"empty username":   {fmt.Sprintf(`{"username":"","password":%q,"role":"viewer"}`, good), "username"},
		"blank username":   {fmt.Sprintf(`{"username":"   ","password":%q,"role":"viewer"}`, good), "username"},
		"long username":    {fmt.Sprintf(`{"username":%q,"password":%q,"role":"viewer"}`, strings.Repeat("u", 65), good), "username"},
		"short password":   {`{"username":"u","password":"elevenchars","role":"viewer"}`, "password"},
		"long password":    {fmt.Sprintf(`{"username":"u","password":%q,"role":"viewer"}`, strings.Repeat("p", 73)), "password"},
		"unknown role":     {fmt.Sprintf(`{"username":"u","password":%q,"role":"root"}`, good), "role"},
		"missing role":     {fmt.Sprintf(`{"username":"u","password":%q}`, good), "role"},
		"missing password": {`{"username":"u","role":"viewer"}`, "password"},
	} {
		t.Run(name, func(t *testing.T) {
			res := do(t, admin, "POST", ts.URL+"/api/users", tc.body)
			e := decodeErr(t, res)
			if res.StatusCode != 400 || e.Field != tc.field {
				t.Errorf("got %d %+v, want 400 on %s", res.StatusCode, e, tc.field)
			}
		})
	}
	// The boundaries themselves are accepted.
	createUser(t, ts, admin, strings.Repeat("u", 64), strings.Repeat("p", 12), "viewer")
	createUser(t, ts, admin, "u2", strings.Repeat("p", 72), "viewer")
}

func TestUpdateUserValidation(t *testing.T) {
	ts := newServer(t)
	admin := setupAdmin(t, ts)
	v := createUser(t, ts, admin, "v", "viewer password", "viewer")
	url := fmt.Sprintf("%s/api/users/%d", ts.URL, v.ID)
	for name, tc := range map[string]struct{ body, field string }{
		"bad role":       {`{"role":"root"}`, "role"},
		"missing role":   {`{}`, "role"},
		"short password": {`{"role":"viewer","password":"short"}`, "password"},
	} {
		res := do(t, admin, "PUT", url, tc.body)
		if e := decodeErr(t, res); res.StatusCode != 400 || e.Field != tc.field {
			t.Errorf("%s: %d %+v", name, res.StatusCode, e)
		}
	}
}

func TestViewerCannotManageUsers(t *testing.T) {
	ts := newServer(t)
	admin := setupAdmin(t, ts)
	createUser(t, ts, admin, "v", "viewer password", "viewer")
	viewer := login(t, ts, "v", "viewer password")
	for _, r := range [][2]string{
		{"GET", "/api/users"}, {"POST", "/api/users"}, {"GET", "/api/users/1"},
		{"PUT", "/api/users/1"}, {"DELETE", "/api/users/1"},
	} {
		if got := do(t, viewer, r[0], ts.URL+r[1], `{}`).StatusCode; got != 403 {
			t.Errorf("viewer %s %s: %d, want 403", r[0], r[1], got)
		}
	}
}

func TestLastAdminIsProtected(t *testing.T) {
	ts := newServer(t)
	admin := setupAdmin(t, ts)
	var me userJSON
	json.NewDecoder(do(t, admin, "GET", ts.URL+"/api/auth/me", "").Body).Decode(&me)
	url := fmt.Sprintf("%s/api/users/%d", ts.URL, me.ID)

	// By themselves, and with a password change in the same request.
	for _, body := range []string{`{"role":"viewer"}`, `{"role":"viewer","password":"a brand new password"}`} {
		res := do(t, admin, "PUT", url, body)
		if e := decodeErr(t, res); res.StatusCode != 409 || !strings.Contains(e.Error, "last admin") {
			t.Errorf("demote self %s: %d %+v", body, res.StatusCode, e)
		}
	}
	res := do(t, admin, "DELETE", url, "")
	if e := decodeErr(t, res); res.StatusCode != 409 || !strings.Contains(e.Error, "last admin") {
		t.Errorf("delete self: %d %+v", res.StatusCode, e)
	}
	// The refused request changed nothing: still an admin, same password, still signed in.
	if got := do(t, admin, "GET", ts.URL+"/api/users", "").StatusCode; got != 200 {
		t.Errorf("admin lost access: %d", got)
	}
	if got := loginStatus(t, ts, "admin", adminPassword); got != 200 {
		t.Errorf("password changed by a refused request: %d", got)
	}

	// Once a second admin exists, the first can step down.
	second := createUser(t, ts, admin, "second", "second admin pass", "admin")
	if got := do(t, admin, "PUT", url, `{"role":"viewer"}`).StatusCode; got != 200 {
		t.Errorf("demote with a second admin: %d", got)
	}
	// Now the second one is the last.
	other := login(t, ts, "second", "second admin pass")
	if got := do(t, other, "DELETE", fmt.Sprintf("%s/api/users/%d", ts.URL, second.ID), "").StatusCode; got != 409 {
		t.Errorf("delete the new last admin: %d", got)
	}
}

func TestDeletingAUserEndsTheirSessions(t *testing.T) {
	ts := newServer(t)
	admin := setupAdmin(t, ts)
	v := createUser(t, ts, admin, "v", "viewer password", "viewer")
	viewer := login(t, ts, "v", "viewer password")
	if got := do(t, viewer, "GET", ts.URL+"/api/auth/me", "").StatusCode; got != 200 {
		t.Fatal(got)
	}
	do(t, admin, "DELETE", fmt.Sprintf("%s/api/users/%d", ts.URL, v.ID), "")
	if got := do(t, viewer, "GET", ts.URL+"/api/auth/me", "").StatusCode; got != 401 {
		t.Errorf("session of a deleted user: %d, want 401", got)
	}
	if got := loginStatus(t, ts, "v", "viewer password"); got != 401 {
		t.Errorf("deleted user can sign in: %d", got)
	}
}

func TestAdminPasswordResetEndsTheirSessions(t *testing.T) {
	ts := newServer(t)
	admin := setupAdmin(t, ts)
	v := createUser(t, ts, admin, "v", "viewer password", "viewer")
	viewer := login(t, ts, "v", "viewer password")
	res := do(t, admin, "PUT", fmt.Sprintf("%s/api/users/%d", ts.URL, v.ID), `{"role":"viewer","password":"reset by the admin"}`)
	if res.StatusCode != 200 {
		t.Fatal(res.StatusCode)
	}
	if got := do(t, viewer, "GET", ts.URL+"/api/auth/me", "").StatusCode; got != 401 {
		t.Errorf("old session after a reset: %d, want 401", got)
	}
	if got := loginStatus(t, ts, "v", "viewer password"); got != 401 {
		t.Errorf("old password after a reset: %d", got)
	}
	if got := loginStatus(t, ts, "v", "reset by the admin"); got != 200 {
		t.Errorf("new password: %d", got)
	}
	// The admin resetting their own password stays signed in.
	var me userJSON
	json.NewDecoder(do(t, admin, "GET", ts.URL+"/api/auth/me", "").Body).Decode(&me)
	res = do(t, admin, "PUT", fmt.Sprintf("%s/api/users/%d", ts.URL, me.ID), `{"role":"admin","password":"my own new password"}`)
	if res.StatusCode != 200 {
		t.Fatal(res.StatusCode)
	}
	if got := do(t, admin, "GET", ts.URL+"/api/auth/me", "").StatusCode; got != 200 {
		t.Errorf("admin editing themselves lost the current session: %d", got)
	}
}

func TestChangeOwnPassword(t *testing.T) {
	ts := newServer(t)
	admin := setupAdmin(t, ts)
	createUser(t, ts, admin, "v", "viewer password", "viewer")
	here := login(t, ts, "v", "viewer password")
	elsewhere := login(t, ts, "v", "viewer password")
	url := ts.URL + "/api/auth/password"

	for name, tc := range map[string]struct{ body, field string }{
		"wrong current":   {`{"currentPassword":"not it","newPassword":"a perfectly fine one"}`, "currentPassword"},
		"short new":       {`{"currentPassword":"viewer password","newPassword":"elevenchars"}`, "newPassword"},
		"too long new":    {fmt.Sprintf(`{"currentPassword":"viewer password","newPassword":%q}`, strings.Repeat("n", 73)), "newPassword"},
		"missing current": {`{"newPassword":"a perfectly fine one"}`, "currentPassword"},
	} {
		res := do(t, here, "POST", url, tc.body)
		e := decodeErr(t, res)
		// A wrong current password is a 400, never a 401 (which means signed out).
		if res.StatusCode != 400 || e.Field != tc.field {
			t.Errorf("%s: %d %+v", name, res.StatusCode, e)
		}
	}
	// Nothing changed so far.
	if got := loginStatus(t, ts, "v", "viewer password"); got != 200 {
		t.Fatalf("password changed by a refused request: %d", got)
	}

	if got := do(t, here, "POST", url, `{"currentPassword":"viewer password","newPassword":"a perfectly fine one"}`).StatusCode; got != 204 {
		t.Fatalf("change: %d", got)
	}
	if got := do(t, here, "GET", ts.URL+"/api/auth/me", "").StatusCode; got != 200 {
		t.Errorf("the session that changed the password must stay: %d", got)
	}
	if got := do(t, elsewhere, "GET", ts.URL+"/api/auth/me", "").StatusCode; got != 401 {
		t.Errorf("another session must be revoked: %d", got)
	}
	if got := loginStatus(t, ts, "v", "viewer password"); got != 401 {
		t.Errorf("old password still works: %d", got)
	}
	if got := loginStatus(t, ts, "v", "a perfectly fine one"); got != 200 {
		t.Errorf("new password: %d", got)
	}
	// Unauthenticated callers get 401.
	if got := do(t, client(), "POST", url, `{}`).StatusCode; got != 401 {
		t.Errorf("no session: %d", got)
	}
}

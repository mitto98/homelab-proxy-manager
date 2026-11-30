package api

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/mitto98/homelab-proxy-manager/internal/auth"
	"github.com/mitto98/homelab-proxy-manager/internal/store"
)

// pathParam matches an OpenAPI path parameter such as {id}.
var pathParam = regexp.MustCompile(`\{[^}]+\}`)

var userSeq atomic.Int64

// signedIn creates a user with the given role and a live session, and returns a
// request cookie for it. A fresh user and session per call keeps requests that
// end a session (logout) from affecting later ones.
func sessionFor(t *testing.T, st *store.Store, role string) *http.Cookie {
	t.Helper()
	ctx := context.Background()
	u, err := st.CreateUser(ctx, role+"-"+strconv.Itoa(int(userSeq.Add(1))), "unused-hash", role)
	if err != nil {
		t.Fatal(err)
	}
	token, hash, err := auth.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	if err := st.CreateSession(ctx, hash, u.ID, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	return &http.Cookie{Name: cookieName, Value: token}
}

func send(t *testing.T, method, url string, c *http.Cookie) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	if c != nil {
		req.AddCookie(c)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	return res
}

// Every operation in the contract is tried without a session, as a viewer and
// as an admin. The expectations come from the contract itself (x-public and
// x-role), so a new route is covered without editing this test; what is checked
// is that the server actually behaves as the contract says.
func TestAuthorizationMatrix(t *testing.T) {
	ts, st := newServerAt(t, t.TempDir())
	doc, err := GetSwagger()
	if err != nil {
		t.Fatal(err)
	}
	// Setup is only allowed on an empty database; the matrix creates users
	// directly, so /setup answers 409 (allowed, as far as authorization goes).
	checked := 0
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			checked++
			// Fill path parameters with a valid value: parameter binding runs
			// before the access check, so a malformed one would answer 400.
			url := ts.URL + "/api" + pathParam.ReplaceAllString(path, "1")
			_, hasPublic := op.Extensions["x-public"]
			role, _ := op.Extensions["x-role"].(string)

			for _, who := range []string{"none", "viewer", "admin"} {
				var want string // "401", "403" or "allowed"
				switch {
				case hasPublic:
					want = "allowed"
				case who == "none":
					want = "401"
				case who == "viewer" && role == "admin":
					want = "403"
				default:
					want = "allowed"
				}
				t.Run(op.OperationID+"/"+who, func(t *testing.T) {
					var c *http.Cookie
					if who != "none" {
						c = sessionFor(t, st, who)
					}
					res := send(t, method, url, c)
					var body struct{ Error string }
					_ = json.NewDecoder(res.Body).Decode(&body)
					got := "allowed"
					switch {
					case res.StatusCode == http.StatusForbidden:
						got = "403"
					// A handler may legitimately answer 401 itself (login with
					// bad credentials); the middleware's 401 has its own message.
					case res.StatusCode == http.StatusUnauthorized && body.Error == errUnauthorized.Error():
						got = "401"
					}
					if got != want {
						t.Fatalf("%s %s as %s: want %s, got status %d (%q)", method, path, who, want, res.StatusCode, body.Error)
					}
					if got != "allowed" && body.Error == "" {
						t.Errorf("%s must carry the JSON error shape", got)
					}
				})
			}
		}
	}
	if checked == 0 {
		t.Fatal("contract declares no operation; authorization is untested")
	}
}

// Every operation must declare who may call it, and the declaration must be
// consistent. Without this a new route could ship open to everyone.
func TestEveryOperationDeclaresAccess(t *testing.T) {
	doc, err := GetSwagger()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := policiesOf(doc); err != nil {
		t.Fatal(err)
	}
	// And the contract documents the 403 on every operation that can return it.
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			if _, public := op.Extensions["x-public"]; public {
				continue
			}
			if op.Responses.Status(403) == nil {
				t.Errorf("%s %s (%s): protected operations must document a 403 response", method, path, op.OperationID)
			}
		}
	}
}

// The checker itself must reject each way of getting the annotations wrong.
func TestPolicyRejectsInconsistentContracts(t *testing.T) {
	for name, tc := range map[string]struct {
		mutate func(op *openapi3.Operation)
	}{
		"protected operation without x-role": {func(op *openapi3.Operation) { delete(op.Extensions, "x-role") }},
		"unknown role":                       {func(op *openapi3.Operation) { op.Extensions["x-role"] = "root" }},
		"neither public nor secured": {func(op *openapi3.Operation) {
			delete(op.Extensions, "x-role")
			op.Security = nil
		}},
		"public with security":     {func(op *openapi3.Operation) { op.Extensions["x-public"] = true }},
		"x-public set to false":    {func(op *openapi3.Operation) { op.Extensions["x-public"] = false; delete(op.Extensions, "x-role") }},
		"secured without security": {func(op *openapi3.Operation) { op.Security = nil }},
	} {
		t.Run(name, func(t *testing.T) {
			doc, err := GetSwagger()
			if err != nil {
				t.Fatal(err)
			}
			op := doc.Paths.Find("/hosts").Get // a protected operation (viewer)
			if op.Extensions == nil || op.Extensions["x-role"] == nil {
				t.Fatal("test premise: GET /hosts is protected with x-role")
			}
			tc.mutate(op)
			if _, err := policiesOf(doc); err == nil {
				t.Fatal("inconsistent contract was accepted")
			}
		})
	}
	t.Run("public operation with x-role", func(t *testing.T) {
		doc, _ := GetSwagger()
		op := doc.Paths.Find("/status").Get
		op.Extensions["x-role"] = "viewer"
		if _, err := policiesOf(doc); err == nil {
			t.Fatal("inconsistent contract was accepted")
		}
	})
}

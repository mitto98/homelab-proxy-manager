package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mitto98/homelab-proxy-manager/internal/auth"
	"github.com/mitto98/homelab-proxy-manager/internal/traefiktest"
)

const goodList = `{"name":"Family","users":[{"username":"alice","password":"correct horse battery"}],"rules":["192.168.1.7/16","10.0.0.1"]}`

func decodeList(t *testing.T, res *http.Response) AccessList {
	t.Helper()
	var l AccessList
	if err := json.NewDecoder(res.Body).Decode(&l); err != nil {
		t.Fatalf("decode access list: %v", err)
	}
	return l
}

func TestAccessListsCRUD(t *testing.T) {
	ts, st := newServerAt(t, filepath.Join(t.TempDir(), "data"))
	c := signedIn(t, ts)

	var empty []AccessList
	res := do(t, c, "GET", ts.URL+"/api/access-lists", "")
	if err := json.NewDecoder(res.Body).Decode(&empty); err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("an empty list must be [] (not null), got %v (%v)", empty, err)
	}

	res = do(t, c, "POST", ts.URL+"/api/access-lists", goodList)
	if res.StatusCode != 201 {
		t.Fatalf("create: %d", res.StatusCode)
	}
	restarted(t, res) // the very first apply also creates traefik.yml, so only the header's presence is checked here
	created := decodeList(t, res)
	want := AccessList{Id: created.Id, Name: "Family", Rules: []string{"192.168.0.0/16", "10.0.0.1/32"}, Users: created.Users}
	if len(created.Users) != 1 || created.Users[0].Username != "alice" || !reflect.DeepEqual(created, want) {
		t.Fatalf("created:\n got  %+v\n want %+v", created, want)
	}

	// Neither the password nor the hash may appear in any response.
	url := fmt.Sprintf("%s/api/access-lists/%d", ts.URL, created.Id)
	for _, u := range []string{ts.URL + "/api/access-lists", url} {
		b, _ := io.ReadAll(do(t, c, "GET", u, "").Body)
		if s := string(b); strings.Contains(s, "correct horse") || strings.Contains(s, "$2") || strings.Contains(strings.ToLower(s), "password") {
			t.Errorf("GET %s leaks a credential: %s", u, s)
		}
	}
	stored, _ := st.GetAccessList(context.Background(), created.Id)
	if len(stored.Users) != 1 || stored.Users[0].PasswordHash == "" || !auth.CheckPassword(stored.Users[0].PasswordHash, "correct horse battery") {
		t.Errorf("the stored hash does not match the password: %+v", stored.Users)
	}

	// Once files exist, an Access List change never restarts Traefik.
	// Update: alice keeps her password (omitted), bob is new, rules replaced.
	res = do(t, c, "PUT", url, `{"name":"Family 2","users":[{"username":"alice"},{"username":"bob","password":"another long password"}],"rules":[]}`)
	if res.StatusCode != 200 {
		t.Fatalf("update: %d", res.StatusCode)
	}
	if restarted(t, res) {
		t.Error("an Access List change must not restart Traefik")
	}
	updated := decodeList(t, res)
	if updated.Name != "Family 2" || len(updated.Users) != 2 || len(updated.Rules) != 0 || updated.Rules == nil {
		t.Fatalf("updated: %+v", updated)
	}
	stored, _ = st.GetAccessList(context.Background(), created.Id)
	if !auth.CheckPassword(stored.Users[0].PasswordHash, "correct horse battery") {
		t.Error("an update without a password must keep the old one")
	}

	if got := do(t, c, "DELETE", url, "").StatusCode; got != 204 {
		t.Fatalf("delete: %d", got)
	}
	for _, m := range []string{"GET", "DELETE"} {
		res := do(t, c, m, url, "")
		if res.StatusCode != 404 || decodeError(t, res).Error != "access list not found" {
			t.Errorf("%s after delete: %d", m, res.StatusCode)
		}
	}
	if got := do(t, c, "PUT", url, goodList).StatusCode; got != 404 {
		t.Errorf("update after delete: %d, want 404", got)
	}
}

func TestAccessListValidationErrors(t *testing.T) {
	ts := newServer(t)
	c := signedIn(t, ts)
	for name, tc := range map[string]struct{ body, field string }{
		"blank name":       {`{"name":" ","users":[],"rules":[]}`, "name"},
		"long name":        {`{"name":"` + strings.Repeat("a", 65) + `","users":[],"rules":[]}`, "name"},
		"bad cidr":         {`{"name":"n","users":[],"rules":["10.0.0.0/33"]}`, "rules"},
		"not an address":   {`{"name":"n","users":[],"rules":["home"]}`, "rules"},
		"duplicate rule":   {`{"name":"n","users":[],"rules":["10.0.0.0/8","10.0.0.0/8"]}`, "rules"},
		"colon in user":    {`{"name":"n","users":[{"username":"a:b","password":"correct horse battery"}],"rules":[]}`, "users"},
		"template in user": {`{"name":"n","users":[{"username":"{{ env \"HOME\" }}","password":"correct horse battery"}],"rules":[]}`, "users"},
		"duplicate user":   {`{"name":"n","users":[{"username":"a","password":"correct horse battery"},{"username":"a","password":"correct horse battery"}],"rules":[]}`, "users"},
		"short password":   {`{"name":"n","users":[{"username":"a","password":"short"}],"rules":[]}`, "users"},
		"no password":      {`{"name":"n","users":[{"username":"a"}],"rules":[]}`, "users"},
	} {
		t.Run(name, func(t *testing.T) {
			res := do(t, c, "POST", ts.URL+"/api/access-lists", tc.body)
			if res.StatusCode != 400 {
				t.Fatalf("status %d, want 400", res.StatusCode)
			}
			if e := decodeError(t, res); e.Field == nil || *e.Field != tc.field {
				t.Errorf("error %+v, want field %q", e, tc.field)
			}
		})
	}
	// A new user on an update needs a password too.
	do(t, c, "POST", ts.URL+"/api/access-lists", `{"name":"ok","users":[],"rules":[]}`)
	res := do(t, c, "PUT", ts.URL+"/api/access-lists/1", `{"name":"ok","users":[{"username":"new"}],"rules":[]}`)
	if res.StatusCode != 400 {
		t.Errorf("new user without a password on update: %d, want 400", res.StatusCode)
	}
}

func TestAccessListNameConflict(t *testing.T) {
	ts := newServer(t)
	c := signedIn(t, ts)
	do(t, c, "POST", ts.URL+"/api/access-lists", `{"name":"LAN","users":[],"rules":[]}`)
	res := do(t, c, "POST", ts.URL+"/api/access-lists", `{"name":"lan","users":[],"rules":[]}`)
	if e := decodeError(t, res); res.StatusCode != 409 || e.Field == nil || *e.Field != "name" {
		t.Errorf("duplicate name: %d %+v", res.StatusCode, e)
	}
}

func TestDeleteAccessListInUse(t *testing.T) {
	ts := newServer(t)
	c := signedIn(t, ts)
	res := do(t, c, "POST", ts.URL+"/api/access-lists", `{"name":"lan","users":[],"rules":["10.0.0.0/8"]}`)
	l := decodeList(t, res)

	body := fmt.Sprintf(`{"entrypointIds":[1],"domains":["a.example.com","b.example.com"],"upstreamScheme":"http","upstreamHost":"10.0.0.1","upstreamPort":80,"accessListId":%d}`, l.Id)
	res = do(t, c, "POST", ts.URL+"/api/hosts", body)
	if res.StatusCode != 201 {
		t.Fatalf("create host: %d", res.StatusCode)
	}
	host := decodeHost(t, res)
	if host.AccessListId == nil || *host.AccessListId != l.Id {
		t.Fatalf("host.accessListId = %v", host.AccessListId)
	}
	if got := decodeList(t, do(t, c, "GET", fmt.Sprintf("%s/api/access-lists/%d", ts.URL, l.Id), "")); got.HostCount != 1 {
		t.Errorf("hostCount = %d, want 1", got.HostCount)
	}

	res = do(t, c, "DELETE", fmt.Sprintf("%s/api/access-lists/%d", ts.URL, l.Id), "")
	var inUse struct {
		Error   string
		Domains []string
	}
	json.NewDecoder(res.Body).Decode(&inUse)
	if res.StatusCode != 409 || !reflect.DeepEqual(inUse.Domains, []string{"a.example.com"}) {
		t.Fatalf("delete of a used list: %d %+v, want 409 naming a.example.com", res.StatusCode, inUse)
	}

	// A host naming a list that does not exist is a field error.
	res = do(t, c, "POST", ts.URL+"/api/hosts", fmt.Sprintf(`{"entrypointIds":[1],"domains":["c.example.com"],"upstreamScheme":"http","upstreamHost":"10.0.0.1","upstreamPort":80,"accessListId":99}`))
	if e := decodeError(t, res); res.StatusCode != 400 || e.Field == nil || *e.Field != "accessListId" {
		t.Errorf("missing list: %d %+v", res.StatusCode, e)
	}

	// Releasing the host lets the list go.
	put := strings.Replace(body, fmt.Sprintf(`,"accessListId":%d`, l.Id), "", 1)
	if got := do(t, c, "PUT", fmt.Sprintf("%s/api/hosts/%d", ts.URL, host.Id), put).StatusCode; got != 200 {
		t.Fatalf("release: %d", got)
	}
	if got := do(t, c, "DELETE", fmt.Sprintf("%s/api/access-lists/%d", ts.URL, l.Id), "").StatusCode; got != 204 {
		t.Errorf("delete after release: %d, want 204", got)
	}
}

// getAs sends a GET through Traefik for host, with basic auth when user is set.
func getAs(t *testing.T, tr *traefiktest.Traefik, host, user, pass string) int {
	t.Helper()
	req, _ := http.NewRequest("GET", "http://"+tr.HTTPAddr()+"/", nil)
	req.Host = host
	if user != "" {
		req.SetBasicAuth(user, pass)
	}
	res, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		return -1
	}
	res.Body.Close()
	return res.StatusCode
}

// waitStatus polls until the request gets want, which proves Traefik loaded
// the generated middlewares.
func waitStatus(t *testing.T, tr *traefiktest.Traefik, host, user, pass string, want int) {
	t.Helper()
	deadline := time.Now().Add(reloadTimeout)
	for {
		got := getAs(t, tr, host, user, pass)
		if got == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("GET %s as %q: status %d, want %d\ntraefik output:\n%s", host, user, got, want, tr.Output())
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// The Panel's generated middlewares in a real Traefik: a request without
// credentials is refused (401), a wrong password is refused, a disallowed
// address is refused (403), and the allowed address with the right credentials
// reaches the upstream. Traefik sees the test client as 127.0.0.1.
func TestAccessListEnforcedByTraefik(t *testing.T) {
	t.Parallel()
	tr := traefiktest.Start(t, panelNames)
	ts, _ := newServerAt(t, filepath.Dir(tr.DynamicDir()))
	c := signedIn(t, ts)
	_, uh, up := upstream(t, "secret")

	mk := func(body string) AccessList {
		res := do(t, c, "POST", ts.URL+"/api/access-lists", body)
		if res.StatusCode != 201 {
			t.Fatalf("create list: %d", res.StatusCode)
		}
		return decodeList(t, res)
	}
	host := func(domain string, listID int64) Host {
		body := fmt.Sprintf(`{"entrypointIds":[1],"domains":[%q],"upstreamScheme":"http","upstreamHost":%q,"upstreamPort":%d,"accessListId":%d}`, domain, uh, up, listID)
		res := do(t, c, "POST", ts.URL+"/api/hosts", body)
		if res.StatusCode != 201 {
			t.Fatalf("create host: %d", res.StatusCode)
		}
		return decodeHost(t, res)
	}
	both := mk(`{"name":"both","users":[{"username":"alice","password":"correct horse battery"}],"rules":["127.0.0.0/8"]}`)
	wrongNet := mk(`{"name":"wrongnet","users":[],"rules":["10.0.0.0/8"]}`)
	empty := mk(`{"name":"empty","users":[],"rules":[]}`)

	h := host("both.test", both.Id)
	tr.WaitForRouter(fmt.Sprintf("host-%d-ep-1-http@file", h.Id), reloadTimeout)
	host("wrongnet.test", wrongNet.Id)
	host("empty.test", empty.Id)

	waitStatus(t, tr, "both.test", "", "", http.StatusUnauthorized)
	waitStatus(t, tr, "both.test", "alice", "wrong password!!", http.StatusUnauthorized)
	waitStatus(t, tr, "both.test", "alice", "correct horse battery", http.StatusOK)
	waitStatus(t, tr, "wrongnet.test", "", "", http.StatusForbidden)
	waitStatus(t, tr, "empty.test", "", "", http.StatusOK) // no restriction active

	// Removing the user and the rules from "both" opens the host: edits apply
	// without a restart.
	res := do(t, c, "PUT", fmt.Sprintf("%s/api/access-lists/%d", ts.URL, both.Id), `{"name":"both","users":[],"rules":["10.0.0.0/8"]}`)
	if res.StatusCode != 200 {
		t.Fatalf("update: %d", res.StatusCode)
	}
	waitStatus(t, tr, "both.test", "", "", http.StatusForbidden)
}

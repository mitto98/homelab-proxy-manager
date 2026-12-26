package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const goodEntrypoint = `{"name":"external","bindIp":"192.168.1.5","httpPort":null,"httpsPort":8443,"publicHttpsPort":443}`

func decodeEntrypoint(t *testing.T, res *http.Response) Entrypoint {
	t.Helper()
	var e Entrypoint
	if err := json.NewDecoder(res.Body).Decode(&e); err != nil {
		t.Fatalf("decode entrypoint: %v", err)
	}
	return e
}

// signedOut is a client without a session.
func signedOut() *http.Client { return client() }

func TestEntrypointsCRUD(t *testing.T) {
	ts := newServer(t)
	c := signedIn(t, ts)

	// A new Panel has one entrypoint, in the table like any other.
	var initial []Entrypoint
	res := do(t, c, "GET", ts.URL+"/api/entrypoints", "")
	if err := json.NewDecoder(res.Body).Decode(&initial); err != nil || len(initial) != 1 {
		t.Fatalf("a new Panel's entrypoints: %v (%v)", initial, err)
	}
	if d := initial[0]; d.Id != 1 || d.Name != "default" || d.BindIp != "" || d.HttpPort == nil || *d.HttpPort != 80 ||
		d.HttpsPort != 443 || d.PublicHttpsPort != 0 {
		t.Errorf("the default entrypoint: %+v", d)
	}

	res = do(t, c, "POST", ts.URL+"/api/entrypoints", goodEntrypoint)
	if res.StatusCode != 201 {
		t.Fatalf("create: %d", res.StatusCode)
	}
	created := decodeEntrypoint(t, res)
	want := Entrypoint{Id: created.Id, Name: "external", BindIp: "192.168.1.5", HttpPort: nil,
		HttpsPort: 8443, PublicHttpsPort: 443, CatchAll: "none", CatchAllScheme: "http",
		CreatedAt: created.CreatedAt, UpdatedAt: created.UpdatedAt}
	if created.Id == 0 || !reflect.DeepEqual(created, want) {
		t.Fatalf("created entrypoint:\n got  %+v\n want %+v", created, want)
	}

	url := fmt.Sprintf("%s/api/entrypoints/%d", ts.URL, created.Id)
	if got := decodeEntrypoint(t, do(t, c, "GET", url, "")); !reflect.DeepEqual(got, created) {
		t.Errorf("get differs from create:\n got  %+v\n want %+v", got, created)
	}

	res = do(t, c, "PUT", url, `{"name":"edge","bindIp":"","httpPort":8080,"httpsPort":9443}`)
	if res.StatusCode != 200 {
		t.Fatalf("update: %d", res.StatusCode)
	}
	updated := decodeEntrypoint(t, res)
	if updated.Name != "edge" || updated.BindIp != "" || updated.HttpPort == nil || *updated.HttpPort != 8080 ||
		updated.HttpsPort != 9443 || updated.PublicHttpsPort != 0 || !updated.CreatedAt.Equal(created.CreatedAt) {
		t.Fatalf("update not applied (publicHttpsPort defaults to 0): %+v", updated)
	}

	var list []Entrypoint
	json.NewDecoder(do(t, c, "GET", ts.URL+"/api/entrypoints", "").Body).Decode(&list)
	if len(list) != 2 || !reflect.DeepEqual(list[0], initial[0]) || !reflect.DeepEqual(list[1], updated) {
		t.Fatalf("list after update: %+v", list)
	}

	if got := do(t, c, "DELETE", url, "").StatusCode; got != 204 {
		t.Fatalf("delete: %d", got)
	}
	for _, m := range []string{"GET", "DELETE"} {
		res := do(t, c, m, url, "")
		if res.StatusCode != 404 {
			t.Errorf("%s after delete: %d, want 404", m, res.StatusCode)
		}
		if e := decodeError(t, res); e.Error != "entrypoint not found" {
			t.Errorf("404 body: %+v", e)
		}
	}
	if got := do(t, c, "PUT", url, goodEntrypoint).StatusCode; got != 404 {
		t.Errorf("update after delete: %d, want 404", got)
	}

	// The default one goes like any other, and the list is then empty: [], not
	// null, and nothing assumed in its place.
	if got := do(t, c, "DELETE", ts.URL+"/api/entrypoints/1", "").StatusCode; got != 204 {
		t.Fatalf("delete the default entrypoint: %d", got)
	}
	var empty []Entrypoint
	res = do(t, c, "GET", ts.URL+"/api/entrypoints", "")
	if err := json.NewDecoder(res.Body).Decode(&empty); err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("an empty list must be [] (not null), got %v (%v)", empty, err)
	}
}

func TestEntrypointsNeedASession(t *testing.T) {
	ts := newServer(t)
	signedIn(t, ts) // there is an admin, but this client holds no session
	c := signedOut()
	for _, m := range []struct{ method, url, body string }{
		{"GET", "/api/entrypoints", ""},
		{"POST", "/api/entrypoints", goodEntrypoint},
		{"GET", "/api/entrypoints/1", ""},
		{"PUT", "/api/entrypoints/1", goodEntrypoint},
		{"DELETE", "/api/entrypoints/1", ""},
	} {
		if got := do(t, c, m.method, ts.URL+m.url, m.body).StatusCode; got != 401 {
			t.Errorf("%s %s without a session: %d, want 401", m.method, m.url, got)
		}
	}
}

func TestEntrypointValidationErrors(t *testing.T) {
	ts := newServer(t)
	c := signedIn(t, ts)
	for name, tc := range map[string]struct{ body, field string }{
		"blank name":          {`{"name":"  ","httpsPort":8443}`, "name"},
		"bad bind address":    {`{"name":"n","bindIp":"not-an-ip","httpsPort":8443}`, "bindIp"},
		"zoned bind address":  {`{"name":"n","bindIp":"fe80::1%eth0","httpsPort":8443}`, "bindIp"},
		"https port 0":        {`{"name":"n","httpsPort":0}`, "httpsPort"},
		"https port missing":  {`{"name":"n"}`, "httpsPort"},
		"https port too high": {`{"name":"n","httpsPort":65536}`, "httpsPort"},
		"http port 0":         {`{"name":"n","httpPort":0,"httpsPort":8443}`, "httpPort"},
		"http equals https":   {`{"name":"n","httpPort":8443,"httpsPort":8443}`, "httpPort"},
		"public port too big": {`{"name":"n","httpsPort":8443,"publicHttpsPort":70000}`, "publicHttpsPort"},
	} {
		t.Run(name, func(t *testing.T) {
			for _, m := range []struct{ method, url string }{
				{"POST", ts.URL + "/api/entrypoints"},
				{"PUT", ts.URL + "/api/entrypoints/999"}, // validation comes before the lookup
			} {
				res := do(t, c, m.method, m.url, tc.body)
				if res.StatusCode != 400 {
					t.Fatalf("%s: status %d, want 400", m.method, res.StatusCode)
				}
				if e := decodeError(t, res); e.Field == nil || *e.Field != tc.field {
					t.Errorf("%s: error %+v, want field %q", m.method, e, tc.field)
				}
			}
		})
	}
	if got := do(t, c, "POST", ts.URL+"/api/entrypoints", `{"name":`).StatusCode; got != 400 {
		t.Errorf("malformed JSON: %d, want 400", got)
	}
}

func TestEntrypointNameConflict(t *testing.T) {
	ts := newServer(t)
	c := signedIn(t, ts)
	do(t, c, "POST", ts.URL+"/api/entrypoints", goodEntrypoint)
	res := do(t, c, "POST", ts.URL+"/api/entrypoints", `{"name":"EXTERNAL","httpsPort":9443}`)
	if res.StatusCode != 400 {
		t.Fatalf("duplicate name (ignoring case): %d, want 400", res.StatusCode)
	}
	if e := decodeError(t, res); e.Field == nil || *e.Field != "name" {
		t.Errorf("duplicate name error: %+v, want field name", e)
	}
	second := decodeEntrypoint(t, do(t, c, "POST", ts.URL+"/api/entrypoints", `{"name":"Other","httpsPort":9443}`))
	res = do(t, c, "PUT", fmt.Sprintf("%s/api/entrypoints/%d", ts.URL, second.Id), goodEntrypoint)
	if res.StatusCode != 400 {
		t.Errorf("rename onto an existing name: %d, want 400", res.StatusCode)
	}
	// Keeping its own name is not a conflict.
	res = do(t, c, "PUT", fmt.Sprintf("%s/api/entrypoints/%d", ts.URL, second.Id), `{"name":"other","httpsPort":9444}`)
	if res.StatusCode != 200 {
		t.Errorf("renaming only the case of its own name: %d, want 200", res.StatusCode)
	}
}

func TestEntrypointListenerClashes(t *testing.T) {
	ts := newServer(t)
	c := signedIn(t, ts)
	post := func(body string) *http.Response { return do(t, c, "POST", ts.URL+"/api/entrypoints", body) }

	for name, tc := range map[string]struct{ body, field, names string }{
		"default HTTPS port":                {`{"name":"n","httpsPort":443}`, "httpsPort", `entrypoint "default"`},
		"default HTTP port":                 {`{"name":"n","httpPort":80,"httpsPort":8443}`, "httpPort", `entrypoint "default"`},
		"API port":                          {`{"name":"n","httpsPort":8899}`, "httpsPort", "the API"},
		"API port on loopback":              {`{"name":"n","bindIp":"127.0.0.1","httpsPort":8899}`, "httpsPort", "the API"},
		"address on the default HTTPS port": {`{"name":"n","bindIp":"192.168.1.5","httpsPort":443}`, "httpsPort", `entrypoint "default"`},
	} {
		t.Run(name, func(t *testing.T) {
			res := post(tc.body)
			if res.StatusCode != 400 {
				t.Fatalf("status %d, want 400", res.StatusCode)
			}
			e := decodeError(t, res)
			if e.Field == nil || *e.Field != tc.field || !strings.Contains(e.Error, tc.names) {
				t.Errorf("error %+v, want field %q naming %q", e, tc.field, tc.names)
			}
		})
	}

	// Two entrypoints on every interface: the second is refused, and names the first.
	if res := post(`{"name":"first","httpsPort":8443}`); res.StatusCode != 201 {
		t.Fatalf("first entrypoint: %d", res.StatusCode)
	}
	res := post(`{"name":"second","httpsPort":8443}`)
	if res.StatusCode != 400 {
		t.Fatalf("second on the same port: %d, want 400", res.StatusCode)
	}
	if e := decodeError(t, res); e.Field == nil || *e.Field != "httpsPort" || !strings.Contains(e.Error, `"first"`) {
		t.Errorf("clash error %+v, want field httpsPort naming \"first\"", e)
	}
	// An explicit address clashes with every interface on the same port.
	if res := post(`{"name":"third","bindIp":"192.168.1.5","httpsPort":8443}`); res.StatusCode != 400 {
		t.Errorf("an address on a port that every interface has: %d, want 400", res.StatusCode)
	}

	// The same port on two different explicit addresses can coexist.
	if res := post(`{"name":"lan-a","bindIp":"192.168.1.5","httpsPort":9443}`); res.StatusCode != 201 {
		t.Fatalf("lan-a: %d", res.StatusCode)
	}
	if res := post(`{"name":"lan-b","bindIp":"192.168.1.6","httpsPort":9443}`); res.StatusCode != 201 {
		t.Errorf("same port on another address: %d, want 201", res.StatusCode)
	}

	// An entrypoint does not clash with itself when it is saved again.
	first := decodeEntrypoint(t, do(t, c, "GET", ts.URL+"/api/entrypoints/2", ""))
	if res := do(t, c, "PUT", fmt.Sprintf("%s/api/entrypoints/%d", ts.URL, first.Id), `{"name":"first","httpsPort":8443}`); res.StatusCode != 200 {
		t.Errorf("saving an entrypoint unchanged: %d, want 200", res.StatusCode)
	}
}

const redirectBody = `{"entrypointIds":[1],"domains":["old.example.com"],"redirectTarget":"https://new.example.com"}`

// A host is served on the entrypoints it names, at least one; none is assumed.
func TestHostEntrypointChoice(t *testing.T) {
	ts := newServer(t)
	c := signedIn(t, ts)
	ep := decodeEntrypoint(t, do(t, c, "POST", ts.URL+"/api/entrypoints", goodEntrypoint))

	// Only the new entrypoint, not the default one.
	body := fmt.Sprintf(`{"domains":["app.example.com"],"upstreamScheme":"http","upstreamHost":"192.168.1.20","upstreamPort":8080,"entrypointIds":[%d]}`, ep.Id)
	res := do(t, c, "POST", ts.URL+"/api/hosts", body)
	if res.StatusCode != 201 {
		t.Fatalf("create on one entrypoint: %d", res.StatusCode)
	}
	if h := decodeHost(t, res); !reflect.DeepEqual(h.EntrypointIds, []int64{ep.Id}) {
		t.Errorf("host on one entrypoint: entrypointIds %v", h.EntrypointIds)
	}
	// Both, given in any order: sorted.
	body = fmt.Sprintf(`{"domains":["both.example.com"],"upstreamScheme":"http","upstreamHost":"192.168.1.20","upstreamPort":8080,"entrypointIds":[%d,1]}`, ep.Id)
	if h := decodeHost(t, do(t, c, "POST", ts.URL+"/api/hosts", body)); !reflect.DeepEqual(h.EntrypointIds, []int64{1, ep.Id}) {
		t.Errorf("host on both: entrypointIds %v", h.EntrypointIds)
	}

	// Omitted or empty: refused, on the field.
	for _, b := range []string{
		`{"domains":["none.example.com"],"upstreamScheme":"http","upstreamHost":"192.168.1.20","upstreamPort":8080}`,
		`{"domains":["none.example.com"],"upstreamScheme":"http","upstreamHost":"192.168.1.20","upstreamPort":8080,"entrypointIds":[]}`,
	} {
		res = do(t, c, "POST", ts.URL+"/api/hosts", b)
		if res.StatusCode != 400 {
			t.Fatalf("a host on no entrypoint: %d, want 400 (%s)", res.StatusCode, b)
		}
		if e := decodeError(t, res); e.Field == nil || *e.Field != "entrypointIds" {
			t.Errorf("no entrypoint error: %+v, want field entrypointIds", e)
		}
	}

	// Unknown entrypoint.
	res = do(t, c, "POST", ts.URL+"/api/hosts", `{"domains":["bad.example.com"],"upstreamScheme":"http","upstreamHost":"192.168.1.20","upstreamPort":8080,"entrypointIds":[999]}`)
	if res.StatusCode != 400 {
		t.Fatalf("unknown entrypoint: %d, want 400", res.StatusCode)
	}
	if e := decodeError(t, res); e.Field == nil || *e.Field != "entrypointIds" {
		t.Errorf("unknown entrypoint error: %+v, want field entrypointIds", e)
	}

	// The same on a Redirection Host.
	rbody := fmt.Sprintf(`{"domains":["r.example.com"],"redirectTarget":"https://new.example.com","entrypointIds":[%d]}`, ep.Id)
	res = do(t, c, "POST", ts.URL+"/api/redirection-hosts", rbody)
	var r RedirectionHost
	json.NewDecoder(res.Body).Decode(&r)
	if res.StatusCode != 201 || !reflect.DeepEqual(r.EntrypointIds, []int64{ep.Id}) {
		t.Errorf("redirection host on one entrypoint: status %d, %+v", res.StatusCode, r)
	}
	res = do(t, c, "POST", ts.URL+"/api/redirection-hosts", `{"domains":["r1.example.com"],"redirectTarget":"https://new.example.com"}`)
	if e := decodeError(t, res); res.StatusCode != 400 || e.Field == nil || *e.Field != "entrypointIds" {
		t.Errorf("redirection host on no entrypoint: status %d, %+v", res.StatusCode, e)
	}
	res = do(t, c, "POST", ts.URL+"/api/redirection-hosts", `{"domains":["r2.example.com"],"redirectTarget":"https://new.example.com","entrypointIds":[999]}`)
	if e := decodeError(t, res); res.StatusCode != 400 || e.Field == nil || *e.Field != "entrypointIds" {
		t.Errorf("redirection host with an unknown entrypoint: status %d, %+v", res.StatusCode, e)
	}
}

// A host still on an entrypoint blocks its deletion, and the 409 names the hosts.
func TestDeleteEntrypointInUse(t *testing.T) {
	ts := newServer(t)
	c := signedIn(t, ts)
	ep := decodeEntrypoint(t, do(t, c, "POST", ts.URL+"/api/entrypoints", goodEntrypoint))
	epURL := fmt.Sprintf("%s/api/entrypoints/%d", ts.URL, ep.Id)

	onEP := fmt.Sprintf(`"entrypointIds":[%d]`, ep.Id)
	a := decodeHost(t, do(t, c, "POST", ts.URL+"/api/hosts",
		`{"domains":["app.example.com","alias.example.com"],"upstreamScheme":"http","upstreamHost":"192.168.1.20","upstreamPort":8080,`+onEP+`}`))
	do(t, c, "POST", ts.URL+"/api/hosts", `{"domains":["plain.example.com"],"upstreamScheme":"http","upstreamHost":"192.168.1.20","upstreamPort":8080,"entrypointIds":[1]}`)
	var redir RedirectionHost
	json.NewDecoder(do(t, c, "POST", ts.URL+"/api/redirection-hosts", `{"domains":["r.example.com"],"redirectTarget":"https://new.example.com",`+onEP+`}`).Body).Decode(&redir)

	res := do(t, c, "DELETE", epURL, "")
	if res.StatusCode != 409 {
		t.Fatalf("delete an entrypoint in use: %d, want 409", res.StatusCode)
	}
	var conflict struct {
		Error   string   `json:"error"`
		Domains []string `json:"domains"`
	}
	if err := json.NewDecoder(res.Body).Decode(&conflict); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(conflict.Domains, []string{"app.example.com", "r.example.com"}) || !strings.Contains(conflict.Error, "app.example.com") {
		t.Errorf("409 body: %+v, want the first domain of each host on it", conflict)
	}
	if got := do(t, c, "GET", epURL, "").StatusCode; got != 200 {
		t.Errorf("entrypoint after refused delete: %d, want 200", got)
	}

	// Moving the host to another entrypoint frees it.
	if res := do(t, c, "PUT", fmt.Sprintf("%s/api/hosts/%d", ts.URL, a.Id),
		`{"domains":["app.example.com","alias.example.com"],"upstreamScheme":"http","upstreamHost":"192.168.1.20","upstreamPort":8080,"entrypointIds":[1]}`); res.StatusCode != 200 {
		t.Fatalf("moving the host off the entrypoint: %d", res.StatusCode)
	}
	if got := do(t, c, "DELETE", epURL, "").StatusCode; got != 409 {
		t.Errorf("still used by the redirection host: %d, want 409", got)
	}
	do(t, c, "DELETE", fmt.Sprintf("%s/api/redirection-hosts/%d", ts.URL, redir.Id), "")
	if got := do(t, c, "DELETE", epURL, "").StatusCode; got != 204 {
		t.Errorf("delete once unused: %d, want 204", got)
	}
}

// The config on disk: the entrypoint in traefik.yml, and the host's router on it
// in panel.yml, which has no plain-HTTP router because the entrypoint has no
// HTTP port.
func TestEntrypointReachesTraefikFiles(t *testing.T) {
	data := filepath.Join(t.TempDir(), "data")
	ts, _ := newServerAt(t, data)
	c := signedIn(t, ts)

	ep := decodeEntrypoint(t, do(t, c, "POST", ts.URL+"/api/entrypoints",
		`{"name":"external","bindIp":"192.168.1.5","httpPort":null,"httpsPort":8443,"publicHttpsPort":443}`))
	res := do(t, c, "POST", ts.URL+"/api/acme-resolvers", goodResolver)
	r := decodeResolver(t, res)
	res = do(t, c, "POST", ts.URL+"/api/hosts", fmt.Sprintf(
		`{"domains":["app.example.com"],"upstreamScheme":"http","upstreamHost":"192.168.1.20","upstreamPort":8080,`+
			`"acmeResolverId":%d,"entrypointIds":[%d]}`, r.Id, ep.Id))
	if res.StatusCode != 201 {
		t.Fatalf("create host: %d", res.StatusCode)
	}
	h := decodeHost(t, res)

	static, err := os.ReadFile(filepath.Join(data, "traefik.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(static), fmt.Sprintf("ep-%d-websecure", ep.Id)) || !strings.Contains(string(static), "192.168.1.5:8443") {
		t.Errorf("traefik.yml lacks the entrypoint on 192.168.1.5:8443:\n%s", static)
	}

	dyn, err := os.ReadFile(filepath.Join(data, "dynamic", "panel.yml"))
	if err != nil {
		t.Fatal(err)
	}
	httpsRouter := fmt.Sprintf("host-%d-ep-%d-https:", h.Id, ep.Id)
	httpRouter := fmt.Sprintf("host-%d-ep-%d-http:", h.Id, ep.Id)
	if !strings.Contains(string(dyn), httpsRouter) || strings.Contains(string(dyn), httpRouter) {
		t.Errorf("panel.yml: want %s and no %s:\n%s", httpsRouter, httpRouter, dyn)
	}
	if strings.Contains(string(dyn), fmt.Sprintf("host-%d-ep-1-https:", h.Id)) {
		t.Errorf("a host off the default entrypoint still has a router on it:\n%s", dyn)
	}
}

// The default entrypoint is guarded like any other: refused while a host uses
// it, deleted once none does. An HTTP-challenge resolver also keeps the last
// HTTP entrypoint.
func TestDeleteDefaultEntrypoint(t *testing.T) {
	ts := newServer(t)
	c := signedIn(t, ts)
	h := decodeHost(t, do(t, c, "POST", ts.URL+"/api/hosts",
		`{"domains":["app.example.com"],"upstreamScheme":"http","upstreamHost":"192.168.1.20","upstreamPort":8080,"entrypointIds":[1]}`))

	res := do(t, c, "DELETE", ts.URL+"/api/entrypoints/1", "")
	var conflict EntrypointInUse
	json.NewDecoder(res.Body).Decode(&conflict)
	if res.StatusCode != 409 || !reflect.DeepEqual(conflict.Domains, []string{"app.example.com"}) {
		t.Fatalf("delete the default entrypoint in use: %d %+v, want 409 naming app.example.com", res.StatusCode, conflict)
	}
	do(t, c, "DELETE", fmt.Sprintf("%s/api/hosts/%d", ts.URL, h.Id), "")

	r := decodeResolver(t, do(t, c, "POST", ts.URL+"/api/acme-resolvers", goodResolver))
	res = do(t, c, "DELETE", ts.URL+"/api/entrypoints/1", "")
	json.NewDecoder(res.Body).Decode(&conflict)
	if res.StatusCode != 409 || conflict.Domains == nil || len(conflict.Domains) != 0 || !strings.Contains(conflict.Error, "HTTP challenge") {
		t.Fatalf("delete the only HTTP entrypoint an http resolver needs: %d %+v", res.StatusCode, conflict)
	}
	do(t, c, "DELETE", fmt.Sprintf("%s/api/acme-resolvers/%d", ts.URL, r.Id), "")

	if got := do(t, c, "DELETE", ts.URL+"/api/entrypoints/1", "").StatusCode; got != 204 {
		t.Errorf("delete the unused default entrypoint: %d, want 204", got)
	}
}

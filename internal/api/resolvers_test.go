package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"

	"github.com/mitto98/homelab-proxy-manager/internal/apply"
	"github.com/mitto98/homelab-proxy-manager/internal/store"
)

const goodResolver = `{"name":"Prod","email":"admin@example.com","challenge":"http"}`

func decodeResolver(t *testing.T, res *http.Response) AcmeResolver {
	t.Helper()
	var r AcmeResolver
	if err := json.NewDecoder(res.Body).Decode(&r); err != nil {
		t.Fatalf("decode resolver: %v", err)
	}
	return r
}

func restarted(t *testing.T, res *http.Response) bool {
	t.Helper()
	switch got := res.Header.Get("X-Traefik-Restarted"); got {
	case "true":
		return true
	case "false":
		return false
	default:
		t.Fatalf("%s %s: X-Traefik-Restarted = %q, want true or false", res.Request.Method, res.Request.URL.Path, got)
		return false
	}
}

func TestResolversCRUD(t *testing.T) {
	ts := newServer(t)
	c := signedIn(t, ts)

	var empty []AcmeResolver
	res := do(t, c, "GET", ts.URL+"/api/acme-resolvers", "")
	if err := json.NewDecoder(res.Body).Decode(&empty); err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("an empty list must be [] (not null), got %v (%v)", empty, err)
	}

	res = do(t, c, "POST", ts.URL+"/api/acme-resolvers", `{"name":"  Prod ","email":"admin@example.com","challenge":"tls","useStaging":true}`)
	if res.StatusCode != 201 {
		t.Fatalf("create: %d", res.StatusCode)
	}
	created := decodeResolver(t, res)
	want := AcmeResolver{Id: created.Id, Name: "Prod", Email: "admin@example.com", Challenge: "tls", UseStaging: true,
		CreatedAt: created.CreatedAt, UpdatedAt: created.UpdatedAt}
	if created.Id == 0 || !reflect.DeepEqual(created, want) {
		t.Fatalf("created resolver:\n got  %+v\n want %+v", created, want)
	}

	url := fmt.Sprintf("%s/api/acme-resolvers/%d", ts.URL, created.Id)
	if got := decodeResolver(t, do(t, c, "GET", url, "")); !reflect.DeepEqual(got, created) {
		t.Errorf("get differs from create:\n got  %+v\n want %+v", got, created)
	}

	res = do(t, c, "PUT", url, `{"name":"Prod 2","email":"other@example.com","challenge":"http"}`)
	if res.StatusCode != 200 {
		t.Fatalf("update: %d", res.StatusCode)
	}
	updated := decodeResolver(t, res)
	if updated.Name != "Prod 2" || updated.Email != "other@example.com" || updated.Challenge != "http" ||
		updated.UseStaging || updated.Id != created.Id || !updated.CreatedAt.Equal(created.CreatedAt) {
		t.Fatalf("update not applied (useStaging defaults to false): %+v", updated)
	}

	var list []AcmeResolver
	json.NewDecoder(do(t, c, "GET", ts.URL+"/api/acme-resolvers", "").Body).Decode(&list)
	if len(list) != 1 || !reflect.DeepEqual(list[0], updated) {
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
		if e := decodeError(t, res); e.Error != "resolver not found" {
			t.Errorf("404 body: %+v", e)
		}
	}
	if got := do(t, c, "PUT", url, goodResolver).StatusCode; got != 404 {
		t.Errorf("update after delete: %d, want 404", got)
	}
}

func TestResolverValidationErrors(t *testing.T) {
	ts := newServer(t)
	c := signedIn(t, ts)
	long := strings.Repeat("a", 65)
	for name, tc := range map[string]struct{ body, field string }{
		"blank name":        {`{"name":"  ","email":"a@example.com","challenge":"http"}`, "name"},
		"long name":         {`{"name":"` + long + `","email":"a@example.com","challenge":"http"}`, "name"},
		"empty email":       {`{"name":"n","email":"","challenge":"http"}`, "email"},
		"malformed email":   {`{"name":"n","email":"nobody","challenge":"http"}`, "email"},
		"display name form": {`{"name":"n","email":"Me <a@example.com>","challenge":"http"}`, "email"},
		"dns challenge":     {`{"name":"n","email":"a@example.com","challenge":"dns"}`, "challenge"},
		"unknown challenge": {`{"name":"n","email":"a@example.com","challenge":"smoke"}`, "challenge"},
		"missing challenge": {`{"name":"n","email":"a@example.com"}`, "challenge"},
	} {
		t.Run(name, func(t *testing.T) {
			for _, m := range []struct{ method, url string }{
				{"POST", ts.URL + "/api/acme-resolvers"},
				{"PUT", ts.URL + "/api/acme-resolvers/1"}, // validation comes before the lookup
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
	if got := do(t, c, "POST", ts.URL+"/api/acme-resolvers", `{"name":`).StatusCode; got != 400 {
		t.Errorf("malformed JSON: %d, want 400", got)
	}
}

func TestResolverNameConflict(t *testing.T) {
	ts := newServer(t)
	c := signedIn(t, ts)
	do(t, c, "POST", ts.URL+"/api/acme-resolvers", goodResolver)
	res := do(t, c, "POST", ts.URL+"/api/acme-resolvers", strings.Replace(goodResolver, "Prod", "PROD", 1))
	if res.StatusCode != 409 {
		t.Fatalf("duplicate name (ignoring case): %d, want 409", res.StatusCode)
	}
	if e := decodeError(t, res); e.Field == nil || *e.Field != "name" {
		t.Errorf("conflict error: %+v, want field name", e)
	}
	second := decodeResolver(t, do(t, c, "POST", ts.URL+"/api/acme-resolvers", strings.Replace(goodResolver, "Prod", "Other", 1)))
	res = do(t, c, "PUT", fmt.Sprintf("%s/api/acme-resolvers/%d", ts.URL, second.Id), goodResolver)
	if res.StatusCode != 409 {
		t.Errorf("rename onto an existing name: %d, want 409", res.StatusCode)
	}
}

// Resolvers are static config: a resolver change reports a restart, a host
// change does not, and the files on disk agree.
func TestTraefikRestartedHeader(t *testing.T) {
	data := filepath.Join(t.TempDir(), "data")
	ts, _ := newServerAt(t, data)
	c := signedIn(t, ts)

	res := do(t, c, "POST", ts.URL+"/api/acme-resolvers", goodResolver)
	if res.StatusCode != 201 || !restarted(t, res) {
		t.Fatalf("creating a resolver: status %d, X-Traefik-Restarted %q, want 201 and true", res.StatusCode, res.Header.Get("X-Traefik-Restarted"))
	}
	r := decodeResolver(t, res)
	static, err := os.ReadFile(filepath.Join(data, "traefik.yml"))
	if err != nil || !strings.Contains(string(static), fmt.Sprintf("resolver-%d:", r.Id)) {
		t.Fatalf("traefik.yml after creating a resolver: %v\n%s", err, static)
	}
	url := fmt.Sprintf("%s/api/acme-resolvers/%d", ts.URL, r.Id)

	// Host mutations never touch the static config.
	res = do(t, c, "POST", ts.URL+"/api/hosts", goodHost)
	if res.StatusCode != 201 || restarted(t, res) {
		t.Errorf("creating a host: status %d, restarted %v, want 201 and false", res.StatusCode, restarted(t, res))
	}
	h := decodeHost(t, res)
	hostURL := fmt.Sprintf("%s/api/hosts/%d", ts.URL, h.Id)
	if res = do(t, c, "PUT", hostURL, goodHost); res.StatusCode != 200 || restarted(t, res) {
		t.Errorf("updating a host: status %d, restarted %v", res.StatusCode, restarted(t, res))
	}
	if res = do(t, c, "DELETE", hostURL, ""); res.StatusCode != 204 || restarted(t, res) {
		t.Errorf("deleting a host: status %d, restarted %v", res.StatusCode, restarted(t, res))
	}

	// A rename leaves traefik.yml unchanged; the challenge does not.
	if res = do(t, c, "PUT", url, `{"name":"Renamed","email":"admin@example.com","challenge":"http"}`); res.StatusCode != 200 || restarted(t, res) {
		t.Errorf("renaming a resolver: status %d, restarted %v, want 200 and false", res.StatusCode, restarted(t, res))
	}
	if res = do(t, c, "PUT", url, `{"name":"Renamed","email":"admin@example.com","challenge":"tls"}`); res.StatusCode != 200 || !restarted(t, res) {
		t.Errorf("changing the challenge: status %d, want 200 and restarted", res.StatusCode)
	}
	// The ACME defaults are not static config.
	body := fmt.Sprintf(`{"defaultAcmeEmail":"me@example.com","defaultResolverId":%d}`, r.Id)
	if res = do(t, c, "PUT", ts.URL+"/api/settings", body); res.StatusCode != 200 || restarted(t, res) {
		t.Errorf("updating settings: status %d, restarted %v, want 200 and false", res.StatusCode, restarted(t, res))
	}
	if res = do(t, c, "DELETE", url, ""); res.StatusCode != 204 || !restarted(t, res) {
		t.Errorf("deleting the only resolver: status %d, want 204 and restarted", res.StatusCode)
	}
}

// Every response that can report a restart declares the header, so the contract
// and the UI agree; a new mutation that forgets it fails here.
func TestMutationsDeclareTraefikRestartedHeader(t *testing.T) {
	doc, err := GetSwagger()
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			if _, public := op.Extensions["x-public"]; public || method == "GET" {
				continue
			}
			n++
			ok := false
			for code, ref := range op.Responses.Map() {
				if strings.HasPrefix(code, "2") {
					ok = ref.Value.Headers["X-Traefik-Restarted"] != nil
				}
			}
			if !ok {
				t.Errorf("%s %s (%s): the success response must declare X-Traefik-Restarted", method, path, op.OperationID)
			}
		}
	}
	if n < 7 {
		t.Errorf("only %d mutations checked; the loop is not finding them", n)
	}
}

// inUseApplier makes every Apply fail as the store does when hosts still use a
// resolver. TestDeleteResolverUsedByHostIs409 covers it with real hosts; this
// one pins the handler's 409 mapping alone.
type inUseApplier struct{ calls atomic.Int32 }

func (a *inUseApplier) Apply(context.Context, func(*store.Tx) error) (apply.Result, error) {
	a.calls.Add(1)
	return apply.Result{}, &store.ResolverInUseError{Domains: []string{"a.example.com", "b.example.com"}}
}

func (a *inUseApplier) LogsDir() string { return "" }

func TestDeleteResolverInUseIs409WithDomains(t *testing.T) {
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ap := &inUseApplier{}
	h, err := New(st, ap, fstest.MapFS{"index.html": {Data: []byte("x")}})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	c := signedIn(t, ts)

	res := do(t, c, "DELETE", ts.URL+"/api/acme-resolvers/1", "")
	if res.StatusCode != 409 {
		t.Fatalf("status %d, want 409", res.StatusCode)
	}
	var body ResolverInUse
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(body.Domains, []string{"a.example.com", "b.example.com"}) ||
		!strings.Contains(body.Error, "a.example.com") {
		t.Errorf("409 body: %+v", body)
	}
}

func TestSettingsACMEDefaults(t *testing.T) {
	ts := newServer(t)
	c := signedIn(t, ts)

	var s Settings
	if err := json.NewDecoder(do(t, c, "GET", ts.URL+"/api/settings", "").Body).Decode(&s); err != nil {
		t.Fatal(err)
	}
	if s.DefaultAcmeEmail != "" || s.DefaultResolverId != nil {
		t.Fatalf("defaults: %+v", s)
	}
	raw, _ := json.Marshal(s)
	if !strings.Contains(string(raw), `"defaultResolverId":null`) {
		t.Errorf("an unset default resolver must be an explicit null, got %s", raw)
	}

	r := decodeResolver(t, do(t, c, "POST", ts.URL+"/api/acme-resolvers", goodResolver))
	body := fmt.Sprintf(`{"defaultAcmeEmail":" me@example.com ","defaultResolverId":%d}`, r.Id)
	res := do(t, c, "PUT", ts.URL+"/api/settings", body)
	if res.StatusCode != 200 {
		t.Fatalf("update: %d", res.StatusCode)
	}
	if err := json.NewDecoder(res.Body).Decode(&s); err != nil || s.DefaultAcmeEmail != "me@example.com" ||
		s.DefaultResolverId == nil || *s.DefaultResolverId != r.Id {
		t.Fatalf("stored settings: %+v (%v)", s, err)
	}
	var again Settings
	json.NewDecoder(do(t, c, "GET", ts.URL+"/api/settings", "").Body).Decode(&again)
	if !reflect.DeepEqual(again, s) {
		t.Errorf("get differs from put: %+v vs %+v", again, s)
	}

	for name, tc := range map[string]struct{ body, field string }{
		"bad email":        {`{"defaultAcmeEmail":"nope","defaultResolverId":null}`, "defaultAcmeEmail"},
		"unknown resolver": {`{"defaultAcmeEmail":"","defaultResolverId":999}`, "defaultResolverId"},
	} {
		res := do(t, c, "PUT", ts.URL+"/api/settings", tc.body)
		if res.StatusCode != 400 {
			t.Errorf("%s: status %d, want 400", name, res.StatusCode)
			continue
		}
		if e := decodeError(t, res); e.Field == nil || *e.Field != tc.field {
			t.Errorf("%s: %+v, want field %q", name, e, tc.field)
		}
	}

	// Clearing both is allowed, and deleting the default resolver clears it.
	if got := do(t, c, "PUT", ts.URL+"/api/settings", body).StatusCode; got != 200 {
		t.Fatal(got)
	}
	do(t, c, "DELETE", fmt.Sprintf("%s/api/acme-resolvers/%d", ts.URL, r.Id), "")
	json.NewDecoder(do(t, c, "GET", ts.URL+"/api/settings", "").Body).Decode(&again)
	if again.DefaultResolverId != nil {
		t.Errorf("deleting the default resolver left %v", *again.DefaultResolverId)
	}
}

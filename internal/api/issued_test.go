package api

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mitto98/homelab-proxy-manager/internal/testcert"
)

type issuedJSON struct {
	Status       string `json:"status"`
	Certificates []struct {
		Resolver     string   `json:"resolver"`
		ResolverName *string  `json:"resolverName"`
		Main         string   `json:"main"`
		Sans         []string `json:"sans"`
		NotAfter     *string  `json:"notAfter"`
	} `json:"certificates"`
}

func TestIssuedCertificates(t *testing.T) {
	data := filepath.Join(t.TempDir(), "data")
	ts, _ := newServerAt(t, data)
	c := setupAdmin(t, ts)
	get := func() (int, issuedJSON) {
		res := do(t, c, "GET", ts.URL+"/api/certificates/issued", "")
		var out issuedJSON
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, out
	}

	// No file yet: an answer, not an error, with an empty list (not null).
	code, out := get()
	if code != 200 || out.Status != "missing" || out.Certificates == nil || len(out.Certificates) != 0 {
		t.Fatalf("missing file: %d %+v", code, out)
	}

	// A resolver the Panel knows, so its key gets a name.
	res := do(t, c, "POST", ts.URL+"/api/acme-resolvers", `{"name":"Main LE","email":"a@example.com","challenge":"http"}`)
	if res.StatusCode != 201 {
		t.Fatalf("create resolver: %d", res.StatusCode)
	}
	var r struct{ Id int64 }
	json.NewDecoder(res.Body).Decode(&r)
	key := fmt.Sprintf("resolver-%d", r.Id)

	notAfter := time.Now().Add(20 * 24 * time.Hour).Truncate(time.Second)
	ca := testcert.NewCA(t, "ca")
	leaf := ca.Issue(t, testcert.Options{NotAfter: notAfter}, "app.example.com", "*.example.com")
	acme := map[string]any{
		key: map[string]any{"Certificates": []any{map[string]any{
			"domain":      map[string]any{"main": "app.example.com", "sans": []string{"*.example.com"}},
			"certificate": base64.StdEncoding.EncodeToString([]byte(leaf.CertPEM)),
			"key":         base64.StdEncoding.EncodeToString([]byte(leaf.KeyPEM)),
		}}},
		"resolver-999": map[string]any{"Certificates": []any{map[string]any{
			"domain": map[string]any{"main": "gone.example.com"}, "certificate": "garbage"}}},
	}
	raw, _ := json.Marshal(acme)
	path := filepath.Join(data, "acme.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	code, out = get()
	if code != 200 || out.Status != "ok" || len(out.Certificates) != 2 {
		t.Fatalf("with file: %d %+v", code, out)
	}
	first := out.Certificates[0]
	if first.Resolver != key || first.ResolverName == nil || *first.ResolverName != "Main LE" ||
		first.Main != "app.example.com" || len(first.Sans) != 1 || first.Sans[0] != "*.example.com" ||
		first.NotAfter == nil {
		t.Errorf("first = %+v", first)
	}
	if got, _ := time.Parse(time.RFC3339, *first.NotAfter); !got.Equal(notAfter) {
		t.Errorf("notAfter = %s, want %s", *first.NotAfter, notAfter)
	}
	// An undecodable leaf and a resolver that no longer exists: listed, unknown, unnamed.
	second := out.Certificates[1]
	if second.Main != "gone.example.com" || second.NotAfter != nil || second.ResolverName != nil {
		t.Errorf("second = %+v", second)
	}
	if after, _ := os.ReadFile(path); string(after) != string(raw) {
		t.Error("the Panel changed acme.json")
	}

	// A malformed file is still a 200.
	if err := os.WriteFile(path, []byte(`{"resolver-1": [`), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out = get()
	if code != 200 || out.Status != "unreadable" || len(out.Certificates) != 0 {
		t.Fatalf("malformed file: %d %+v", code, out)
	}
}

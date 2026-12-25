package traefik

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestWithoutIssuedCertificate(t *testing.T) {
	expiry := time.Now().Add(80 * 24 * time.Hour)
	first, second := entry(t, "a.example.com", []string{"b.example.com"}, expiry), entry(t, "c.example.com", nil, expiry)
	first["Store"], second["Store"] = "default", "default"
	account := map[string]any{"Email": "a@example.com", "PrivateKey": "c2VjcmV0", "Registration": map[string]any{"uri": "https://ca/acct/1?a&b"}}
	// resolver-2 holds the very same certificate: only the chosen one goes.
	path := writeACME(t, map[string]any{
		"resolver-1": map[string]any{"Account": account, "Certificates": []any{first, second}},
		"resolver-2": map[string]any{"Account": nil, "Certificates": []any{first}},
		"resolver-3": map[string]any{"Account": nil, "Certificates": nil},
		"resolver-4": nil,
	})
	var id string
	ids := map[string]bool{}
	_, certs := ReadIssuedCertificates(path)
	for _, c := range certs {
		ids[c.ID] = true
		if c.Resolver == "resolver-1" && c.Main == "a.example.com" {
			id = c.ID
		}
	}
	if len(ids) != 3 || id == "" {
		t.Fatalf("ids are not distinct: %+v", certs)
	}
	out, err := WithoutIssuedCertificate(path, id)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := json.Marshal(map[string]any{
		"resolver-1": map[string]any{"Account": account, "Certificates": []any{second}},
		"resolver-2": map[string]any{"Account": nil, "Certificates": []any{first}},
		"resolver-3": map[string]any{"Account": nil, "Certificates": nil},
		"resolver-4": nil,
	})
	var gotV, wantV any
	if err := json.Unmarshal(out, &gotV); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(want, &wantV); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotV, wantV) {
		t.Errorf("content = %s\nwant %s", out, want)
	}
}

func TestWithoutIssuedCertificateOddFiles(t *testing.T) {
	for name, path := range map[string]string{
		"missing": filepath.Join(t.TempDir(), "acme.json"), "empty": writeRaw(t, nil), "no resolvers": writeRaw(t, []byte("{}")),
	} {
		if out, err := WithoutIssuedCertificate(path, "x"); out != nil || !errors.Is(err, ErrNoSuchCertificate) {
			t.Errorf("%s: %q, %v, want ErrNoSuchCertificate", name, out, err)
		}
	}
	for _, raw := range []string{`{"resolver-1": {"Certifi`, `[]`, `{"resolver-1": {"Certificates": {}}}`, `{"resolver-1": {"Certificates": [1]}}`} {
		if out, err := WithoutIssuedCertificate(writeRaw(t, []byte(raw)), "x"); out != nil || err == nil || errors.Is(err, ErrNoSuchCertificate) {
			t.Errorf("%s: %q, %v, want a parse error", raw, out, err)
		}
	}
}

package traefik

import (
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/mitto98/homelab-proxy-manager/internal/testcert"
)

func TestWithoutStagingCertificates(t *testing.T) {
	expiry := time.Now().Add(80 * 24 * time.Hour)
	staging := func(main string, sans ...string) map[string]any {
		e := entry(t, main, sans, expiry)
		c := testcert.NewCA(t, "(STAGING) Pseudo Plum E5").Issue(t, testcert.Options{}, main)
		e["certificate"] = base64.StdEncoding.EncodeToString([]byte(c.CertPEM))
		e["Store"] = "default"
		return e
	}
	gone, kept, real := staging("a.example.com", "b.example.com"), staging("c.example.com"), entry(t, "a.example.com", nil, expiry)
	account := map[string]any{"Email": "a@example.com", "PrivateKey": "c2VjcmV0", "Registration": map[string]any{"uri": "https://ca/acct/1?a&b"}}
	path := writeACME(t, map[string]any{
		"resolver-1": map[string]any{"Account": account, "Certificates": []any{gone, kept, real}},
		"resolver-2": map[string]any{"Account": nil, "Certificates": nil},
		"resolver-3": nil,
	})
	out, n, err := WithoutStagingCertificates(path, func(resolver string, domains []string) bool {
		return resolver == "resolver-1" && reflect.DeepEqual(domains, []string{"a.example.com", "b.example.com"})
	})
	if err != nil || n != 1 {
		t.Fatalf("dropped %d, error %v, want 1", n, err)
	}
	// Compared as JSON values: everything but the dropped entry is untouched.
	want, _ := json.Marshal(map[string]any{
		"resolver-1": map[string]any{"Account": account, "Certificates": []any{kept, real}},
		"resolver-2": map[string]any{"Account": nil, "Certificates": nil},
		"resolver-3": nil,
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

	// A certificate of any other issuer is never offered for dropping.
	_, n, err = WithoutStagingCertificates(writeACME(t, map[string]any{"resolver-1": map[string]any{"Certificates": []any{real}}}),
		func(string, []string) bool { t.Error("asked about a production certificate"); return true })
	if n != 0 || err != nil {
		t.Errorf("production only: dropped %d, error %v", n, err)
	}
}

func TestWithoutStagingCertificatesOddFiles(t *testing.T) {
	all := func(string, []string) bool { return true }
	for name, path := range map[string]string{
		"missing": filepath.Join(t.TempDir(), "acme.json"), "empty": writeRaw(t, nil), "no resolvers": writeRaw(t, []byte("{}")),
	} {
		if out, n, err := WithoutStagingCertificates(path, all); out != nil || n != 0 || err != nil {
			t.Errorf("%s: %q, %d, %v, want nothing to do", name, out, n, err)
		}
	}
	for _, raw := range []string{`{"resolver-1": {"Certifi`, `[]`, `{"resolver-1": {"Certificates": {}}}`, `{"resolver-1": {"Certificates": [1]}}`} {
		if out, _, err := WithoutStagingCertificates(writeRaw(t, []byte(raw)), all); err == nil || out != nil {
			t.Errorf("%s: %q, %v, want an error and no content", raw, out, err)
		}
	}
}

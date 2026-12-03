package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/mitto98/homelab-proxy-manager/internal/apply"
	"github.com/mitto98/homelab-proxy-manager/internal/model"
	"github.com/mitto98/homelab-proxy-manager/internal/secrets"
	"github.com/mitto98/homelab-proxy-manager/internal/store"
	"github.com/mitto98/homelab-proxy-manager/internal/traefik"
)

const dnsToken = "VERY-SECRET-token-9f8e7d6c"

func putDNS(t *testing.T, c *http.Client, url, body string) (*http.Response, string) {
	t.Helper()
	res := do(t, c, "PUT", url+"/api/settings/dns", body)
	b, _ := io.ReadAll(res.Body)
	return res, strings.TrimSpace(string(b))
}

func getDNS(t *testing.T, c *http.Client, url string) (DnsSettings, string) {
	t.Helper()
	res := do(t, c, "GET", url+"/api/settings/dns", "")
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 {
		t.Fatalf("get dns: %d %s", res.StatusCode, b)
	}
	var d DnsSettings
	if err := json.Unmarshal(b, &d); err != nil {
		t.Fatal(err)
	}
	return d, string(b)
}

func TestDNSSettingsAreWriteOnlyAndReachTraefikEnv(t *testing.T) {
	data := filepath.Join(t.TempDir(), "data")
	ts, _ := newServerAt(t, data)
	c := signedIn(t, ts)

	d, _ := getDNS(t, c, ts.URL)
	if d.Provider != "" || len(d.Variables) != 0 || d.CredentialsUnreadable {
		t.Fatalf("initial: %+v", d)
	}

	res, body := putDNS(t, c, ts.URL, `{"provider":"cloudflare","variables":[
		{"name":"CF_DNS_API_TOKEN","value":"`+dnsToken+`"},{"name":"CF_ZONE_API_TOKEN","value":"zone-tok"}]}`)
	if res.StatusCode != 200 {
		t.Fatalf("put: %d %s", res.StatusCode, body)
	}
	if res.Header.Get("X-Traefik-Restarted") != "true" {
		t.Errorf("new credentials must restart Traefik: %v", res.Header)
	}
	if strings.Contains(body, dnsToken) || strings.Contains(body, "zone-tok") {
		t.Errorf("the PUT response returned a value: %s", body)
	}
	want := `{"credentialsUnreadable":false,"provider":"cloudflare","variables":[{"name":"CF_DNS_API_TOKEN","set":true},{"name":"CF_ZONE_API_TOKEN","set":true}]}`
	if body != want {
		t.Errorf("response\n got  %s\n want %s", body, want)
	}
	got, getBody := getDNS(t, c, ts.URL)
	if strings.Contains(getBody, dnsToken) || strings.Contains(getBody, "zone-tok") || strings.Contains(getBody, "value") {
		t.Errorf("GET returned a value: %s", getBody)
	}
	if len(got.Variables) != 2 || got.Variables[0].Name != "CF_DNS_API_TOKEN" || !got.Variables[0].Set {
		t.Errorf("GET: %+v", got)
	}

	// The decrypted values are in traefik.env, mode 0600.
	envPath := filepath.Join(data, "traefik.env")
	b, err := os.ReadFile(envPath)
	if err != nil || !strings.Contains(string(b), "CF_DNS_API_TOKEN="+dnsToken+"\n") || !strings.Contains(string(b), "CF_ZONE_API_TOKEN=zone-tok\n") {
		t.Fatalf("traefik.env: %q, %v", b, err)
	}
	if fi, _ := os.Stat(envPath); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
	// The general settings endpoint does not mention DNS at all.
	r := do(t, c, "GET", ts.URL+"/api/settings", "")
	sb, _ := io.ReadAll(r.Body)
	if strings.Contains(string(sb), "dns") || strings.Contains(string(sb), dnsToken) {
		t.Errorf("/settings: %s", sb)
	}

	// Keep one value, replace nothing: no value in the request, so the stored one stays.
	res, body = putDNS(t, c, ts.URL, `{"provider":"cloudflare","variables":[{"name":"CF_DNS_API_TOKEN"}]}`)
	if res.StatusCode != 200 || res.Header.Get("X-Traefik-Restarted") != "true" {
		t.Fatalf("keep: %d %s %v", res.StatusCode, body, res.Header)
	}
	b, _ = os.ReadFile(envPath)
	if !strings.Contains(string(b), "CF_DNS_API_TOKEN="+dnsToken+"\n") || strings.Contains(string(b), "CF_ZONE_API_TOKEN") {
		t.Errorf("kept value or removed variable wrong: %q", b)
	}
	// Saving the same thing again changes no file and restarts nothing.
	res, _ = putDNS(t, c, ts.URL, `{"provider":"cloudflare","variables":[{"name":"CF_DNS_API_TOKEN"}]}`)
	if res.StatusCode != 200 || res.Header.Get("X-Traefik-Restarted") != "false" {
		t.Errorf("no-op save: %d %v", res.StatusCode, res.Header)
	}

	// Clearing removes the variables from the file and from the response.
	res, body = putDNS(t, c, ts.URL, `{"provider":"","variables":[]}`)
	if res.StatusCode != 200 || body != `{"credentialsUnreadable":false,"provider":"","variables":[]}` {
		t.Fatalf("clear: %d %s", res.StatusCode, body)
	}
	b, _ = os.ReadFile(envPath)
	if strings.Contains(string(b), "=") {
		t.Errorf("cleared, but traefik.env has %q", b)
	}
}

func TestDNSSettingsValidation(t *testing.T) {
	data := filepath.Join(t.TempDir(), "data")
	ts, _ := newServerAt(t, data)
	c := signedIn(t, ts)
	cases := map[string]struct{ body, field string }{
		"unknown provider":   {`{"provider":"nonesuch","variables":[]}`, "provider"},
		"exec provider":      {`{"provider":"exec","variables":[{"name":"EXEC_PATH","value":"/bin/sh"}]}`, "provider"},
		"variables no prov":  {`{"provider":"","variables":[{"name":"A","value":"x"}]}`, "provider"},
		"PATH":               {`{"provider":"cloudflare","variables":[{"name":"PATH","value":"/x"}]}`, "variables"},
		"LD_PRELOAD":         {`{"provider":"cloudflare","variables":[{"name":"LD_PRELOAD","value":"/x"}]}`, "variables"},
		"TRAEFIK_X":          {`{"provider":"cloudflare","variables":[{"name":"TRAEFIK_LOG_LEVEL","value":"x"}]}`, "variables"},
		"lower case":         {`{"provider":"cloudflare","variables":[{"name":"cf_token","value":"x"}]}`, "variables"},
		"bad chars":          {`{"provider":"cloudflare","variables":[{"name":"A-B","value":"x"}]}`, "variables"},
		"newline value":      {`{"provider":"cloudflare","variables":[{"name":"A","value":"x\nPATH=/evil"}]}`, "variables"},
		"empty value":        {`{"provider":"cloudflare","variables":[{"name":"A","value":""}]}`, "variables"},
		"duplicate":          {`{"provider":"cloudflare","variables":[{"name":"A","value":"x"},{"name":"A","value":"y"}]}`, "variables"},
		"keep with no value": {`{"provider":"cloudflare","variables":[{"name":"CF_DNS_API_TOKEN"}]}`, "variables"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			res, body := putDNS(t, c, ts.URL, tc.body)
			if res.StatusCode != 400 {
				t.Fatalf("status %d: %s", res.StatusCode, body)
			}
			var e Error
			_ = json.Unmarshal([]byte(body), &e)
			if e.Field == nil || *e.Field != tc.field {
				t.Errorf("error %s, want field %q", body, tc.field)
			}
		})
	}
	// None of them stored anything or wrote a credential.
	if d, _ := getDNS(t, c, ts.URL); d.Provider != "" || len(d.Variables) != 0 {
		t.Errorf("stored after rejections: %+v", d)
	}
	if b, _ := os.ReadFile(filepath.Join(data, "traefik.env")); strings.Contains(string(b), "PATH") {
		t.Errorf("traefik.env: %q", b)
	}
	// An error never echoes a value.
	_, body := putDNS(t, c, ts.URL, `{"provider":"cloudflare","variables":[{"name":"A","value":"secret\nvalue"}]}`)
	if strings.Contains(body, "secret") {
		t.Errorf("error echoed the value: %s", body)
	}
}

func TestDNSProvidersList(t *testing.T) {
	ts := newServer(t)
	c := signedIn(t, ts)
	res := do(t, c, "GET", ts.URL+"/api/dns-providers", "")
	var out struct{ Providers []string }
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil || res.StatusCode != 200 {
		t.Fatalf("%d %v", res.StatusCode, err)
	}
	have := map[string]bool{}
	for _, p := range out.Providers {
		have[p] = true
	}
	for _, p := range []string{"cloudflare", "digitalocean", "hetzner", "route53"} {
		if !have[p] {
			t.Errorf("%s missing", p)
		}
	}
	if have["exec"] || have["manual"] {
		t.Error("exec and manual must not be offered")
	}
}

func TestDNSUnreadableCredentialsAreReportedAndCanBeReplaced(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "t.db")
	data := filepath.Join(t.TempDir(), "data")
	// Store the credentials under one key, then serve the same database under another.
	oldKey, err := secrets.New(bytes.Repeat([]byte{1}, secrets.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	s1, err := store.Open(ctx, dbPath, store.WithCipher(oldKey))
	if err != nil {
		t.Fatal(err)
	}
	if err := s1.WithTx(ctx, func(tx *store.Tx) error {
		return tx.SetDNS(ctx, model.DNSConfig{Provider: "hetzner", Env: map[string]string{"HETZNER_API_KEY": "k1"}})
	}); err != nil {
		t.Fatal(err)
	}
	s1.Close()

	st, err := store.Open(ctx, dbPath, store.WithCipher(testCipher(t)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ap, err := apply.New(st, traefik.None{}, data)
	if err != nil {
		t.Fatal(err)
	}
	h, err := New(st, ap, fstest.MapFS{"index.html": {Data: []byte("x")}})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	c := signedIn(t, ts)

	d, _ := getDNS(t, c, ts.URL)
	if !d.CredentialsUnreadable || d.Provider != "hetzner" || len(d.Variables) != 0 {
		t.Fatalf("%+v", d)
	}
	// Keeping a value that cannot be read is refused; entering it again works.
	if res, _ := putDNS(t, c, ts.URL, `{"provider":"hetzner","variables":[{"name":"HETZNER_API_KEY"}]}`); res.StatusCode != 400 {
		t.Errorf("keep of an unreadable value: %d", res.StatusCode)
	}
	if res, body := putDNS(t, c, ts.URL, `{"provider":"hetzner","variables":[{"name":"HETZNER_API_KEY","value":"k2"}]}`); res.StatusCode != 200 {
		t.Fatalf("%d %s", res.StatusCode, body)
	}
	if d, _ := getDNS(t, c, ts.URL); d.CredentialsUnreadable || len(d.Variables) != 1 {
		t.Errorf("after re-entering: %+v", d)
	}
}

package render

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
)

const testCertsDir = "/data/certs"

func withCustom(h model.Host, cid int64, force, hsts bool) model.Host {
	h.CustomCertificateID = &cid
	h.ForceHTTPS, h.HSTSEnabled = force, hsts
	return h
}

// The renderer never decrypts anything: it is handed the combined PEM. Fixed
// bytes keep the golden files, and the hashes in the file names, stable.
func fixtureCert(id int64, text string) Certificate {
	return Certificate{ID: id, Combined: []byte("-----BEGIN CERTIFICATE-----\n" + text + "\n-----END CERTIFICATE-----\n-----BEGIN PRIVATE KEY-----\n" + text + "\n-----END PRIVATE KEY-----\n")}
}

func buildCustom(hosts []model.Host, certs ...Certificate) Model {
	return Build(Input{Entrypoints: defaultEPs(), Settings: model.DefaultSettings(), Hosts: hosts, Resolvers: tlsResolvers(),
		DynamicDir: testDir, ACMEStorage: testACME, Certificates: certs, CertsDir: testCertsDir})
}

func TestDynamicCustomCertificateGolden(t *testing.T) {
	app := func(id int64) model.Host {
		return proxy(id, true, "192.168.1.10", 8080, "app.example.com", "www.example.com")
	}
	cases := []struct {
		name  string
		hosts []model.Host
		certs []Certificate
	}{
		{"custom-certificate-only", []model.Host{withCustom(app(1), 4, false, false)}, []Certificate{fixtureCert(4, "one")}},
		{"custom-force-https-hsts", []model.Host{withCustom(app(1), 4, true, true)}, []Certificate{fixtureCert(4, "one")}},
		{"custom-shared-and-mixed", []model.Host{ // deliberately unsorted
			withCustom(proxy(3, true, "10.0.0.3", 80, "c.example.com"), 9, true, false),
			withCustom(proxy(1, true, "10.0.0.1", 80, "a.example.com"), 4, false, false),
			withTLS(proxy(2, true, "10.0.0.2", 80, "b.example.com"), 1, true, false, false),
			withCustom(proxy(5, true, "10.0.0.5", 80, "e.example.com"), 4, false, false),
			proxy(6, true, "10.0.0.6", 80, "plain.example.com"),
		}, []Certificate{fixtureCert(9, "nine"), fixtureCert(4, "one"), fixtureCert(7, "unused")}},
		{"custom-disabled-host-omitted", []model.Host{
			withCustom(proxy(1, false, "10.0.0.1", 80, "off.example.com"), 4, true, true),
			withCustom(proxy(2, true, "10.0.0.2", 80, "on.example.com"), 9, false, false),
		}, []Certificate{fixtureCert(4, "one"), fixtureCert(9, "nine")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := buildCustom(tc.hosts, tc.certs...)
			if err := m.Validate(); err != nil {
				t.Fatalf("Validate: %v", err)
			}
			b, err := m.DynamicYAML()
			if err != nil {
				t.Fatal(err)
			}
			golden(t, "dynamic-"+tc.name, b)
		})
	}
}

// The golden files could be updated by mistake; these assertions cannot.
func TestCustomCertificateShapes(t *testing.T) {
	cert := fixtureCert(4, "one")
	m := buildCustom([]model.Host{withCustom(proxy(1, true, "10.0.0.1", 80, "a.example.com"), 4, true, true)}, cert)
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}

	// The HTTPS router has "tls: {}": no resolver, so Traefik picks by SNI.
	https := m.Dynamic.HTTP.Routers["host-1-ep-1-https"]
	if https.TLS == nil || https.TLS.CertResolver != "" {
		t.Fatalf("https router tls: %+v", https.TLS)
	}
	yml, _ := m.DynamicYAML()
	if !strings.Contains(string(yml), "tls: {}") || strings.Contains(string(yml), "certResolver") {
		t.Errorf("the router must render \"tls: {}\" without a resolver:\n%s", yml)
	}
	// The redirect and HSTS work as for a resolver.
	if _, ok := m.Dynamic.HTTP.Middlewares["ep-1-redirect-https"]; !ok {
		t.Error("no redirect middleware")
	}
	if _, ok := m.Dynamic.HTTP.Middlewares["host-1-hsts"]; !ok {
		t.Error("no HSTS middleware")
	}

	// One combined file serves as certFile and keyFile: <id>-<8 hex>.pem under certs/.
	if len(m.CertFiles) != 1 || m.Dynamic.TLS == nil || len(m.Dynamic.TLS.Certificates) != 1 {
		t.Fatalf("files %d, tls %+v", len(m.CertFiles), m.Dynamic.TLS)
	}
	f := m.CertFiles[0]
	if !regexp.MustCompile(`^4-[0-9a-f]{8}\.pem$`).MatchString(f.Name) {
		t.Errorf("file name %q", f.Name)
	}
	if f.Name != CertFileName(4, cert.Combined) || string(f.Content) != string(cert.Combined) {
		t.Errorf("file: %+v", f)
	}
	tc := m.Dynamic.TLS.Certificates[0]
	want := filepath.Join(testCertsDir, f.Name)
	if tc.CertFile != want || tc.KeyFile != want {
		t.Errorf("tls entry %+v, want both %q", tc, want)
	}
	// The rendered YAML holds paths, never key material.
	if strings.Contains(string(yml), "PRIVATE KEY") || strings.Contains(string(yml), "BEGIN") {
		t.Errorf("panel.yml contains PEM text:\n%s", yml)
	}
}

// The name changes with the content, which is what makes Traefik reload.
func TestCertFileNameFollowsContent(t *testing.T) {
	a, b := CertFileName(4, []byte("one")), CertFileName(4, []byte("two"))
	if a == b {
		t.Error("different content, same file name: Traefik would not reload a replaced certificate")
	}
	if a != CertFileName(4, []byte("one")) {
		t.Error("the name is not deterministic")
	}
	if CertFileName(5, []byte("one")) == a {
		t.Error("two certificates with the same content share a file")
	}
	y1, _ := buildCustom([]model.Host{withCustom(proxy(1, true, "10.0.0.1", 80, "a.example.com"), 4, false, false)}, fixtureCert(4, "one")).DynamicYAML()
	y2, _ := buildCustom([]model.Host{withCustom(proxy(1, true, "10.0.0.1", 80, "a.example.com"), 4, false, false)}, fixtureCert(4, "two")).DynamicYAML()
	if string(y1) == string(y2) {
		t.Error("replacing a certificate must change the text of panel.yml")
	}
}

// Nothing changes for installations without custom certificates.
func TestNoCustomCertificatesMeansNoTLSSection(t *testing.T) {
	m := buildCustom([]model.Host{withTLS(proxy(1, true, "10.0.0.1", 80, "a.example.com"), 1, true, false, false)}, fixtureCert(4, "unused"))
	y, _ := m.DynamicYAML()
	if strings.Contains(string(y), "certificates:") || m.Dynamic.TLS != nil || len(m.CertFiles) != 0 {
		t.Errorf("an unused certificate was rendered:\n%s", y)
	}
	empty, _ := buildCustom(nil).DynamicYAML()
	if string(empty) != "{}\n" {
		t.Errorf("no hosts: %q", empty)
	}
}

func TestCustomCertificateValidation(t *testing.T) {
	host := withCustom(proxy(1, true, "10.0.0.1", 80, "a.example.com"), 4, false, false)

	// A host naming a certificate the input does not hold must not render.
	if err := buildCustom([]model.Host{host}).Validate(); err == nil || !strings.Contains(err.Error(), "custom certificate 4") {
		t.Errorf("missing certificate: %v", err)
	}
	// An unreadable key (empty content) is left out; the host still renders with
	// "tls: {}", served Traefik's default certificate, and the Panel keeps working.
	m := buildCustom([]model.Host{host}, Certificate{ID: 4})
	if err := m.Validate(); err != nil {
		t.Errorf("unreadable key: %v", err)
	}
	if m.Dynamic.TLS != nil || len(m.CertFiles) != 0 {
		t.Errorf("an unreadable certificate was rendered: %+v", m.Dynamic.TLS)
	}
	// Paths must be absolute: Traefik resolves them against its own cwd.
	rel := Build(Input{Entrypoints: defaultEPs(), Settings: model.DefaultSettings(), Hosts: []model.Host{host}, DynamicDir: testDir,
		Certificates: []Certificate{fixtureCert(4, "one")}, CertsDir: "certs"})
	if err := rel.Validate(); err == nil || !strings.Contains(err.Error(), "absolute") {
		t.Errorf("relative certs dir: %v", err)
	}
	// A router with no resolver and no certificate is only valid as "tls: {}".
	if err := buildCustom([]model.Host{host}, fixtureCert(4, "one")).Validate(); err != nil {
		t.Errorf("valid model: %v", err)
	}
}

func TestCustomCertificatesNeverChangeStaticConfig(t *testing.T) {
	with, _ := buildCustom([]model.Host{withCustom(proxy(1, true, "10.0.0.1", 80, "a.example.com"), 4, true, true)}, fixtureCert(4, "one")).StaticYAML()
	without, _ := buildCustom(nil).StaticYAML()
	if string(with) != string(without) {
		t.Errorf("a custom certificate changed traefik.yml, which would restart Traefik:\n%s\n---\n%s", with, without)
	}
}

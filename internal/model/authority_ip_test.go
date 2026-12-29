package model

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"slices"
	"testing"
	"time"
)

// Tests of docs/specs/ip-certificates.md, subtask A.

const (
	ipInvalidSuffix   = " is not valid: use a host name, a wildcard such as *.example.com, or an IP address such as 192.168.1.10"
	ipNotDeviceSuffix = " is not the address of a device"
	ipTwiceSuffix     = " is listed twice"
	ipEmptyMessage    = "at least one domain or IP address is required"
	ipTooManyMessage  = "at most 50 domains and IP addresses"
)

func wantDomainsError(t *testing.T, err error, message string) {
	t.Helper()
	ve, ok := err.(*ValidationError)
	if !ok || ve.Field != "domains" {
		t.Errorf("got %v, want a ValidationError on domains", err)
		return
	}
	if ve.Message != message {
		t.Errorf("message:\n got  %s\n want %s", ve.Message, message)
	}
}

// mixedEntries returns n distinct entries, cycling through a name, a wildcard,
// an IPv4 and an IPv6 address.
func mixedEntries(n int) []string {
	out := make([]string, n)
	for i := range out {
		switch i % 4 {
		case 0:
			out[i] = fmt.Sprintf("h%d.lan", i)
		case 1:
			out[i] = fmt.Sprintf("*.w%d.lan", i)
		case 2:
			out[i] = fmt.Sprintf("10.0.1.%d", i)
		default:
			out[i] = fmt.Sprintf("2001:db8::%x", i)
		}
	}
	return out
}

func TestIPNormalizeAccepts(t *testing.T) {
	cases := []struct {
		name     string
		in, want []string
	}{
		{"IPv4", []string{"10.0.0.12"}, []string{"10.0.0.12"}},
		{"IPv6", []string{"2001:db8::1"}, []string{"2001:db8::1"}},
		{"loopback", []string{"127.0.0.1", "::1"}, []string{"127.0.0.1", "::1"}},
		{"surrounding space", []string{" 10.0.0.12 "}, []string{"10.0.0.12"}},
		{"IPv6 compressed and lower-case", []string{"2001:DB8:0::1"}, []string{"2001:db8::1"}},
		{"IPv6 expanded", []string{"2001:0db8:0000:0000:0000:0000:0000:0001"}, []string{"2001:db8::1"}},
		{"IPv4-mapped", []string{"::ffff:10.0.0.12"}, []string{"10.0.0.12"}},
		{"IPv4-mapped in hex, upper-case", []string{"::FFFF:A00:C"}, []string{"10.0.0.12"}},
		{
			"mixed keeps the order",
			[]string{"10.0.0.12", "Nas.Home.lan", "2001:DB8::1", "*.apps.home.lan", "192.168.1.10"},
			[]string{"10.0.0.12", "nas.home.lan", "2001:db8::1", "*.apps.home.lan", "192.168.1.10"},
		},
		{"50 in total", mixedEntries(50), mixedEntries(50)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := NormalizeIssueDomains(c.in)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, c.want) {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestIPNormalizeRefusesInvalid(t *testing.T) {
	for _, v := range []string{
		"10.0.0.0/24", "2001:db8::/32", "10.0.0.12/32",
		"10.0.0.12:443", "[2001:db8::1]", "[2001:db8::1]:443", "[10.0.0.12]",
		"*.0.0.12", "*.10.0.0.12", "*.2001:db8::1",
		"fe80::1%eth0",
		"10.0.0.256", "010.0.0.1", "10.0.0", "2001:db8:::1", "1::2::3",
	} {
		t.Run(v, func(t *testing.T) {
			// A valid entry in front: the whole list is refused.
			got, err := NormalizeIssueDomains([]string{"nas.lan", v})
			wantDomainsError(t, err, fmt.Sprintf("%q", v)+ipInvalidSuffix)
			if got != nil {
				t.Errorf("returned %q with the refusal", got)
			}
		})
	}
}

func TestIPNormalizeRefusesUnspecified(t *testing.T) {
	for _, v := range []string{"0.0.0.0", "::"} {
		t.Run(v, func(t *testing.T) {
			_, err := NormalizeIssueDomains([]string{"nas.lan", v})
			wantDomainsError(t, err, fmt.Sprintf("%q", v)+ipNotDeviceSuffix)
		})
	}
	// The spec does not say which spelling the message quotes for the mapped form.
	t.Run("::ffff:0.0.0.0", func(t *testing.T) {
		_, err := NormalizeIssueDomains([]string{"::ffff:0.0.0.0"})
		ve, ok := err.(*ValidationError)
		if !ok || ve.Field != "domains" {
			t.Fatalf("got %v, want a ValidationError on domains", err)
		}
		if ve.Message != `"0.0.0.0"`+ipNotDeviceSuffix && ve.Message != `"::ffff:0.0.0.0"`+ipNotDeviceSuffix {
			t.Fatalf("message: %s", ve.Message)
		}
	})
}

func TestIPNormalizeRefusesAddressTwice(t *testing.T) {
	cases := []struct {
		name  string
		in    []string
		value string
	}{
		{"IPv4", []string{"10.0.0.12", "10.0.0.12"}, "10.0.0.12"},
		{"IPv6 spellings", []string{"2001:db8::1", "2001:DB8:0::1"}, "2001:db8::1"},
		{"mapped after IPv4", []string{"10.0.0.12", "::ffff:10.0.0.12"}, "10.0.0.12"},
		{"mapped before IPv4", []string{"::ffff:10.0.0.12", "nas.lan", "10.0.0.12"}, "10.0.0.12"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := NormalizeIssueDomains(c.in)
			wantDomainsError(t, err, fmt.Sprintf("%q", c.value)+ipTwiceSuffix)
		})
	}
}

func TestIPNormalizeCount(t *testing.T) {
	t.Run("nil list", func(t *testing.T) {
		_, err := NormalizeIssueDomains(nil)
		wantDomainsError(t, err, ipEmptyMessage)
	})
	t.Run("empty list", func(t *testing.T) {
		_, err := NormalizeIssueDomains([]string{})
		wantDomainsError(t, err, ipEmptyMessage)
	})
	t.Run("51 in total", func(t *testing.T) {
		_, err := NormalizeIssueDomains(mixedEntries(51))
		wantDomainsError(t, err, ipTooManyMessage)
	})
}

func TestIPIssueCertificate(t *testing.T) {
	a, err := GenerateAuthority("Home CA", 10, authNow)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(decodeCert(t, a.CertificatePEM))

	cases := []struct {
		name                         string
		in, domains, dns, ips        []string
		verifies, doesNotVerifyNames []string
	}{
		{
			name:               "mixed",
			in:                 []string{"10.0.0.12", "Nas.Home.lan", "2001:DB8:0::1", "*.apps.home.lan", "::ffff:192.168.1.10"},
			domains:            []string{"10.0.0.12", "nas.home.lan", "2001:db8::1", "*.apps.home.lan", "192.168.1.10"},
			dns:                []string{"nas.home.lan", "*.apps.home.lan"},
			ips:                []string{"10.0.0.12", "2001:db8::1", "192.168.1.10"},
			verifies:           []string{"10.0.0.12", "nas.home.lan", "2001:db8::1", "git.apps.home.lan", "192.168.1.10"},
			doesNotVerifyNames: []string{"10.0.0.13", "2001:db8::2", "other.home.lan"},
		},
		{
			name:               "only addresses",
			in:                 []string{"192.168.1.10", "fd00::5"},
			domains:            []string{"192.168.1.10", "fd00::5"},
			ips:                []string{"192.168.1.10", "fd00::5"},
			verifies:           []string{"192.168.1.10", "fd00::5"},
			doesNotVerifyNames: []string{"192.168.1.11", "fd00::6", "nas.home.lan"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p, err := IssueCertificate(a.CertificatePEM, a.KeyPEM, c.in, 90, authNow)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(p.Domains, c.domains) {
				t.Errorf("domains: got %q, want %q", p.Domains, c.domains)
			}
			leaf := decodeCert(t, p.CertificatePEM)
			if !slices.Equal(leaf.DNSNames, c.dns) {
				t.Errorf("DNS SANs: got %q, want %q", leaf.DNSNames, c.dns)
			}
			var ips []string
			for _, ip := range leaf.IPAddresses {
				ips = append(ips, ip.String())
			}
			if !slices.Equal(ips, c.ips) {
				t.Errorf("IP SANs: got %q, want %q", ips, c.ips)
			}
			opts := x509.VerifyOptions{Roots: pool, CurrentTime: authNow.Add(time.Hour)}
			for _, h := range c.verifies {
				opts.DNSName = h
				if _, err := leaf.Verify(opts); err != nil {
					t.Errorf("does not verify for %s: %v", h, err)
				}
				if err := leaf.VerifyHostname(h); err != nil {
					t.Errorf("VerifyHostname %s: %v", h, err)
				}
			}
			for _, h := range c.doesNotVerifyNames {
				if leaf.VerifyHostname(h) == nil {
					t.Errorf("verifies for %s, which it does not list", h)
				}
			}

			// Reissuing issues the stored list again.
			again, err := IssueCertificate(a.CertificatePEM, a.KeyPEM, p.Domains, 90, authNow)
			if err != nil {
				t.Fatalf("reissue: %v", err)
			}
			if !slices.Equal(again.Domains, c.domains) {
				t.Errorf("reissued domains: got %q, want %q", again.Domains, c.domains)
			}
		})
	}
}

func TestIPIssueCertificateRefusals(t *testing.T) {
	a, err := GenerateAuthority("A", 5, authNow)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name    string
		in      []string
		message string
	}{
		{"network", []string{"10.0.0.0/24"}, `"10.0.0.0/24"` + ipInvalidSuffix},
		{"unspecified", []string{"0.0.0.0"}, `"0.0.0.0"` + ipNotDeviceSuffix},
		{"twice", []string{"2001:db8::1", "2001:DB8::1"}, `"2001:db8::1"` + ipTwiceSuffix},
		{"empty", nil, ipEmptyMessage},
		{"too many", mixedEntries(51), ipTooManyMessage},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p, err := IssueCertificate(a.CertificatePEM, a.KeyPEM, c.in, 30, authNow)
			wantDomainsError(t, err, c.message)
			if p.CertificatePEM != "" || p.KeyPEM != nil {
				t.Error("a certificate was returned with the refusal")
			}
		})
	}
}

// uploadPair makes a self-signed certificate and key as an admin would upload.
func uploadPair(t *testing.T, dns []string, ips []net.IP) (string, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "device"},
		DNSNames:     dns,
		IPAddresses:  ips,
		NotBefore:    authNow.Add(-time.Hour),
		NotAfter:     authNow.AddDate(1, 0, 0),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))
}

// Uploads do not change.
func TestIPUploadUnchanged(t *testing.T) {
	ips := []net.IP{net.ParseIP("10.0.0.12"), net.ParseIP("2001:db8::1")}

	t.Run("only IP SANs is refused", func(t *testing.T) {
		cert, key := uploadPair(t, nil, ips)
		_, err := ParseCertificate(cert, key, authNow)
		ve, ok := err.(*ValidationError)
		if !ok || ve.Field != "certificatePem" {
			t.Fatalf("got %v, want a ValidationError on certificatePem", err)
		}
	})
	t.Run("mixed shows only the DNS names", func(t *testing.T) {
		cert, key := uploadPair(t, []string{"nas.lan"}, ips)
		p, err := ParseCertificate(cert, key, authNow)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(p.Domains, []string{"nas.lan"}) {
			t.Fatalf("domains: %q", p.Domains)
		}
	})
}

// An address covers no domain of a host.
func TestIPAddressCoversNoDomain(t *testing.T) {
	names := []string{"10.0.0.12", "2001:db8::1"}
	for _, d := range []string{"nas.lan", "*.lan", "a.0.0.12"} {
		if CertificateCovers(names, d) {
			t.Errorf("%q covered by %q", d, names)
		}
	}
}

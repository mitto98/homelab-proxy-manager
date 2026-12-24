package traefik

import (
	"bytes"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"sort"
	"time"
)

// This file and acme_delete.go are the only code that knows the shape of acme.json. The format is
// Traefik's internal storage and not a public contract (docs/research/
// pebble-acme-ci.md section 5), so everything here is best effort: a surprise in
// the file degrades to "unknown" and must never fail anything else. The Panel
// writes the file only to delete a certificate (acme_delete.go).

// ACMEStatus says whether acme.json could be read at all.
type ACMEStatus string

const (
	// ACMEOK: the file was read and parsed (it may hold no certificates; Traefik
	// creates it empty at start and fills it as certificates are issued).
	ACMEOK ACMEStatus = "ok"
	// ACMEMissing: there is no file, normally because no resolver has run yet.
	ACMEMissing ACMEStatus = "missing"
	// ACMEUnreadable: the file exists but cannot be read or is not the JSON
	// shape described above.
	ACMEUnreadable ACMEStatus = "unreadable"
)

// maxACMEFile bounds what is read. A real file holds a few kilobytes per
// certificate; this only stops a runaway or replaced file from filling memory.
const maxACMEFile = 32 << 20

// IssuedCertificate is one certificate Traefik obtained.
type IssuedCertificate struct {
	// ID identifies this very certificate: a renewed one has another ID.
	ID string
	// Resolver is the key under which Traefik stored it ("resolver-<id>" for
	// resolvers the Panel generated).
	Resolver string
	Main     string
	SANs     []string
	// NotAfter is the leaf's expiry; nil when the certificate could not be
	// decoded, which the UI shows as "unknown".
	NotAfter *time.Time
}

// acmeFile is the part of acme.json the Panel reads. The private key and the
// account are deliberately not declared, so they are never even decoded.
type acmeFile map[string]*struct {
	Certificates []acmeCertificate `json:"Certificates"`
}

type acmeCertificate struct {
	Domain struct {
		Main string   `json:"main"`
		SANs []string `json:"sans"`
	} `json:"domain"`
	Certificate string `json:"certificate"`
}

// id is a hash because the file has no identifier of its own, and an index
// would name another certificate once Traefik adds or replaces one.
func (c acmeCertificate) id(resolver string) string {
	h := sha256.New()
	fmt.Fprintf(h, "%q %q %q %q", resolver, c.Domain.Main, c.Domain.SANs, c.Certificate)
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// ReadIssuedCertificates parses the acme.json at path. It never returns an
// error: a missing or malformed file is reported through the status, with no
// certificates. Certificates whose leaf cannot be decoded are still listed, with
// a nil NotAfter. The result is ordered by expiry, soonest first, unknown last.
func ReadIssuedCertificates(path string) (ACMEStatus, []IssuedCertificate) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return ACMEMissing, nil
	}
	if err != nil {
		return ACMEUnreadable, nil
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxACMEFile+1))
	if err != nil || len(raw) > maxACMEFile {
		return ACMEUnreadable, nil
	}
	return parseACME(raw)
}

func parseACME(raw []byte) (ACMEStatus, []IssuedCertificate) {
	// An empty file is what Traefik creates before the first issuance.
	if len(bytes.TrimSpace(raw)) == 0 {
		return ACMEOK, nil
	}
	var file acmeFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return ACMEUnreadable, nil
	}
	var out []IssuedCertificate
	for resolver, r := range file {
		if r == nil {
			continue
		}
		for _, c := range r.Certificates {
			out = append(out, IssuedCertificate{
				ID:       c.id(resolver),
				Resolver: resolver,
				Main:     c.Domain.Main,
				SANs:     append([]string{}, c.Domain.SANs...),
				NotAfter: leafNotAfter(c.Certificate),
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		switch {
		case a.NotAfter != nil && b.NotAfter != nil && !a.NotAfter.Equal(*b.NotAfter):
			return a.NotAfter.Before(*b.NotAfter)
		case (a.NotAfter == nil) != (b.NotAfter == nil):
			return a.NotAfter != nil // unknown expiry last
		case a.Resolver != b.Resolver:
			return a.Resolver < b.Resolver
		}
		return a.Main < b.Main
	})
	return ACMEOK, out
}

// leafNotAfter decodes a base64 PEM bundle (leaf first) and returns the leaf's
// expiry, or nil if any step fails.
func leafNotAfter(b64 string) *time.Time {
	bundle, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil
	}
	block, _ := pem.Decode(bundle)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil
	}
	t := cert.NotAfter.UTC()
	return &t
}

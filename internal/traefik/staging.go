package traefik

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

// stagingIssuerPrefix starts the common name of every issuer in Let's Encrypt's
// staging hierarchy (https://letsencrypt.org/docs/staging-environment/).
const stagingIssuerPrefix = "(STAGING) "

// WithoutStagingCertificates returns the content of the acme.json at path
// without the Let's Encrypt staging certificates for which drop returns true,
// and how many it left out. drop gets the resolver's key and the certificate's
// domains. When nothing is dropped, which includes a missing or empty file, the
// content is nil and the caller must not write anything.
//
// Everything else in the file, accounts and keys included, is carried over as
// raw JSON, never interpreted. A file that does not have the expected shape is
// an error: Traefik may be in the middle of writing it.
func WithoutStagingCertificates(path string, drop func(resolver string, domains []string) bool) ([]byte, int, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, 0, nil
	}
	var file map[string]map[string]json.RawMessage
	if err := json.Unmarshal(raw, &file); err != nil {
		return nil, 0, fmt.Errorf("parse %s: %w", path, err)
	}
	dropped := 0
	for resolver, data := range file {
		var certs []json.RawMessage
		if len(data["Certificates"]) == 0 {
			continue
		}
		if err := json.Unmarshal(data["Certificates"], &certs); err != nil {
			return nil, 0, fmt.Errorf("parse %s: certificates of %s: %w", path, resolver, err)
		}
		kept := make([]json.RawMessage, 0, len(certs))
		for _, c := range certs {
			var entry acmeCertificate
			if err := json.Unmarshal(c, &entry); err != nil {
				return nil, 0, fmt.Errorf("parse %s: certificate of %s: %w", path, resolver, err)
			}
			leaf := parseLeaf(entry.Certificate)
			domains := append([]string{entry.Domain.Main}, entry.Domain.SANs...)
			if leaf != nil && strings.HasPrefix(leaf.Issuer.CommonName, stagingIssuerPrefix) && drop(resolver, domains) {
				dropped++
				continue
			}
			kept = append(kept, c)
		}
		if len(kept) == len(certs) {
			continue
		}
		if data["Certificates"], err = json.Marshal(kept); err != nil {
			return nil, 0, err
		}
	}
	if dropped == 0 {
		return nil, 0, nil
	}
	out, err := json.MarshalIndent(file, "", "  ")
	return out, dropped, err
}

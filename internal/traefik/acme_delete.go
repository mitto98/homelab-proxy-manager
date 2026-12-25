package traefik

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// ErrNoSuchCertificate reports that acme.json holds no certificate with the id.
var ErrNoSuchCertificate = errors.New("no such issued certificate")

// WithoutIssuedCertificate returns the content of the acme.json at path without
// the certificate that has this [IssuedCertificate.ID], or [ErrNoSuchCertificate].
//
// Everything else in the file, accounts and keys included, is carried over as
// raw JSON, never interpreted. A file that does not have the expected shape is
// an error: Traefik may be in the middle of writing it.
func WithoutIssuedCertificate(path, id string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && len(raw) == 0) {
		return nil, ErrNoSuchCertificate
	}
	if err != nil {
		return nil, err
	}
	var file map[string]map[string]json.RawMessage
	if err := json.Unmarshal(raw, &file); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	for resolver, data := range file {
		if len(data["Certificates"]) == 0 {
			continue
		}
		var certs []json.RawMessage
		if err := json.Unmarshal(data["Certificates"], &certs); err != nil {
			return nil, fmt.Errorf("parse %s: certificates of %s: %w", path, resolver, err)
		}
		for i, c := range certs {
			var entry acmeCertificate
			if err := json.Unmarshal(c, &entry); err != nil {
				return nil, fmt.Errorf("parse %s: certificate of %s: %w", path, resolver, err)
			}
			if entry.id(resolver) != id {
				continue
			}
			if data["Certificates"], err = json.Marshal(append(certs[:i], certs[i+1:]...)); err != nil {
				return nil, err
			}
			return json.MarshalIndent(file, "", "  ")
		}
	}
	return nil, ErrNoSuchCertificate
}

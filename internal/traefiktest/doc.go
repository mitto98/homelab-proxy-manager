// Package traefiktest runs a real, pinned Traefik for integration tests.
//
// A test calls [Start], writes dynamic config with [Traefik.WriteDynamic], waits
// with [Traefik.WaitForRouter] and sends requests with [Traefik.Get]:
//
//	tr := traefiktest.Start(t)
//	tr.WriteDynamic("app", yaml)
//	tr.WaitForRouter("app@file", 20*time.Second)
//	status, body, err := tr.Get("app.test", "/")
//
// # The binary
//
// [Version] and the sha256 of the linux amd64 and arm64 release tarballs are pinned
// in pin.go. The tarball is downloaded from the official GitHub release, checked
// against the committed hash (a mismatch is an error, nothing is installed), and
// only the "traefik" file is extracted into a cache, by default
// os.UserCacheDir()/homelab-proxy-manager/traefik/<version>/linux_<arch>/, or
// $HPM_TRAEFIK_CACHE/<version>/linux_<arch>/. A lock file and an atomic rename keep
// parallel test packages from corrupting it; a cached binary is reused while it
// still matches the hash recorded at install time. Linux only.
//
// When the binary cannot be obtained, tests that need it skip with the reason.
// With HPM_REQUIRE_TRAEFIK=1 (CI sets it) they fail instead, so a download problem
// cannot hide as a skip.
//
// # Findings on Traefik 3.7.19
//
// These were checked against the live binary by the tests in this package (and
// agree with docs/research/traefik-api-status.md). They are the facts the apply
// pipeline and the status endpoint rely on.
//
// Resource names (c). The API lists a resource from the file provider as
// "<name>@file", in its "name" field and in references. A router defined as "app"
// in a dynamic file is "app@file", and its JSON has "provider":"file". Traefik also
// lists its own "@internal" routers (api, ping, acme-http, noop); filter on the
// "@file" suffix. [Traefik.WaitForRouter] takes the full name.
//
// Dashboard off (b). With api.dashboard: false and api.insecure: true the JSON API
// still serves /api/version, /api/http/routers, /api/http/services, /api/entrypoints
// and /api/rawdata. Only the dashboard (/dashboard/) disappears and answers 404.
//
// Invalid dynamic file (a). If a file in the watched directory is not valid YAML,
// Traefik logs "Error occurred during watcher callback ... collecting file configs:
// <path>: yaml: ..." at ERR level and keeps serving the previous configuration:
// routers stay enabled in the API and requests keep being routed. Nothing in the
// API reveals the problem, only the log does. But the provider rebuilds the whole
// directory on every event and aborts at the first bad file, so while the bad file
// is present, valid changes to other files are not applied either (a new router
// stays absent and its host answers 404). Once the bad file is removed or fixed,
// the next reload applies everything, including the changes made meanwhile.
// Consequence: the apply pipeline must validate before writing, and must never
// leave a half-valid file in the directory; one bad file freezes all hosts.
//
// Empty dynamic file. A file with no configuration must be empty or "{}" (a
// comment-only file also loads). "http: {}" and "http:\n  routers: {}" are
// rejected with "http cannot be a standalone element", which is an invalid file
// and freezes everything as above. The Panel's renderer emits "{}" when no host
// is enabled (internal/render).
//
// Custom certificates (spike 4.2; certs_test.go, certs_files_test.go and
// certs_behaviour_test.go, with [Traefik.ServedChain] and [Traefik.WaitForChain]
// doing a TLS handshake with SNI and returning the served chain).
//
// Inline or path. tls.certificates[].certFile and keyFile are a FileOrContent
// (pkg/tls/certificate.go:76-80, v3.7.19): FileOrContent.Read (lines 142-154)
// reads the value as a file if os.Stat succeeds and otherwise takes the string
// itself as the PEM. The file provider calls Read for every entry on each rebuild
// (pkg/provider/file/file.go, flattenCertificates, lines 482-503, called at line
// 265) and hands the contents to the TLS manager. The reference docs at that tag
// (docs/content/reference/routing-configuration/http/tls/tls-certificates.md)
// show only path examples and say nothing about inline content; the Go type is
// the source of truth. Verified live: both forms are served by SNI, for an EC
// key, an RSA key and a chain (leaf then intermediate in one PEM, all of it
// presented). Inline YAML that worked, with a literal block scalar:
//
//	tls:
//	  certificates:
//	    - certFile: |
//	        -----BEGIN CERTIFICATE-----
//	        ...
//	        -----END CERTIFICATE-----
//	      keyFile: |
//	        -----BEGIN PRIVATE KEY-----
//	        ...
//	        -----END PRIVATE KEY-----
//
// File YAML that worked: certFile: "/path/1.pem" and keyFile: "/path/1.key", or
// both naming ONE file holding the certificates and then the key (X509KeyPair
// finds each block by type). Files were mode 0600 under a 0700 directory.
//
// Routing. A router with "tls: {}" on websecure and no certResolver is served the
// uploaded certificate whose names cover its host (exact, or "*.x" for one label:
// not "x" itself nor "a.b.x"). A host with a tls router but no covering
// certificate, and an SNI no router matches, get Traefik's default certificate,
// CN "TRAEFIK DEFAULT CERT". An uploaded certificate is never served for a name it
// does not cover.
//
// Replacement and reload. Traefik reads certificate files only while rebuilding
// the whole configuration, and only the file provider's directory watch triggers
// a rebuild (file.go:58-90 adds the directory and its top-level files; a rebuild
// runs on any event, file.go:191-206).
//   - Inline: writing panel.yml (atomic rename) serves the new leaf after the 2 s
//     throttle, also when the key type changes.
//   - Path, file OUTSIDE the watched directory: replacing it, atomically or in
//     place, with the YAML unchanged does NOT reload (6 s observed, old serial
//     kept). The next write of the dynamic file does, even with identical bytes.
//     The Panel's writeIfChanged skips identical content, so a certificate file
//     replaced under the same path would never be picked up: put a content hash
//     in the file name so panel.yml's text changes.
//   - Path, file INSIDE the watched directory (dynamic/c1.pem; the provider
//     ignores the extension but sees the directory event): an atomic rename and
//     an in-place write both reload and end up serving the new certificate. An
//     in-place write is several events (truncate, write); a rebuild between
//     them can read a half-written or mismatching pair, so a transient failure is
//     possible. That also makes such files "stray files" for the slice 6.1 warning.
//   - Path, file in a SUBDIRECTORY of the watched directory: not watched (the
//     provider skips directories); behaves like outside.
//   - Deleting a certificate file that the YAML no longer names is invisible.
//
// Invalid certificates. The file is valid YAML, so the configuration IS applied
// (a new router in the same file appears), unlike an invalid YAML file, which
// freezes everything. The TLS manager rebuilds its store from scratch on each
// rebuild and skips an entry it cannot parse (pkg/tls/tlsmanager.go:139): the
// previous certificate for that name is NOT kept and the name falls to the default
// certificate, while valid certificates in the same file keep working. Cases
// checked: not PEM, certificate with another certificate's key ("tls: private key
// does not match public key"), and a path that does not exist (treated as content,
// "failed to find any PEM data"). The only signal is one ERR log line "Unable to
// parse certificate <first and last 16 characters of the value>" followed by an
// error= line. The API shows all routers enabled and no errors, and
// /api/overview counts only the valid certificates. Consequence: the Panel must
// check that a certificate and key parse and match before it stores or renders
// them. The API (rawdata) never contains inline key material.
//
// Mode 0600. These tests run as one user (root in the sandbox), so they prove that
// 0600 files are readable by the Traefik process of the same user, not that a
// different user is refused. Nothing surprising otherwise: Traefik does not check
// or change the mode, and logs only an excerpt of a value it cannot parse.
//
// Other details the helpers encode:
//   - The API is loopback-only only because the "traefik" entry point is declared
//     as 127.0.0.1:<port>. Without that block Traefik invents ":8080" on every
//     interface.
//   - /api/http/routers returns 100 entries by default and drops the rest. The
//     helper asks for per_page=1000 and follows X-Next-Page, which holds the next
//     page number and wraps to 1 on the last page.
//   - The file provider loads only .yml, .yaml and .toml files, so temp files use a
//     ".tmp" suffix and are renamed into place.
//   - File changes apply after the provider's 2 s throttle, so tests poll.
package traefiktest

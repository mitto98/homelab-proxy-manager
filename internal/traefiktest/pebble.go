package traefiktest

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// RequirePebbleEnv makes tests fail instead of skip when Pebble cannot be
// obtained. The CI job that runs the ACME tests sets it.
const RequirePebbleEnv = "HPM_REQUIRE_PEBBLE"

// pebbleCacheEnv overrides the directory Pebble's files are cached in.
const pebbleCacheEnv = "HPM_PEBBLE_CACHE"

// pebbleFiles are the verified files of one Pebble install.
type pebbleFiles struct {
	pebble, challtestsrv string
	config               []byte // the release's pebble-config.json
	minica, cert, key    string // paths
}

var (
	pebbleMu    sync.Mutex
	pebbleDone  bool
	pebbleFound pebbleFiles
	pebbleErr   error
)

// pebbleInstall returns the pinned, hash-verified Pebble files, downloading them
// on first use. As for Traefik, the outcome is remembered for the process.
func pebbleInstall() (pebbleFiles, error) {
	pebbleMu.Lock()
	defer pebbleMu.Unlock()
	if !pebbleDone {
		pebbleDone = true
		pebbleFound, pebbleErr = locatePebble()
	}
	return pebbleFound, pebbleErr
}

func locatePebble() (pebbleFiles, error) {
	var f pebbleFiles
	if runtime.GOOS != "linux" {
		return f, fmt.Errorf("%w (running on %s/%s)", ErrUnsupported, runtime.GOOS, runtime.GOARCH)
	}
	arch := runtime.GOARCH
	if _, ok := pebbleTarballSHA256["pebble"][arch]; !ok {
		return f, fmt.Errorf("%w (running on %s/%s)", ErrUnsupported, runtime.GOOS, runtime.GOARCH)
	}
	base := os.Getenv(pebbleCacheEnv)
	if base == "" {
		cache, err := os.UserCacheDir()
		if err != nil {
			return f, fmt.Errorf("find cache directory (set %s): %w", pebbleCacheEnv, err)
		}
		base = filepath.Join(cache, "homelab-proxy-manager", "pebble")
	}
	dir := filepath.Join(base, PebbleVersion, "linux_"+arch)
	ctx, cancel := context.WithTimeout(context.Background(), downloadTimeout)
	defer cancel()

	install := func(app string) (string, error) {
		return installer{
			url:     pebbleTarballURL(app, arch),
			wantSHA: pebbleTarballSHA256[app][arch],
			dir:     dir,
			client:  http.DefaultClient, // honours HTTPS_PROXY
			name:    app,
			member:  pebbleTarMember(app, arch),
		}.ensure(ctx)
	}
	var err error
	if f.pebble, err = install("pebble"); err != nil {
		return f, err
	}
	if f.challtestsrv, err = install("pebble-challtestsrv"); err != nil {
		return f, err
	}

	srcDir := filepath.Join(dir, "src")
	for _, s := range []struct {
		src  pebbleSource
		into *string
	}{{pebbleMinicaSource, &f.minica}, {pebbleCertSource, &f.cert}, {pebbleKeySource, &f.key}} {
		if *s.into, err = ensurePinnedFile(ctx, srcDir, s.src, http.DefaultClient); err != nil {
			return f, err
		}
	}
	cfg, err := ensurePinnedFile(ctx, srcDir, pebbleConfigSource, http.DefaultClient)
	if err != nil {
		return f, err
	}
	if f.config, err = os.ReadFile(cfg); err != nil {
		return f, err
	}
	return f, nil
}

// ensurePinnedFile returns dir/<file> after checking it against the pinned hash,
// downloading it first when it is missing or differs. A hash mismatch of the
// download is an error and installs nothing.
func ensurePinnedFile(ctx context.Context, dir string, s pebbleSource, client *http.Client) (string, error) {
	dest := filepath.Join(dir, s.file)
	if got, err := hashFile(dest); err == nil && got == s.sha256 {
		return dest, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	unlock, err := lockFile(filepath.Join(dir, ".lock"))
	if err != nil {
		return "", fmt.Errorf("lock cache: %w", err)
	}
	defer unlock()
	if got, err := hashFile(dest); err == nil && got == s.sha256 {
		return dest, nil // another process installed it while we waited
	}
	tmp, err := installer{url: s.url(), wantSHA: s.sha256, dir: dir, client: client}.download(ctx)
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp)
	if err := os.Rename(tmp, dest); err != nil {
		return "", err
	}
	return dest, nil
}

// pebbleConfig derives the config of one run from the release's own
// test/config/pebble-config.json: only addresses, paths and the validation ports
// change. Validation sleeps stay off through PEBBLE_VA_NOSLEEP; retryAfter is
// shortened because the shipped 3 and 5 seconds make every issuance slow. The
// "shortlived" profile is removed: an order that names no profile (Traefik's does
// not) gets a RANDOM one from Pebble, which would make a certificate's lifetime
// 6 or 90 days by chance.
func pebbleConfig(base []byte, f pebbleFiles, acmePort, mgmtPort, httpPort, tlsPort int) ([]byte, error) {
	var doc map[string]map[string]any
	if err := json.Unmarshal(base, &doc); err != nil {
		return nil, fmt.Errorf("parse pebble-config.json: %w", err)
	}
	p := doc["pebble"]
	if p == nil {
		return nil, errors.New("pebble-config.json has no \"pebble\" object")
	}
	p["listenAddress"] = net.JoinHostPort("127.0.0.1", strconv.Itoa(acmePort))
	p["managementListenAddress"] = net.JoinHostPort("127.0.0.1", strconv.Itoa(mgmtPort))
	p["certificate"] = f.cert
	p["privateKey"] = f.key
	p["httpPort"] = httpPort
	p["tlsPort"] = tlsPort
	p["retryAfter"] = map[string]any{"authz": 1, "order": 1}
	if profiles, ok := p["profiles"].(map[string]any); ok {
		delete(profiles, "shortlived")
	}
	return json.MarshalIndent(doc, "", "  ")
}

// Pebble is a running Pebble ACME test server with a DNS mock that resolves
// every name to 127.0.0.1, so test domains need no /etc/hosts entry.
type Pebble struct {
	// ACMEURL is the directory URL for a resolver's caServer. Its host is
	// "localhost" because that is a SAN of Pebble's own certificate.
	ACMEURL string
	// CACertFile is the minica root that signed Pebble's ACME endpoint
	// certificate, for a resolver's caCertificates. It is NOT the root that
	// signs issued certificates; see [Pebble.Roots].
	CACertFile string
	// HTTPPort and TLSPort are where Pebble dials for HTTP-01 and TLS-ALPN-01.
	HTTPPort, TLSPort int
	// DNSAddr is the address of the DNS mock.
	DNSAddr string
	// DNSMgmtAddr is the DNS mock's management API (set-txt, clear-txt), where a
	// DNS-01 test publishes its challenge records; see [Pebble.StartTXTRelay].
	DNSMgmtAddr string

	acmeAddr, mgmtAddr string // loopback host:port of the two APIs
	outPeb             *syncBuffer
	outDNS             *syncBuffer
	client             *http.Client // trusts the minica root
}

// StartPebble starts pebble-challtestsrv (DNS only) and Pebble on loopback
// ports. Pebble validates HTTP-01 on httpPort and TLS-ALPN-01 on tlsPort, so the
// caller's Traefik must listen there ([WithPorts]). Both processes are killed when
// the test ends. If Pebble cannot be obtained the test is skipped, or failed when
// HPM_REQUIRE_PEBBLE=1.
func StartPebble(t testing.TB, httpPort, tlsPort int) *Pebble {
	t.Helper()
	f, err := pebbleInstall()
	if err != nil {
		if os.Getenv(RequirePebbleEnv) == "1" {
			t.Fatalf("pebble unavailable (%s=1): %v", RequirePebbleEnv, err)
		}
		t.Skipf("pebble unavailable, skipping (set %s=1 to fail instead): %v", RequirePebbleEnv, err)
	}
	for attempt := 1; ; attempt++ {
		p, err := startPebbleOnce(t, f, httpPort, tlsPort)
		if err == nil {
			return p
		}
		if attempt == startAttempts || !strings.Contains(err.Error(), "address already in use") {
			t.Fatal(err)
		}
		t.Logf("pebble start attempt %d lost a port race, retrying: %v", attempt, err)
	}
}

func startPebbleOnce(t testing.TB, f pebbleFiles, httpPort, tlsPort int) (*Pebble, error) {
	t.Helper()
	ports := freePorts(t, 4)
	acmePort, mgmtPort, dnsPort, dnsMgmtPort := ports[0], ports[1], ports[2], ports[3]
	loop := func(p int) string { return net.JoinHostPort("127.0.0.1", strconv.Itoa(p)) }

	cfg, err := pebbleConfig(f.config, f, acmePort, mgmtPort, httpPort, tlsPort)
	if err != nil {
		return nil, err
	}
	cfgPath := filepath.Join(t.TempDir(), "pebble.json")
	if err := os.WriteFile(cfgPath, cfg, 0o600); err != nil {
		return nil, err
	}

	p := &Pebble{
		ACMEURL:     "https://" + net.JoinHostPort("localhost", strconv.Itoa(acmePort)) + "/dir",
		CACertFile:  f.minica,
		HTTPPort:    httpPort,
		TLSPort:     tlsPort,
		DNSAddr:     loop(dnsPort),
		DNSMgmtAddr: loop(dnsMgmtPort),
		acmeAddr:    loop(acmePort),
		mgmtAddr:    loop(mgmtPort),
		outPeb:      &syncBuffer{},
		outDNS:      &syncBuffer{},
	}
	pool := x509.NewCertPool()
	pem, err := os.ReadFile(f.minica)
	if err != nil {
		return nil, err
	}
	pool.AppendCertsFromPEM(pem)
	p.client = &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
		DisableKeepAlives: true,
		TLSClientConfig:   &tls.Config{RootCAs: pool, ServerName: "localhost", MinVersion: tls.VersionTLS12},
	}}

	// DNS only: the three challenge responders are off because Traefik answers
	// the challenges, on ports the mock would otherwise take (5001, 5002);
	// -defaultIPv6 "" stops AAAA answers pointing at ::1.
	dns := startProcess(t, "challtestsrv", p.outDNS, f.challtestsrv, nil,
		"-http01", "", "-https01", "", "-tlsalpn01", "", "-doh", "",
		"-dnsserver", loop(dnsPort), "-management", loop(dnsMgmtPort),
		"-defaultIPv4", "127.0.0.1", "-defaultIPv6", "")
	// PEBBLE_VA_NOSLEEP skips Pebble's random delay before each validation; the
	// other two make nonce rejection and authorization reuse deterministic.
	peb := startProcess(t, "pebble", p.outPeb, f.pebble,
		[]string{"PEBBLE_VA_NOSLEEP=1", "PEBBLE_WFE_NONCEREJECT=0", "PEBBLE_AUTHZREUSE=0"},
		"-config", cfgPath, "-dnsserver", loop(dnsPort))

	fail := func(err error) (*Pebble, error) {
		dns.stop()
		peb.stop()
		return nil, fmt.Errorf("%v\nchalltestsrv output:\n%s\npebble output:\n%s", err, p.outDNS, p.outPeb)
	}
	deadline := time.Now().Add(startTimeout)
	for _, wait := range []struct {
		name string
		proc *process
		up   func() error
	}{
		{"challtestsrv", dns, func() error { return dial(loop(dnsMgmtPort)) }},
		{"pebble", peb, func() error { _, err := p.get(p.acmeAddr, "/dir"); return err }},
	} {
		if err := waitUntil(deadline, wait.proc, wait.up); err != nil {
			return fail(fmt.Errorf("%s did not become ready: %v", wait.name, err))
		}
	}
	t.Cleanup(func() {
		if t.Failed() || testing.Verbose() {
			t.Logf("pebble output:\n%s\nchalltestsrv output:\n%s", p.outPeb, p.outDNS)
		}
	})
	return p, nil
}

// Output returns what Pebble has logged so far.
func (p *Pebble) Output() string { return p.outPeb.String() }

// get fetches a path of one of Pebble's APIs (both served with the same
// certificate). It dials the loopback address; the client's ServerName keeps the
// certificate check on "localhost".
func (p *Pebble) get(addr, path string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, "https://"+addr+path, nil)
	if err != nil {
		return nil, err
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: status %d", path, resp.StatusCode)
	}
	return b, nil
}

// Roots returns the root Pebble signs issued certificates under. It is created
// again at every Pebble start, so it is read from the management API, never
// stored. A test uses it to verify that a served chain really leads to Pebble.
func (p *Pebble) Roots(t testing.TB) *x509.CertPool {
	t.Helper()
	b, err := p.get(p.mgmtAddr, "/roots/0")
	if err != nil {
		t.Fatalf("read Pebble's root: %v", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(b) {
		t.Fatalf("Pebble's /roots/0 is not a PEM certificate: %q", b)
	}
	return pool
}

func dial(addr string) error {
	c, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		return err
	}
	return c.Close()
}

// process is a child process owned by one test.
type process struct {
	cmd  *exec.Cmd
	done chan struct{}
	err  error
}

// startProcess starts bin with args and extra environment variables on top of
// the test's own, copying its output into out. It is killed when the test ends.
func startProcess(t testing.TB, label string, out *syncBuffer, bin string, env []string, args ...string) *process {
	t.Helper()
	p := &process{cmd: exec.Command(bin, args...), done: make(chan struct{})}
	p.cmd.Env = append(os.Environ(), env...)
	p.cmd.Stdout, p.cmd.Stderr = out, out
	if err := p.cmd.Start(); err != nil {
		t.Fatalf("start %s: %v", label, err)
	}
	go func() {
		p.err = p.cmd.Wait()
		close(p.done)
	}()
	t.Cleanup(p.stop)
	return p
}

// stop kills the process and waits for it; it is safe to call twice.
func (p *process) stop() {
	_ = p.cmd.Process.Kill()
	<-p.done
}

// waitUntil polls up until it succeeds, the deadline passes or proc exits.
func waitUntil(deadline time.Time, proc *process, up func() error) error {
	var last error
	for {
		select {
		case <-proc.done:
			return fmt.Errorf("process exited: %v", proc.err)
		default:
		}
		if last = up(); last == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out: %w", last)
		}
		time.Sleep(pollInterval)
	}
}

package probe

import (
	"context"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
)

func host(id int64, enabled bool, addr string, port int) model.Host {
	return model.Host{ID: id, Kind: model.KindProxy, Enabled: enabled, UpstreamScheme: "http", UpstreamHost: addr, UpstreamPort: port}
}

type hostList struct {
	mu    sync.Mutex
	hosts []model.Host
}

func (l *hostList) set(h ...model.Host) { l.mu.Lock(); l.hosts = h; l.mu.Unlock() }
func (l *hostList) list(context.Context) ([]model.Host, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]model.Host(nil), l.hosts...), nil
}

// listenerPort opens a local listener that accepts and drops connections.
func listenerPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

// closedPort returns a port nothing listens on (bound, then released).
func closedPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	return p
}

// runCycle runs one probe cycle synchronously.
func runCycle(t *testing.T, p *Prober) {
	t.Helper()
	p.cycle(context.Background())
}

func TestOpenAndRefusedPorts(t *testing.T) {
	open, closed := listenerPort(t), closedPort(t)
	hl := &hostList{}
	hl.set(host(1, true, "127.0.0.1", open), host(2, true, "127.0.0.1", closed))
	p := New(hl.list)
	runCycle(t, p)

	if h := p.Health(host(1, true, "127.0.0.1", open)); h == nil || !h.Reachable {
		t.Errorf("open port = %+v, want reachable", h)
	}
	h := p.Health(host(2, true, "127.0.0.1", closed))
	if h == nil || h.Reachable {
		t.Fatalf("closed port = %+v, want unreachable", h)
	}
	// The message names the problem and carries the dial error.
	if !strings.HasPrefix(h.Message, "upstream not reachable: ") || !strings.Contains(h.Message, "refused") {
		t.Errorf("message = %q", h.Message)
	}
}

// A dial that never completes ends at the timeout with a timeout error, and the
// context given to the dialer carries that deadline.
func TestTimeout(t *testing.T) {
	var deadline atomic.Bool
	dial := func(ctx context.Context, _, _ string) (net.Conn, error) {
		if _, ok := ctx.Deadline(); ok {
			deadline.Store(true)
		}
		<-ctx.Done()
		return nil, &net.OpError{Op: "dial", Err: context.DeadlineExceeded}
	}
	hl := &hostList{}
	hl.set(host(1, true, "10.255.255.1", 80))
	p := New(hl.list, WithDialer(dial), WithTimeout(50*time.Millisecond))
	start := time.Now()
	runCycle(t, p)

	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("cycle took %v", d)
	}
	h := p.Health(host(1, true, "10.255.255.1", 80))
	if h == nil || h.Reachable || !strings.Contains(h.Message, "upstream not reachable") {
		t.Errorf("got %+v", h)
	}
	if !deadline.Load() {
		t.Error("the dialer's context had no deadline")
	}
}

func TestDefaults(t *testing.T) {
	p := New(nil)
	if p.interval != 30*time.Second || p.timeout != 2*time.Second || p.parallel != 10 {
		t.Errorf("defaults = %v %v %d", p.interval, p.timeout, p.parallel)
	}
}

func TestConcurrencyLimit(t *testing.T) {
	var cur, peak atomic.Int32
	dial := func(ctx context.Context, _, _ string) (net.Conn, error) {
		n := cur.Add(1)
		for {
			m := peak.Load()
			if n <= m || peak.CompareAndSwap(m, n) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		cur.Add(-1)
		return nil, net.ErrClosed
	}
	hl := &hostList{}
	var hosts []model.Host
	for i := range 40 {
		hosts = append(hosts, host(int64(i+1), true, "10.0.0.1", 1000+i))
	}
	hl.set(hosts...)
	p := New(hl.list, WithDialer(dial)) // default parallelism: 10
	runCycle(t, p)

	if got := peak.Load(); got != 10 {
		t.Errorf("peak concurrency = %d, want exactly 10 (the limit, reached)", got)
	}
}

func TestSharedUpstreamIsProbedOnce(t *testing.T) {
	var calls atomic.Int32
	dial := func(context.Context, string, string) (net.Conn, error) { calls.Add(1); return nil, net.ErrClosed }
	hl := &hostList{}
	hl.set(host(1, true, "10.0.0.1", 80), host(2, true, "10.0.0.1", 80))
	p := New(hl.list, WithDialer(dial))
	runCycle(t, p)
	if calls.Load() != 1 {
		t.Errorf("dials = %d, want 1", calls.Load())
	}
}

func TestDisabledHostsAreNotProbed(t *testing.T) {
	var calls atomic.Int32
	dial := func(context.Context, string, string) (net.Conn, error) { calls.Add(1); return nil, net.ErrClosed }
	hl := &hostList{}
	off := host(1, false, "10.0.0.1", 80)
	hl.set(off)
	p := New(hl.list, WithDialer(dial))
	runCycle(t, p)
	if calls.Load() != 0 || p.Health(off) != nil {
		t.Errorf("a disabled host was probed (%d dials)", calls.Load())
	}
}

// A Redirection Host has no upstream: dialing ":0" would report it unreachable.
func TestRedirectionHostsAreNotProbed(t *testing.T) {
	var calls atomic.Int32
	dial := func(context.Context, string, string) (net.Conn, error) { calls.Add(1); return nil, net.ErrClosed }
	hl := &hostList{}
	r := model.Host{ID: 1, Kind: model.KindRedirect, Enabled: true, Domains: []string{"old.example"}, RedirectTarget: "https://new.example"}
	hl.set(r)
	p := New(hl.list, WithDialer(dial))
	runCycle(t, p)
	if calls.Load() != 0 || p.Health(r) != nil {
		t.Errorf("a Redirection Host was probed (%d dials)", calls.Load())
	}
}

// Health reads the cache; it must never dial.
func TestHealthNeverDials(t *testing.T) {
	var calls atomic.Int32
	dial := func(context.Context, string, string) (net.Conn, error) { calls.Add(1); return nil, net.ErrClosed }
	hl := &hostList{}
	h := host(1, true, "10.0.0.1", 80)
	hl.set(h)
	p := New(hl.list, WithDialer(dial))
	if p.Health(h) != nil {
		t.Error("before any cycle the host must read as not probed")
	}
	p.Refresh()
	if calls.Load() != 0 {
		t.Errorf("Health/Refresh dialed %d times", calls.Load())
	}
}

// The set follows the host list: a changed upstream is not judged by the old
// result, and entries of removed or disabled hosts are dropped.
func TestProbeSetFollowsHosts(t *testing.T) {
	open, closed := listenerPort(t), closedPort(t)
	hl := &hostList{}
	h := host(1, true, "127.0.0.1", closed)
	hl.set(h)
	p := New(hl.list)
	runCycle(t, p)
	if got := p.Health(h); got == nil || got.Reachable {
		t.Fatalf("got %+v", got)
	}

	moved := host(1, true, "127.0.0.1", open) // changed upstream, same host id
	if p.Health(moved) != nil {
		t.Error("a changed upstream must not inherit the old result")
	}
	hl.set(moved)
	runCycle(t, p)
	if got := p.Health(moved); got == nil || !got.Reachable {
		t.Errorf("after change: %+v", got)
	}
	p.mu.RLock()
	n := len(p.results)
	p.mu.RUnlock()
	if n != 1 {
		t.Errorf("cache has %d entries, want 1 (old upstream pruned)", n)
	}

	moved.Enabled = false
	hl.set(moved)
	runCycle(t, p)
	p.mu.RLock()
	n = len(p.results)
	p.mu.RUnlock()
	if n != 0 || p.Health(moved) != nil {
		t.Errorf("disabled host left %d entries", n)
	}
	hl.set()
	runCycle(t, p)
}

func TestRefreshRunsACycleAndRunStopsCleanly(t *testing.T) {
	open := listenerPort(t)
	hl := &hostList{}
	p := New(hl.list, WithInterval(time.Hour)) // only Refresh can trigger the second cycle
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { p.Run(ctx); close(done) }()

	h := host(1, true, "127.0.0.1", open)
	hl.set(h) // created after the first (empty) cycle
	p.Refresh()
	deadline := time.Now().Add(5 * time.Second)
	for p.Health(h) == nil {
		if time.Now().After(deadline) {
			t.Fatal("Refresh did not trigger a cycle")
		}
		time.Sleep(5 * time.Millisecond)
	}

	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
}

// Cancelling while dials are in flight returns promptly, waits for the dials
// (none outlive Run) and stores no verdict for the interrupted ones.
func TestShutdownInterruptsDials(t *testing.T) {
	var inflight atomic.Int32
	started := make(chan struct{}, 1)
	dial := func(ctx context.Context, _, _ string) (net.Conn, error) {
		inflight.Add(1)
		defer inflight.Add(-1)
		select {
		case started <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	hl := &hostList{}
	h := host(1, true, "10.255.255.1", 80)
	hl.set(h)
	p := New(hl.list, WithDialer(dial), WithTimeout(time.Hour))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { p.Run(ctx); close(done) }()
	<-started
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return")
	}
	if inflight.Load() != 0 {
		t.Error("a dial outlived Run")
	}
	if p.Health(h) != nil {
		t.Error("a cancelled probe must not be cached as a failure")
	}
}

func TestAddressBracketsIPv6(t *testing.T) {
	if got := Address(host(1, true, "::1", 8080)); got != "[::1]:8080" {
		t.Errorf("got %q", got)
	}
}

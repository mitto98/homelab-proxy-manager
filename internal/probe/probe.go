// Package probe checks that each enabled Proxy Host's upstream accepts TCP
// connections (docs/architecture.md section 7.7).
//
// Why the Panel does this itself: Traefik's API reports a dead upstream as
// healthy (router enabled, server UP) unless a healthCheck is configured, and
// the Panel deliberately configures none, because that changes traffic
// behaviour and needs an HTTP path. So a background loop dials every upstream
// and caches the result; the status endpoints read the cache and never dial.
//
// The probe is a bare TCP connect: no HTTP request, and no TLS handshake even
// for https upstreams, so a self-signed certificate or a skip-verify setting
// does not matter and nothing reaches the upstream application.
package probe

import (
	"context"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
	"github.com/mitto98/homelab-proxy-manager/internal/traefik"
)

// Defaults from the slice's acceptance criteria.
const (
	DefaultInterval    = 30 * time.Second
	DefaultTimeout     = 2 * time.Second
	DefaultParallelism = 10
)

// HostLister returns the hosts to consider. It is read at the start of every
// cycle, so the probe set follows the database without being told about each
// change (Refresh only makes it follow sooner).
type HostLister func(ctx context.Context) ([]model.Host, error)

// DialFunc opens a TCP connection; tests replace it. net.Dialer.DialContext fits.
type DialFunc func(ctx context.Context, network, address string) (net.Conn, error)

// Prober owns the cache and the loop.
type Prober struct {
	list     HostLister
	dial     DialFunc
	interval time.Duration
	timeout  time.Duration
	parallel int
	onError  func(error)

	mu sync.RWMutex
	// results is keyed by dial address ("host:port"), not by host id: hosts that
	// share an upstream are probed once, and a host whose upstream changes
	// simply looks up another key, so a stale result can never be applied to it.
	results map[string]traefik.UpstreamHealth

	kick chan struct{}
}

// Option customises a Prober.
type Option func(*Prober)

// WithDialer replaces how connections are opened.
func WithDialer(d DialFunc) Option { return func(p *Prober) { p.dial = d } }

// WithInterval sets the pause between cycles.
func WithInterval(d time.Duration) Option { return func(p *Prober) { p.interval = d } }

// WithTimeout sets the connect timeout of one probe.
func WithTimeout(d time.Duration) Option { return func(p *Prober) { p.timeout = d } }

// WithParallelism sets the most probes in flight at once.
func WithParallelism(n int) Option {
	return func(p *Prober) {
		if n > 0 {
			p.parallel = n
		}
	}
}

// WithErrorHandler receives errors from listing hosts (the loop carries on).
func WithErrorHandler(f func(error)) Option { return func(p *Prober) { p.onError = f } }

// New builds a Prober. Call Run to start it.
func New(list HostLister, opts ...Option) *Prober {
	p := &Prober{
		list:     list,
		interval: DefaultInterval,
		timeout:  DefaultTimeout,
		parallel: DefaultParallelism,
		onError:  func(error) {},
		results:  map[string]traefik.UpstreamHealth{},
		kick:     make(chan struct{}, 1),
	}
	p.dial = (&net.Dialer{}).DialContext
	for _, o := range opts {
		o(p)
	}
	return p
}

// Address is the host:port the probe dials for h.
func Address(h model.Host) string {
	return net.JoinHostPort(h.UpstreamHost, strconv.Itoa(h.UpstreamPort))
}

// Health returns the cached result for h's upstream, or nil when it was not
// probed (host disabled, or no cycle has reached it yet), which the status
// model reads as "no information". It never dials and never blocks on a probe.
func (p *Prober) Health(h model.Host) *traefik.UpstreamHealth {
	if p == nil || !h.Enabled || h.Kind != model.KindProxy {
		return nil
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	r, ok := p.results[Address(h)]
	if !ok {
		return nil
	}
	return &r
}

// Refresh asks the loop to run a cycle now instead of at the next tick. It never
// blocks; calls made while a cycle is pending coalesce into one. Handlers call
// it after a host is created, changed or deleted.
func (p *Prober) Refresh() {
	if p == nil {
		return
	}
	select {
	case p.kick <- struct{}{}:
	default:
	}
}

// Run probes until ctx is done and returns only after every probe it started
// has finished (probes are cut short by ctx), so shutdown is clean.
func (p *Prober) Run(ctx context.Context) {
	t := time.NewTicker(p.interval)
	defer t.Stop()
	for {
		p.cycle(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-p.kick:
		}
	}
}

// cycle probes the distinct upstreams of the enabled hosts, at most p.parallel
// at once, storing each result as soon as it is known.
func (p *Prober) cycle(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	hosts, err := p.list(ctx)
	if err != nil {
		if ctx.Err() == nil {
			p.onError(err)
		}
		return
	}
	var targets []string
	want := map[string]bool{}
	for _, h := range hosts {
		// A Redirection Host has no upstream to dial.
		if !h.Enabled || h.Kind != model.KindProxy {
			continue
		}
		if a := Address(h); !want[a] {
			want[a] = true
			targets = append(targets, a)
		}
	}
	// Forget upstreams no enabled host uses any more (deleted, disabled or
	// pointed elsewhere), so the cache cannot grow without bound.
	p.mu.Lock()
	for a := range p.results {
		if !want[a] {
			delete(p.results, a)
		}
	}
	p.mu.Unlock()

	sem := make(chan struct{}, p.parallel)
	var wg sync.WaitGroup
	for _, a := range targets {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			wg.Wait()
			return
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			res, ok := p.probeOne(ctx, a)
			if !ok {
				return // cut short by shutdown: not a verdict about the upstream
			}
			p.mu.Lock()
			p.results[a] = res
			p.mu.Unlock()
		}()
	}
	wg.Wait()
}

func (p *Prober) probeOne(ctx context.Context, addr string) (traefik.UpstreamHealth, bool) {
	dctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	conn, err := p.dial(dctx, "tcp", addr)
	if err != nil {
		if ctx.Err() != nil {
			return traefik.UpstreamHealth{}, false
		}
		// The dial error is the useful part ("connection refused", "i/o timeout").
		return traefik.UpstreamHealth{Message: traefik.MsgUpstreamUnreachable + ": " + err.Error()}, true
	}
	conn.Close()
	return traefik.UpstreamHealth{Reachable: true}, true
}

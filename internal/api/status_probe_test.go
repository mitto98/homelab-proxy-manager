package api

import (
	"context"
	"net"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mitto98/homelab-proxy-manager/internal/probe"
	"github.com/mitto98/homelab-proxy-manager/internal/store"
	"github.com/mitto98/homelab-proxy-manager/internal/traefik"
)

// The status endpoints read the probe's cache and never dial: here no loop runs
// at all, so any dial would come from the request path.
func TestStatusEndpointNeverDials(t *testing.T) {
	var dials atomic.Int32
	var prober *probe.Prober
	e := newStatusEnv(t, func(st *store.Store) Option {
		prober = probe.New(st.ListHosts, probe.WithDialer(func(context.Context, string, string) (net.Conn, error) {
			dials.Add(1)
			return nil, net.ErrClosed
		}))
		return WithUpstreamProbe(prober)
	})
	h := e.createHost(t, "a.test", true)
	e.fake.set(func(f *fakeTraefik) { f.routers = []traefik.Router{routerNamed(h.Id, "http", "enabled")} })

	for range 3 {
		if got := e.hostStatus(t, h.Id); got.State != Active {
			t.Fatalf("not probed yet: %+v", got)
		}
		res := do(t, e.client, "GET", e.ts.URL+"/api/hosts/status", "")
		if res.StatusCode != 200 {
			t.Fatalf("bulk: %d", res.StatusCode)
		}
	}
	if dials.Load() != 0 {
		t.Fatalf("the status endpoints dialed %d times", dials.Load())
	}
}

// End to end: the loop probes, a dead upstream turns an active host into a
// warning with the dial error, and creating or changing a host refreshes the
// probe set without waiting for the 30 s tick.
func TestDeadUpstreamWarnsAndHostChangesRefreshProbes(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadPort := ln.Addr().(*net.TCPAddr).Port
	ln.Close() // nothing listens here any more

	var prober *probe.Prober
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	e := newStatusEnv(t, func(st *store.Store) Option {
		prober = probe.New(st.ListHosts, probe.WithInterval(time.Hour))
		return WithUpstreamProbe(prober)
	})
	go func() { prober.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })

	body := `{"entrypointIds":[1],"domains":["dead.test"],"upstreamScheme":"http","upstreamHost":"127.0.0.1","upstreamPort":` + strconv.Itoa(deadPort) + `}`
	res := do(t, e.client, "POST", e.ts.URL+"/api/hosts", body)
	if res.StatusCode != 201 {
		t.Fatalf("create: %d", res.StatusCode)
	}
	h := decodeHost(t, res)
	e.fake.set(func(f *fakeTraefik) { f.routers = []traefik.Router{routerNamed(h.Id, "http", "enabled")} })

	deadline := time.Now().Add(5 * time.Second)
	for {
		got := e.hostStatus(t, h.Id)
		if got.State == Warning {
			if !strings.HasPrefix(got.Message, "upstream not reachable: ") || !strings.Contains(got.Message, "refused") {
				t.Fatalf("message = %q", got.Message)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("still %+v; the create did not refresh the probes", got)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

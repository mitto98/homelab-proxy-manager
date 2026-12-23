package apply

import (
	"path/filepath"
	"slices"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
	"github.com/mitto98/homelab-proxy-manager/internal/render"
	"github.com/mitto98/homelab-proxy-manager/internal/traefik"
)

// staleStaging returns the test for a staging certificate in acme.json that
// stands in the way of a real one.
//
// Traefik asks for a certificate only when none it has loaded, from any
// resolver, covers the domain. So after a host moves from a staging to a
// production resolver, or its resolver's staging flag is cleared, the staging
// certificate would be served, and even renewed, for ever.
//
// A certificate is stale when one of its names overlaps a domain of an enabled
// host that has another source for its certificate. A name that an enabled host
// still gets from a staging resolver does not count: Traefik would only issue it
// again, and every apply would then drop it and restart Traefik.
func staleStaging(hosts []model.Host, resolvers []model.Resolver) func(resolver string, names []string) bool {
	staging := map[int64]bool{}
	configured := map[string]bool{}
	for _, r := range resolvers {
		staging[r.ID] = r.UseStaging
		configured[render.ResolverName(r.ID)] = true
	}
	stagingDomains := map[string]bool{}
	var realDomains []string
	for _, h := range hosts {
		switch {
		case !h.Enabled || !h.HasCertificate():
		case h.ACMEResolverID != nil && staging[*h.ACMEResolverID]:
			for _, d := range h.Domains {
				stagingDomains[d] = true
			}
		default:
			realDomains = append(realDomains, h.Domains...)
		}
	}
	return func(resolver string, names []string) bool {
		// Traefik does not load the certificates of a deleted resolver.
		if !configured[resolver] {
			return false
		}
		return slices.ContainsFunc(names, func(name string) bool {
			return !stagingDomains[name] && slices.ContainsFunc(realDomains, func(d string) bool {
				// Either way round: "*.example.com" hides "app.example.com" from
				// issuance, and "app.example.com" is served before the wildcard.
				return model.CertificateCovers([]string{name}, d) || model.CertificateCovers([]string{d}, name)
			})
		})
	}
}

// dropStaleStaging removes stale staging certificates from acme.json and
// reports whether it did; Traefik must then be restarted, because it reads the
// file only at start and writes its own copy back. Failing is logged and not an
// error: the file is Traefik's and its format no public contract, and the next
// apply tries again.
func (a *Applier) dropStaleStaging(stale func(resolver string, names []string) bool) bool {
	content, n, err := traefik.WithoutStagingCertificates(a.acmeP, stale)
	if err == nil && n > 0 {
		// Mode 0600: Traefik refuses the file with a looser one.
		err = a.replaceFile(filepath.Dir(a.acmeP), ACMEFile, content, certFileMode)
	}
	if err != nil {
		a.log.Warn("cannot remove old staging certificates from acme.json; Traefik may keep serving them", "error", err)
		return false
	}
	if n > 0 {
		a.log.Info("removed staging certificates that stood in the way of real ones", "count", n)
	}
	return n > 0
}

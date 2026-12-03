package traefiktest

import "fmt"

// PebbleVersion is the one Pebble release the ACME tests run against. Bump it
// here, with every hash below, in a single pull request.
const PebbleVersion = "2.10.3"

// pebbleTarballSHA256 holds the sha256 of each linux release tarball, per
// application and GOARCH.
//
// Pebble publishes no checksums file and no signature, so these values are
// trust-on-first-use: they are what the downloads from the release page produced
// (the amd64 values twice, in the research on 2026-11-20 and again when this
// slice was written; the arm64 values once, and arm64 was never executed).
// Committing them means an upstream asset that changes later fails the build
// instead of being run.
var pebbleTarballSHA256 = map[string]map[string]string{
	"pebble": {
		"amd64": "7e33cf3e426b67e9e647c44e8cc91683caa8ab331f7a99e5e27fcee291c4c7e2",
		"arm64": "1dc8fa9b1dd68529eb62fe685d3a40d5929cea8a17fefbff0940aed0901a1a47",
	},
	"pebble-challtestsrv": {
		"amd64": "00b2c5ef525cd8ad56cda898a7cac6169a10b0fd3f2a7456fe0cec92e7b36cb6",
		"arm64": "3e8af6b09afbe06f8274caeeabccf4972fd433226d6592e6cc7bf90006cc1982",
	},
}

// pebbleSource is a file of the same tag's source tree. The release tarballs hold
// only the binary, so Pebble's own config and its test certificates come from
// here, fetched with a pinned hash like the tarballs.
type pebbleSource struct {
	path   string // in the Pebble source tree
	file   string // name in the cache
	sha256 string
}

// The certificate and key are Pebble's published test material (its README says
// the key is public and must never be trusted system-wide). They are fetched,
// not committed, so no private key sits in this repository.
var (
	pebbleConfigSource = pebbleSource{"test/config/pebble-config.json", "pebble-config.json",
		"735f32ae7ff73cc9ac6c4505c0387f0773f16776f5f71fcd9886c413ae5b702e"}
	pebbleMinicaSource = pebbleSource{"test/certs/pebble.minica.pem", "pebble.minica.pem",
		"0c502e52627ff7de972c7e9e065640103b4589b4e2d23d3fcf21bef1e3c8c67c"}
	pebbleCertSource = pebbleSource{"test/certs/localhost/cert.pem", "localhost-cert.pem",
		"c87fb918d9bac8db11aa54493b5f0cf6e0725a3fe73f617d1c64737e1ab4caf9"}
	pebbleKeySource = pebbleSource{"test/certs/localhost/key.pem", "localhost-key.pem",
		"0977979255b0e0721c17335c056b627f66a43cf56e5a52f3cda81fb111ecf00e"}
)

func (s pebbleSource) url() string {
	return fmt.Sprintf("https://raw.githubusercontent.com/letsencrypt/pebble/v%s/%s", PebbleVersion, s.path)
}

// pebbleTarballURL is the release asset of app ("pebble" or
// "pebble-challtestsrv") for the given GOARCH.
func pebbleTarballURL(app, arch string) string {
	return fmt.Sprintf("https://github.com/letsencrypt/pebble/releases/download/v%s/%s-linux-%s.tar.gz", PebbleVersion, app, arch)
}

// pebbleTarMember is the path of the binary inside the tarball, for example
// "pebble-linux-amd64/linux/amd64/pebble".
func pebbleTarMember(app, arch string) string {
	return fmt.Sprintf("%s-linux-%s/linux/%s/%s", app, arch, arch, app)
}

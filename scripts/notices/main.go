// Command notices writes the third-party license notices that ship with
// homelab-proxy-manager (docs/development.md, "Third-party notices").
//
//	go run ./scripts/notices            write both files
//	go run ./scripts/notices -check     fail if a file is stale or a license is not allowed
//
// Two files, both committed:
//
//	THIRD-PARTY-NOTICES                   what the Panel binary contains: the Go
//	                                      standard library, the Go modules it links and
//	                                      the npm packages in the web UI bundle. It
//	                                      ships in the archives, the .deb, the .rpm and
//	                                      the Docker image.
//	packaging/THIRD-PARTY-NOTICES.docker  what only the Docker image adds: Traefik with
//	                                      its Go modules, s6-overlay and a statement
//	                                      about the Alpine base image.
//
// It needs `npm ci` done in web/ and network access to the Go module proxy (the
// Traefik modules are downloaded). It is a replacement for google/go-licenses,
// which fails with the current Go ("Package archive/tar does not have module
// info").
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	panelFile  = "THIRD-PARTY-NOTICES"
	dockerFile = "packaging/THIRD-PARTY-NOTICES.docker"
	s6Dir      = "packaging/notices/s6-overlay"
)

func main() {
	check := flag.Bool("check", false, "do not write; fail if a file differs from what would be written")
	set := flag.String("set", "all", "panel, docker or all")
	out := flag.String("out", ".", "directory the notice files are read from and written to (the sources are always the repository at \".\")")
	flag.Parse()
	if err := run(".", *out, *set, *check); err != nil {
		fmt.Fprintln(os.Stderr, "notices:", err)
		os.Exit(1)
	}
}

func run(repo, out, set string, check bool) error {
	// Absolute, because the tools below run in other directories.
	repo, err := filepath.Abs(repo)
	if err != nil {
		return err
	}
	type job struct {
		file  string
		build func(repo string) (string, error)
	}
	jobs := []job{{panelFile, buildPanel}, {dockerFile, buildDocker}}
	switch set {
	case "all":
	case "panel":
		jobs = jobs[:1]
	case "docker":
		jobs = jobs[1:]
	default:
		return fmt.Errorf("unknown -set %q", set)
	}
	for _, j := range jobs {
		text, err := j.build(repo)
		if err != nil {
			return fmt.Errorf("%s: %v", j.file, err)
		}
		path := filepath.Join(out, j.file)
		if check {
			if err := compareFile(path, text); err != nil {
				return fmt.Errorf("%s: %v\nregenerate with: go run ./scripts/notices", j.file, err)
			}
			fmt.Printf("notices: %s is up to date\n", j.file)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			return err
		}
		fmt.Printf("notices: wrote %s (%d bytes)\n", j.file, len(text))
	}
	return nil
}

// compareFile fails when the file at path is not exactly want.
func compareFile(path, want string) error {
	have, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("cannot read: %v", err)
	}
	if string(have) == want {
		return nil
	}
	h, w := strings.Split(string(have), "\n"), strings.Split(want, "\n")
	for i := 0; i < len(h) || i < len(w); i++ {
		var a, b string
		if i < len(h) {
			a = h[i]
		}
		if i < len(w) {
			b = w[i]
		}
		if a != b {
			return fmt.Errorf("is stale: first difference at line %d\n  file:      %q\n  generated: %q", i+1, a, b)
		}
	}
	return fmt.Errorf("is stale")
}

// validate applies the allowlist to every component and reports all failures at
// once, so one run lists everything that needs a decision.
func validate(secs []section) error {
	var problems []string
	for _, s := range secs {
		for _, c := range s.Components {
			if err := checkComponent(c); err != nil {
				problems = append(problems, fmt.Sprintf("  %s %s: %v", c.Name, c.Version, err))
			}
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("%d component(s) not allowed:\n%s", len(problems), strings.Join(problems, "\n"))
	}
	return nil
}

// goDirective returns the "go 1.26" of go.mod without the patch level.
func goDirective(repo string) (string, error) {
	b, err := os.ReadFile(filepath.Join(repo, "go.mod"))
	if err != nil {
		return "", err
	}
	m := regexp.MustCompile(`(?m)^go (\d+\.\d+)`).FindSubmatch(b)
	if m == nil {
		return "", fmt.Errorf("no go directive in go.mod")
	}
	return string(m[1]), nil
}

func buildPanel(repo string) (string, error) {
	gov, err := goDirective(repo)
	if err != nil {
		return "", err
	}
	std, err := goStdlib(repo)
	if err != nil {
		return "", err
	}
	std.Version = gov
	mods, _, _, err := goModules(repo, "./cmd/homelab-proxy-manager", nil, false)
	if err != nil {
		return "", err
	}
	goCs, err := goComponents(mods)
	if err != nil {
		return "", err
	}
	web := filepath.Join(repo, "web")
	names, err := bundledNPM(web)
	if err != nil {
		return "", err
	}
	var npmCs []*component
	var problems []string
	for _, n := range names {
		c, err := npmComponent(web, n)
		if err != nil {
			problems = append(problems, fmt.Sprintf("  %s: %v", n, err))
			continue
		}
		npmCs = append(npmCs, c)
	}
	if len(problems) > 0 {
		return "", fmt.Errorf("npm packages:\n%s", strings.Join(problems, "\n"))
	}
	secs := []section{
		{Title: "Go standard library", Components: []*component{std}},
		{Title: "Go modules linked into the Panel binary", Components: goCs},
		{Title: "npm packages in the web UI bundle", Intro: "Compiled into the binary (web/dist is embedded). The list is the set of packages that\nVite's source maps show in the production bundle, plus the CSS packages and direct\ndependencies named in web/package.json (and vite, whose module-preload helper is\ninlined in every build); build tools (lightningcss, the\nTypeScript compiler, ...) are not part of the bundle and are not listed.", Components: npmCs},
	}
	if err := validate(secs); err != nil {
		return "", err
	}
	return render(document{
		Title: "homelab-proxy-manager: third-party notices",
		Preamble: `homelab-proxy-manager is released under the MIT License (see LICENSE). The program
(the "Panel": the homelab-proxy-manager binary, with its web UI) contains the
third-party software listed here. It is distributed under the licenses below, whose
texts and notices are reproduced in full.

This file is generated by "go run ./scripts/notices" from the dependencies the build
uses (go.mod, web/package-lock.json). Do not edit it by hand. The Docker image
contains more than the Panel: see THIRD-PARTY-NOTICES.docker in the same place.

Traefik is NOT part of the .deb, the .rpm or the release archives. The install script
downloads it from Traefik's own release; it is not redistributed by this project.
`,
		Sections: secs,
	}), nil
}

var (
	reTraefikPin = regexp.MustCompile(`(?m)^ARG TRAEFIK_IMAGE=traefik:v([0-9][^@\s]*)@sha256:`)
	reS6Pin      = regexp.MustCompile(`(?m)^ARG S6_OVERLAY_VERSION=(\S+)`)
	reApkAdd     = regexp.MustCompile(`apk add --no-cache ([a-z0-9._+ -]+)`)
)

func buildDocker(repo string) (string, error) {
	df, err := os.ReadFile(filepath.Join(repo, "packaging", "Dockerfile"))
	if err != nil {
		return "", err
	}
	tm, sm := reTraefikPin.FindSubmatch(df), reS6Pin.FindSubmatch(df)
	if tm == nil || sm == nil {
		return "", fmt.Errorf("packaging/Dockerfile: cannot read the Traefik and s6-overlay pins")
	}
	traefikVersion, s6Version := "v"+string(tm[1]), string(sm[1])

	std, err := goStdlib(repo)
	if err != nil {
		return "", err
	}
	std.Version = "as used to build Traefik"

	tcs, traefik, notes, err := traefikComponents(traefikVersion)
	if err != nil {
		return "", err
	}

	s6cs, err := staticComponents(filepath.Join(repo, s6Dir))
	if err != nil {
		return "", err
	}
	found := false
	for _, c := range s6cs {
		if c.Name == "s6-overlay" {
			found = true
			if c.Version != s6Version {
				return "", fmt.Errorf("%s/components.txt lists s6-overlay %s but the Dockerfile pins %s: update the components and their license files (docs/development.md)", s6Dir, c.Version, s6Version)
			}
		}
	}
	if !found {
		return "", fmt.Errorf("%s/components.txt has no s6-overlay line", s6Dir)
	}

	missing := ""
	if len(notes) > 0 {
		missing = `
Not listed
----------
Traefik's source tree contains a nested Go module that is not part of the module zip
the Go proxy serves, so go list could not load its packages and their own
dependencies are missing from the lists below. The module is Traefik's own code
(covered by Traefik's license). What go list reported:
  ` + strings.Join(notes, "\n  ") + "\n"
	}
	// The Alpine packages installed in the final stage (the one after the last FROM).
	final := string(df)
	if i := strings.LastIndex(final, "\nFROM "); i >= 0 {
		final = final[i:]
	}
	var apks []string
	for _, m := range reApkAdd.FindAllStringSubmatch(final, -1) {
		apks = append(apks, strings.Fields(m[1])...)
	}
	if len(apks) == 0 {
		return "", fmt.Errorf("packaging/Dockerfile: no \"apk add --no-cache\" in the final stage; update scripts/notices")
	}
	secs := []section{
		{Title: "Traefik (unmodified binary copied from the official image)", Intro: "Traefik " + traefikVersion + " is MIT licensed. The Go standard library license below also applies to it.", Components: []*component{traefik, std}},
		{Title: "Go modules linked into Traefik " + traefikVersion, Components: tcs},
		{Title: "s6-overlay " + s6Version + " (init and process supervisor)", Intro: "The s6-overlay release tarballs hold the programs of the skarnet.org software suite,\nstatically linked with skalibs. All of it is ISC licensed; the texts are copied from\neach project's repository at the tag the release uses.", Components: s6cs},
	}
	if err := validate(secs); err != nil {
		return "", err
	}
	return render(document{
		Title: "homelab-proxy-manager Docker image: additional third-party notices",
		Preamble: `The Docker image contains the Panel (see THIRD-PARTY-NOTICES and LICENSE, in the same
directory) and the components below, which only the image has. This file is generated
by "go run ./scripts/notices"; do not edit it by hand.

` + missing + `
Traefik's dashboard
-------------------
The Traefik binary embeds Traefik's web dashboard, built from the JavaScript
dependencies in webui/package.json and webui/yarn.lock of the Traefik repository at tag
` + traefikVersion + ` (https://github.com/traefik/traefik/tree/` + traefikVersion + `/webui). Their license texts are NOT
reproduced in this file: the generator lists Go modules only, and the dashboard's
bundle cannot be enumerated from the Go side. Those packages are under their own
licenses; see that repository for them.

Alpine Linux
------------
The image is based on Alpine Linux (the image and tag are pinned in packaging/Dockerfile)
and installs the Alpine packages ` + strings.Join(apks, ", ") + ` (with their dependencies). Alpine's packages
are distributed under their own licenses, among them the GNU General Public License
(for example busybox and apk-tools), the MIT license (musl) and others. They are not
reproduced here. Inside a running container the license of every installed package
is recorded in the apk database, /lib/apk/db/installed (the "L:" line of each
package; "P:" is the name, "V:" the version). Packages that ship license files put
them under /usr/share/licenses/ or /usr/share/doc/. The source code of the Alpine
packages is published by the Alpine Linux project at https://gitlab.alpinelinux.org/alpine/aports
(branch or tag of the Alpine release in the image) and at https://dl-cdn.alpinelinux.org/alpine/.
Nothing in the Alpine packages was modified.
`,
		Sections: secs,
	}), nil
}

// traefikComponents downloads Traefik's module at the given version through the
// Go module proxy and lists its dependencies the same way as the Panel's: with
// `go list -deps ./cmd/traefik`. It returns the dependency components and the
// component for Traefik itself.
func traefikComponents(version string) ([]*component, *component, []string, error) {
	tmp, err := os.MkdirTemp("", "notices-traefik-")
	if err != nil {
		return nil, nil, nil, err
	}
	defer os.RemoveAll(tmp)

	// Traefik asks for a newer Go than this module does, so the go command must be
	// allowed to fetch that toolchain: GOTOOLCHAIN=auto overrides the GOTOOLCHAIN=local
	// that actions/setup-go sets in CI (the last value in cmd.Env wins).
	env := []string{"GOFLAGS=-mod=mod", "GOWORK=off", "GOTOOLCHAIN=auto"}
	cmd := exec.Command("go", "mod", "download", "-json", "github.com/traefik/traefik/v3@"+version)
	cmd.Dir = tmp
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.Output()
	if err != nil {
		var stderr string
		if ee, ok := err.(*exec.ExitError); ok {
			stderr = tail(string(ee.Stderr))
		}
		return nil, nil, nil, fmt.Errorf("go mod download traefik %s: %v\n%s", version, err, stderr)
	}
	var dl struct{ Dir string }
	if err := json.Unmarshal(out, &dl); err != nil || dl.Dir == "" {
		return nil, nil, nil, fmt.Errorf("go mod download traefik %s: no Dir in the output", version)
	}
	// The module cache is read-only and go list may want to write go.mod/go.sum:
	// work on a copy.
	src := filepath.Join(tmp, "src")
	if err := copyTree(dl.Dir, src); err != nil {
		return nil, nil, nil, err
	}
	mods, _, notes, err := goModules(src, "./cmd/traefik", env, true)
	if err != nil {
		return nil, nil, nil, err
	}
	cs, err := goComponents(mods)
	if err != nil {
		return nil, nil, nil, err
	}
	t, err := goComponent("github.com/traefik/traefik/v3", version, src)
	if err != nil {
		return nil, nil, nil, err
	}
	t.Name = "Traefik (github.com/traefik/traefik/v3)"
	return cs, t, notes, nil
}

func copyTree(from, to string) error {
	return filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		dst := filepath.Join(to, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, b, 0o644)
	})
}

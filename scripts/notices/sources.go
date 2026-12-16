package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// ---- Go ---------------------------------------------------------------------

// goTargets are the platforms we ship. `go list -deps` follows build constraints,
// so the union over both architectures is what the binaries contain.
var goTargets = []string{"amd64", "arm64"}

type goPackageModule struct {
	Path, Version, Dir string
	Main               bool
	ReplacePath        string
	ReplaceVersion     string
}

// goModules runs `go list -deps` for a main package in dir, once per target,
// and returns the union of the modules the packages come from (the standard
// library has no module and is not returned). The main module is returned
// separately.
//
// With tolerateMissingReplace, a package that cannot be loaded because a local
// "replace" directory is missing from the module's zip (a nested module is not
// part of its parent's zip; Traefik has one) is not an error: the problem is
// returned in notes so the document can say that part was not listed. Any other
// load error fails.
func goModules(dir, pkg string, extraEnv []string, tolerateMissingReplace bool) (deps []goPackageModule, main *goPackageModule, notes []string, err error) {
	byKey := map[string]goPackageModule{}
	noteSet := map[string]bool{}
	const format = `{{with .Module}}{{.Path}}|{{.Version}}|{{.Dir}}|{{.Main}}|{{with .Replace}}{{.Path}}|{{.Version}}{{else}}|{{end}}{{end}}
{{with .Error}}ERR|{{.Err}}{{end}}`
	for _, arch := range goTargets {
		cmd := exec.Command("go", "list", "-e", "-deps", "-f", format, pkg)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+arch, "GOWORK=off")
		cmd.Env = append(cmd.Env, extraEnv...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			return nil, nil, nil, fmt.Errorf("go list -deps %s (GOARCH=%s): %v\n%s", pkg, arch, err, tail(stderr.String()))
		}
		for _, line := range strings.Split(stdout.String(), "\n") {
			if line == "" {
				continue
			}
			if msg, ok := strings.CutPrefix(line, "ERR|"); ok {
				if !tolerateMissingReplace || !strings.Contains(msg, "replacement directory") {
					return nil, nil, nil, fmt.Errorf("go list -deps %s (GOARCH=%s): %s", pkg, arch, msg)
				}
				noteSet[msg] = true
				continue
			}
			f := strings.Split(line, "|")
			if len(f) != 6 {
				return nil, nil, nil, fmt.Errorf("unexpected go list line %q", line)
			}
			m := goPackageModule{Path: f[0], Version: f[1], Dir: f[2], Main: f[3] == "true", ReplacePath: f[4], ReplaceVersion: f[5]}
			byKey[m.Path+"@"+m.Version] = m
		}
	}
	for _, m := range byKey {
		if m.Main {
			mm := m
			main = &mm
			continue
		}
		deps = append(deps, m)
	}
	sort.Slice(deps, func(i, j int) bool { return deps[i].Path < deps[j].Path })
	for n := range noteSet {
		notes = append(notes, n)
	}
	sort.Strings(notes)
	return deps, main, notes, nil
}

func tail(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > 15 {
		lines = lines[len(lines)-15:]
	}
	return strings.Join(lines, "\n")
}

// goComponents turns modules into components. A module replaced by a directory
// inside the main module's tree (Traefik has one) is part of the main project and
// is covered by its license.
func goComponents(mods []goPackageModule) ([]*component, error) {
	var out []*component
	for _, m := range mods {
		if m.ReplacePath != "" && m.ReplaceVersion == "" {
			continue
		}
		c, err := goComponent(m.Path, m.Version, m.Dir)
		if err != nil {
			return nil, fmt.Errorf("%s %s: %v", m.Path, m.Version, err)
		}
		if m.ReplacePath != "" {
			c.Replaced = m.ReplacePath + " " + m.ReplaceVersion
		}
		out = append(out, c)
	}
	return out, nil
}

func goComponent(path, version, dir string) (*component, error) {
	lic, notice, err := readTexts(dir)
	if err != nil {
		return nil, err
	}
	c := &component{Name: path, Version: version, Files: lic, Notices: notice,
		Source: "https://proxy.golang.org/" + escapeModule(path) + "/@v/" + version + ".zip"}
	c.License = strings.Join(classifyFiles(lic), " AND ")
	return c, nil
}

// escapeModule is the module proxy's case encoding: A becomes !a.
func escapeModule(p string) string {
	var b strings.Builder
	for _, r := range p {
		if r >= 'A' && r <= 'Z' {
			b.WriteByte('!')
			r += 'a' - 'A'
		}
		b.WriteRune(r)
	}
	return b.String()
}

// goStdlib returns the license of the Go standard library, which every Go
// binary embeds, from the toolchain's GOROOT.
func goStdlib(repo string) (*component, error) {
	cmd := exec.Command("go", "env", "GOROOT")
	cmd.Dir = repo
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go env GOROOT: %v", err)
	}
	c, err := goComponent("Go standard library", "", strings.TrimSpace(string(out)))
	if err != nil {
		return nil, err
	}
	c.Source = "https://go.dev/dl/"
	return c, nil
}

// ---- npm --------------------------------------------------------------------

var reCSSImport = regexp.MustCompile(`@(?:import|plugin)\s+['"]([^'"./][^'"]*)['"]`)

// bundledNPM names the npm packages whose code or CSS is in the Vite build of
// web/. It builds web/ with source maps into a temporary directory and reads the
// packages out of the maps' "sources": that is the list of files that really went
// into the bundle, which npm's dependency tree (it also lists everything a
// package could pull in) is not. Three more sets are added because a source map
// does not show them:
//
//   - the CSS packages imported by src/*.css (the output carries their CSS);
//   - the direct "dependencies" of package.json (a package that only re-exports,
//     like vue, has no mapped source);
//   - vite, whose module-preload helper is inlined in every build.
//
// Adding too much is safe (one more notice); too little is not.
func bundledNPM(webDir string) ([]string, error) {
	tmp, err := os.MkdirTemp("", "notices-vite-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	vite := filepath.Join(webDir, "node_modules", ".bin", "vite")
	if _, err := os.Stat(vite); err != nil {
		return nil, fmt.Errorf("%s not found: run `npm ci` in web/ first", vite)
	}
	cmd := exec.Command(vite, "build", "--sourcemap", "--outDir", tmp, "--emptyOutDir")
	cmd.Dir = webDir
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("vite build: %v\n%s", err, tail(out.String()))
	}
	return npmNamesFromMaps(tmp, webDir)
}

func npmNamesFromMaps(buildDir, webDir string) ([]string, error) {
	names := map[string]bool{"vite": true}
	err := filepath.WalkDir(buildDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".map") {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		var m struct {
			Sources []string `json:"sources"`
		}
		if err := json.Unmarshal(b, &m); err != nil {
			return fmt.Errorf("%s: %v", p, err)
		}
		for _, s := range m.Sources {
			// Sources are relative to the map file; Clean resolves the "../".
			abs := filepath.ToSlash(filepath.Clean(filepath.Join(filepath.Dir(p), s)))
			if name := packageOfPath(abs); name != "" {
				names[name] = true
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	// CSS imports.
	_ = filepath.WalkDir(filepath.Join(webDir, "src"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".css") {
			return nil
		}
		b, _ := os.ReadFile(p)
		for _, m := range reCSSImport.FindAllStringSubmatch(string(b), -1) {
			names[basePackage(m[1])] = true
		}
		return nil
	})
	// Direct production dependencies.
	pj, err := os.ReadFile(filepath.Join(webDir, "package.json"))
	if err != nil {
		return nil, err
	}
	var pkg struct {
		Dependencies map[string]string `json:"dependencies"`
	}
	if err := json.Unmarshal(pj, &pkg); err != nil {
		return nil, err
	}
	for n := range pkg.Dependencies {
		names[n] = true
	}
	var out []string
	for n := range names {
		out = append(out, n)
	}
	sort.Strings(out)
	return out, nil
}

// packageOfPath returns the package name of the last "node_modules/<name>/" in a
// path, or "" if there is none. Nested installs (a/node_modules/b) give b.
func packageOfPath(p string) string {
	const marker = "/node_modules/"
	i := strings.LastIndex(p, marker)
	if i < 0 {
		return ""
	}
	return basePackage(p[i+len(marker):])
}

// basePackage cuts "@scope/name/sub/path" and "name/sub/path" down to the package.
func basePackage(s string) string {
	parts := strings.Split(s, "/")
	if strings.HasPrefix(s, "@") && len(parts) >= 2 {
		return parts[0] + "/" + parts[1]
	}
	return parts[0]
}

// npmComponent reads one installed package. The license is the SPDX expression of
// package.json.
func npmComponent(webDir, name string) (*component, error) {
	dir := filepath.Join(webDir, "node_modules", filepath.FromSlash(name))
	b, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return nil, fmt.Errorf("not installed (run `npm ci` in web/): %v", err)
	}
	var pj struct {
		Version  string          `json:"version"`
		License  json.RawMessage `json:"license"`
		Licenses []struct {
			Type string `json:"type"`
		} `json:"licenses"`
	}
	if err := json.Unmarshal(b, &pj); err != nil {
		return nil, err
	}
	expr := ""
	var s string
	var obj struct {
		Type string `json:"type"`
	}
	switch {
	case json.Unmarshal(pj.License, &s) == nil && s != "":
		expr = s
	case json.Unmarshal(pj.License, &obj) == nil && obj.Type != "":
		expr = obj.Type
	case len(pj.Licenses) > 0:
		var ts []string
		for _, l := range pj.Licenses {
			ts = append(ts, l.Type)
		}
		expr = "(" + strings.Join(ts, " OR ") + ")"
	}
	lic, notice, err := readTexts(dir)
	if err != nil {
		return nil, err
	}
	if expr == "" {
		// No declaration: fall back to what the license files say.
		expr = strings.Join(classifyFiles(lic), " AND ")
	}
	return &component{Name: name, Version: pj.Version, License: expr, Files: lic, Notices: notice,
		Source: "https://registry.npmjs.org/" + name + "/-/" + lastSegment(name) + "-" + pj.Version + ".tgz"}, nil
}

func lastSegment(n string) string {
	if i := strings.LastIndex(n, "/"); i >= 0 {
		return n[i+1:]
	}
	return n
}

// ---- s6-overlay, from committed files ---------------------------------------

// staticComponents reads packaging/notices/s6-overlay/components.txt: one line per
// component, "name version license file", the file being its license text
// (copied from the component's repository at that tag). The s6-overlay release
// is a tarball of binaries; it carries no license files of its own.
func staticComponents(dir string) ([]*component, error) {
	b, err := os.ReadFile(filepath.Join(dir, "components.txt"))
	if err != nil {
		return nil, err
	}
	var out []*component
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Fields(line)
		if len(f) != 4 {
			return nil, fmt.Errorf("components.txt: want \"name version license file\", got %q", line)
		}
		tb, err := os.ReadFile(filepath.Join(dir, f[3]))
		if err != nil {
			return nil, err
		}
		text := normalize(tb)
		if ids := classify(text); strings.Join(ids, " AND ") != f[2] {
			return nil, fmt.Errorf("components.txt: %s is declared %s but its text looks like %s", f[0], f[2], strings.Join(ids, " AND "))
		}
		out = append(out, &component{Name: f[0], Version: f[1], License: f[2], Files: []textFile{{Name: f[3], Text: text}}})
	}
	return out, nil
}

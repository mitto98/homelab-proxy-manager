package main

import (
	"archive/zip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const mitText = `MIT License

Copyright (c) 2024 Fake Author

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND.
`

const gplText = `                    GNU GENERAL PUBLIC LICENSE
                       Version 3, 29 June 2007

 Copyright (C) 2007 Free Software Foundation, Inc. <https://fsf.org/>
`

const agplText = "GNU AFFERO GENERAL PUBLIC LICENSE\nVersion 3, 19 November 2007\n"

const bsd3Text = `Copyright (c) 2009 The Go Authors. All rights reserved.

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are met:
 * Neither the name of Google LLC nor the names of its contributors may be
used to endorse or promote products derived from this software.
`

const mplText = `Mozilla Public License Version 2.0
==================================

"Secondary License" means either the GNU General Public License,
Version 2.0, the GNU Lesser General Public License, Version 2.1, the GNU
Affero General Public License, Version 3.0, or any later versions of those
licenses.
`

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestClassify(t *testing.T) {
	for _, tc := range []struct {
		name, text, want string
	}{
		{"mit", mitText, "MIT"},
		{"bsd3", bsd3Text, "BSD-3-Clause"},
		{"gpl", gplText, "GPL"},
		{"agpl", agplText, "AGPL"},
		// The MPL text names the GPL as a Secondary License; that is not a second license.
		{"mpl", mplText, "MPL-2.0"},
		{"apache header", "Licensed under the Apache License, Version 2.0 (the \"License\");", "Apache-2.0"},
		{"unknown", "All rights reserved. Do not copy.", "UNKNOWN"},
		{"empty", "", "UNKNOWN"},
	} {
		if got := strings.Join(classify(tc.text), " "); got != tc.want {
			t.Errorf("%s: classify = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestCheckExpr(t *testing.T) {
	for expr, want := range map[string]bool{
		"MIT":                              true,
		"(MIT OR Apache-2.0)":              true,
		"MIT AND BSD-3-Clause":             true,
		"(MIT OR GPL-3.0-only)":            true, // we may pick MIT
		"MIT AND GPL-3.0-only":             false,
		"GPL-3.0-or-later":                 false,
		"AGPL-3.0":                         false,
		"UNKNOWN":                          false,
		"":                                 false,
		"Apache-2.0 AND (MIT OR GPL-2.0)":  true,
		"(GPL-2.0 OR LGPL-2.1) AND MIT":    false,
		"MPL-2.0":                          true,
		"BSD-3-Clause AND UNKNOWN":         false,
		"GPL-2.0 WITH Classpath-exception": false,
	} {
		if got := checkExpr(expr); got != want {
			t.Errorf("checkExpr(%q) = %v, want %v", expr, got, want)
		}
	}
}

// A fake Go module directory with a LICENSE and a NOTICE.
func TestGoComponentReadsLicenseAndNotice(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "LICENSE"), strings.ReplaceAll(mitText, "\n", "\r\n")) // CRLF is normalized
	write(t, filepath.Join(dir, "NOTICE"), "Fake product\nCopyright Fake Corp.\n")
	write(t, filepath.Join(dir, "main.go"), "package fake\n")
	c, err := goComponent("example.com/fake", "v1.2.3", dir)
	if err != nil {
		t.Fatal(err)
	}
	if c.License != "MIT" {
		t.Errorf("license = %q, want MIT", c.License)
	}
	if len(c.Files) != 1 || strings.Contains(c.Files[0].Text, "\r") {
		t.Errorf("license files = %+v", c.Files)
	}
	if len(c.Notices) != 1 || !strings.Contains(c.Notices[0].Text, "Fake Corp.") {
		t.Errorf("notices = %+v", c.Notices)
	}
	if err := checkComponent(c); err != nil {
		t.Errorf("an MIT component was rejected: %v", err)
	}
}

func TestAllowlistRejects(t *testing.T) {
	for name, text := range map[string]string{
		"gpl":      gplText,
		"agpl":     agplText,
		"unlisted": "Some Custom License 1.0. You may use this if you ask nicely.\n",
	} {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "LICENSE"), text)
		c, err := goComponent("example.com/"+name, "v1.0.0", dir)
		if err != nil {
			t.Fatal(err)
		}
		if err := checkComponent(c); err == nil {
			t.Errorf("%s: the allowlist accepted %q", name, c.License)
		}
		err = validate([]section{{Components: []*component{c}}})
		if err == nil || !strings.Contains(err.Error(), "example.com/"+name) {
			t.Errorf("%s: validate error should name the module, got %v", name, err)
		}
	}
	// No license file at all.
	dir := t.TempDir()
	write(t, filepath.Join(dir, "main.go"), "package x\n")
	c, _ := goComponent("example.com/nolicense", "v1.0.0", dir)
	if err := checkComponent(c); err == nil {
		t.Error("a module without a license file was accepted")
	}
}

func TestAncillaryFilesAreReadButNotClassified(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "LICENSE"), bsd3Text)
	// Names a GPL only in passing; must not turn the module into a GPL one.
	write(t, filepath.Join(dir, "LICENSE-3RD-PARTY.md"), "Not compiled in: some GPL tool. "+gplText)
	c, err := goComponent("example.com/m", "v1", dir)
	if err != nil {
		t.Fatal(err)
	}
	if c.License != "BSD-3-Clause" || len(c.Files) != 2 {
		t.Errorf("license %q, files %d", c.License, len(c.Files))
	}
	if err := checkComponent(c); err != nil {
		t.Error(err)
	}
	// An ancillary file that is not exempt is classified: a GPL one fails.
	write(t, filepath.Join(dir, "LICENSE-GPL"), gplText)
	c, _ = goComponent("example.com/m", "v1", dir)
	if err := checkComponent(c); err == nil {
		t.Error("a GPL license file next to the license was accepted")
	}
}

func TestRenderIsDeterministicAndGroupsIdenticalTexts(t *testing.T) {
	mk := func(name string) *component {
		return &component{Name: name, Version: "v1", License: "MIT", Files: []textFile{{Name: "LICENSE", Text: mitText}}}
	}
	apache := &component{Name: "example.com/apache", Version: "v2", License: "Apache-2.0",
		Files:   []textFile{{Name: "LICENSE", Text: "Apache License\nVersion 2.0, January 2004\n"}},
		Notices: []textFile{{Name: "NOTICE", Text: "Notice of the Apache component\n"}}}
	a := render(document{Title: "T", Sections: []section{{Title: "S", Components: []*component{mk("b"), mk("a"), apache}}}})
	b := render(document{Title: "T", Sections: []section{{Title: "S", Components: []*component{apache, mk("a"), mk("b")}}}})
	if a != b {
		t.Error("the output depends on the input order")
	}
	if n := strings.Count(a, "Permission is hereby granted"); n != 1 {
		t.Errorf("the shared MIT text is printed %d times, want 1", n)
	}
	for _, want := range []string{"Notice of the Apache component", "(NOTICE)", "  - a v1\n", "  - b v1\n"} {
		if !strings.Contains(a, want) {
			t.Errorf("output lacks %q", want)
		}
	}
	// A different copyright line is a different text: both are printed.
	other := mk("c")
	other.Files = []textFile{{Name: "LICENSE", Text: strings.Replace(mitText, "Fake Author", "Other Author", 1)}}
	out := render(document{Title: "T", Sections: []section{{Title: "S", Components: []*component{mk("a"), other}}}})
	if !strings.Contains(out, "Fake Author") || !strings.Contains(out, "Other Author") {
		t.Error("a merged group lost a copyright line")
	}
}

func TestMPLComponentGetsSourcePointer(t *testing.T) {
	c := &component{Name: "example.com/mpl", Version: "v1", License: "MPL-2.0", Source: "https://example.com/src.zip",
		Files: []textFile{{Name: "LICENSE", Text: mplText}}}
	out := render(document{Title: "T", Sections: []section{{Title: "S", Components: []*component{c}}}})
	if !strings.Contains(out, "https://example.com/src.zip") {
		t.Error("no source pointer for an MPL-2.0 component")
	}
}

func TestCompareFileDetectsStaleFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "N")
	write(t, p, "line 1\nline 2\n")
	if err := compareFile(p, "line 1\nline 2\n"); err != nil {
		t.Errorf("identical file reported stale: %v", err)
	}
	err := compareFile(p, "line 1\nline 2 changed\n")
	if err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Errorf("a stale file was not reported at the right line: %v", err)
	}
	if err := compareFile(filepath.Join(t.TempDir(), "missing"), "x"); err == nil {
		t.Error("a missing file was not reported")
	}
}

func TestNPMPackages(t *testing.T) {
	web := t.TempDir()
	pkg := func(name, pj, lic string) {
		write(t, filepath.Join(web, "node_modules", filepath.FromSlash(name), "package.json"), pj)
		if lic != "" {
			write(t, filepath.Join(web, "node_modules", filepath.FromSlash(name), "LICENSE"), lic)
		}
	}
	pkg("good", `{"version":"1.0.0","license":"MIT"}`, mitText)
	pkg("@s/dual", `{"version":"2.0.0","license":"(MIT OR GPL-3.0-only)"}`, mitText)
	pkg("old", `{"version":"1.0.0","licenses":[{"type":"MIT"}]}`, mitText)
	pkg("bad", `{"version":"1.0.0","license":"GPL-3.0-only"}`, gplText)
	pkg("undeclared", `{"version":"1.0.0"}`, gplText) // falls back to the license file
	pkg("nofile", `{"version":"1.0.0","license":"MIT"}`, "")
	for name, wantOK := range map[string]bool{"good": true, "@s/dual": true, "old": true, "bad": false, "undeclared": false, "nofile": false} {
		c, err := npmComponent(web, name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := checkComponent(c) == nil; got != wantOK {
			t.Errorf("%s: accepted = %v, want %v (license %q)", name, got, wantOK, c.License)
		}
	}
	if _, err := npmComponent(web, "absent"); err == nil {
		t.Error("a package that is not installed was not reported")
	}
}

func TestBundledNamesFromSourceMaps(t *testing.T) {
	web := t.TempDir()
	build := filepath.Join(web, "out", "assets")
	write(t, filepath.Join(web, "package.json"), `{"dependencies":{"direct-only":"1.0.0"}}`)
	write(t, filepath.Join(web, "src", "style.css"), "@import 'tailwindcss';\n@import './local.css';\n@plugin \"@scope/css-plugin\";\n")
	write(t, filepath.Join(build, "a.js.map"), `{"sources":[
		"../../src/main.ts",
		"../../node_modules/plain/dist/index.js",
		"../../node_modules/@scope/pkg/lib/x.js",
		"../../node_modules/outer/node_modules/inner/y.js"]}`)
	got, err := npmNamesFromMaps(filepath.Join(web, "out"), web)
	if err != nil {
		t.Fatal(err)
	}
	want := "@scope/css-plugin @scope/pkg direct-only inner plain tailwindcss vite"
	if strings.Join(got, " ") != want {
		t.Errorf("names = %v, want %s", got, want)
	}
}

func TestStaticComponentsChecksDeclaredLicense(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "x.COPYING"), `Copyright (c) 2021 A <a@example.com>

Permission to use, copy, modify, and distribute this software for any
purpose with or without fee is hereby granted, provided that the above
copyright notice and this permission notice appear in all copies.
`)
	write(t, filepath.Join(dir, "components.txt"), "# comment\nx 1.0 ISC x.COPYING\n")
	cs, err := staticComponents(dir)
	if err != nil || len(cs) != 1 || cs[0].Name != "x" {
		t.Fatalf("got %v, %v", cs, err)
	}
	write(t, filepath.Join(dir, "components.txt"), "x 1.0 MIT x.COPYING\n")
	if _, err := staticComponents(dir); err == nil {
		t.Error("a declared license that does not match the text was accepted")
	}
}

// modCache returns a module cache directory that is removed at the end of the
// test. Go writes the cache read-only, which t.TempDir cannot remove unless the
// test runs as root (it failed on the GitHub runner), so make it writable first.
func modCache(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "notices-modcache-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				os.Chmod(p, 0o755)
			}
			return nil
		})
		os.RemoveAll(dir)
	})
	return dir
}

// buildProxy writes a file:// Go module proxy holding example.com/dep v1.0.0 with
// the given files, so `go list` runs against a real, fake module.
func buildProxy(t *testing.T, files map[string]string) string {
	t.Helper()
	proxy := t.TempDir()
	base := filepath.Join(proxy, "example.com", "dep", "@v")
	write(t, filepath.Join(base, "list"), "v1.0.0\n")
	write(t, filepath.Join(base, "v1.0.0.info"), `{"Version":"v1.0.0","Time":"2024-01-01T00:00:00Z"}`)
	write(t, filepath.Join(base, "v1.0.0.mod"), "module example.com/dep\n\ngo 1.21\n")
	zf, err := os.Create(filepath.Join(base, "v1.0.0.zip"))
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(zf)
	files["go.mod"] = "module example.com/dep\n\ngo 1.21\n"
	files["dep.go"] = "package dep\n\nfunc F() {}\n"
	for name, text := range files {
		w, _ := zw.Create("example.com/dep@v1.0.0/" + name)
		w.Write([]byte(text))
	}
	zw.Close()
	zf.Close()
	return proxy
}

// A whole run against a fake main module that imports a fake dependency.
func TestGoListEndToEnd(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go tool")
	}
	for _, tc := range []struct {
		name    string
		license string
		wantErr string
	}{
		{"allowed", mitText, ""},
		{"gpl", gplText, "example.com/dep"},
		{"unlisted", "Custom License. Ask first.\n", "example.com/dep"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proxy := buildProxy(t, map[string]string{"LICENSE": tc.license, "NOTICE": "Fake notice text\n"})
			app := t.TempDir()
			write(t, filepath.Join(app, "go.mod"), "module example.com/app\n\ngo 1.21\n\nrequire example.com/dep v1.0.0\n")
			write(t, filepath.Join(app, "main.go"), "package main\n\nimport \"example.com/dep\"\n\nfunc main() { dep.F() }\n")
			env := []string{"GOPROXY=file://" + proxy, "GOFLAGS=-mod=mod", "GONOSUMDB=*", "GONOSUMCHECK=1", "GOSUMDB=off",
				"GOMODCACHE=" + modCache(t), "GOTOOLCHAIN=local"}
			mods, main, _, err := goModules(app, ".", env, false)
			if err != nil {
				t.Fatal(err)
			}
			if main == nil || main.Path != "example.com/app" {
				t.Errorf("main module = %+v", main)
			}
			if len(mods) != 1 || mods[0].Path != "example.com/dep" {
				t.Fatalf("modules = %+v", mods)
			}
			cs, err := goComponents(mods)
			if err != nil {
				t.Fatal(err)
			}
			err = validate([]section{{Components: cs}})
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected failure: %v", err)
				}
				out := render(document{Title: "T", Sections: []section{{Title: "S", Components: cs}}})
				if !strings.Contains(out, "Fake notice text") || !strings.Contains(out, "example.com/dep v1.0.0") {
					t.Errorf("notice or component missing from:\n%s", out)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("want an error naming %s, got %v", tc.wantErr, err)
			}
		})
	}
}

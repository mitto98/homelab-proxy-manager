package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// allowed is the list of licenses a component of a distributed artifact may
// carry. A component under any other license fails the generator, so a GPL or
// AGPL dependency cannot reach a binary unnoticed: someone has to read the
// license and add it here, in a reviewed change.
//
// Every entry says why it is acceptable. All of them let us redistribute the
// component, unmodified, inside an MIT-licensed program if we ship the license
// text (and the NOTICE text for Apache-2.0).
var allowed = map[string]string{
	"MIT":          "permissive",
	"BSD-2-Clause": "permissive",
	"BSD-3-Clause": "permissive",
	"ISC":          "permissive (also the text of the s6 family)",
	"0BSD":         "permissive, no attribution needed",
	"Apache-2.0":   "permissive; NOTICE files are reproduced",
	"CC0-1.0":      "public-domain dedication",
	// SQLite's "blessing" and other plain public-domain dedications. SQLite is
	// what modernc.org/sqlite transpiles, and the Go sources of modernc.org/*
	// carry its text in LICENSE-SQLITE.
	"public-domain": "public-domain dedication (SQLite)",
	// File-level copyleft. Allowed only because we redistribute these files
	// unmodified and every MPL-2.0 component is rendered with a pointer to its
	// source (MPL-2.0 section 3.2). A component we would patch must not use this.
	"MPL-2.0": "file-level copyleft; unmodified files only, source pointer printed",
}

// ancillaryExempt are license-like files that are included in the notices but not
// classified, because they are not the license of the module's own code:
//
//   - LICENSE-3RD-PARTY.md is modernc.org's own report on the third-party code
//     it carries. It names MPL-2.0 and GPL only to say which components are NOT
//     compiled in, so classifying it would flag a license that is not used.
//   - LICENSE-LOGO is a URL naming the origin of a logo image, not a license.
//   - PATENTS is the additional patent grant of the golang.org/x modules.
//   - COPYRIGHT files (miekg/dns, liquidweb) list copyright holders and point to
//     the LICENSE file.
//   - LICENSE.docs (opencontainers/go-digest) is CC-BY-4.0 for its documentation
//     only; no documentation is compiled in.
//
// The module's main license file is always classified.
var ancillaryExempt = map[string]bool{
	"LICENSE-3RD-PARTY.md": true,
	"LICENSE-LOGO":         true,
	"PATENTS":              true,
	"COPYRIGHT":            true,
	"LICENSE.docs":         true,
}

type textFile struct {
	Name string
	Text string
}

// component is one thing we redistribute.
type component struct {
	Name    string
	Version string
	// License is what is shown and checked: an SPDX expression. For Go modules it
	// is derived from the license files, for npm from package.json.
	License string
	Files   []textFile // license files, in file name order
	Notices []textFile // NOTICE files (Apache-2.0 section 4(d))
	// Replaced is set when go.mod replaces the module by a fork.
	Replaced string
	// Source is a URL where the source of the component can be had; printed for
	// MPL-2.0 components.
	Source string
}

var (
	reLicenseName = regexp.MustCompile(`(?i)^(licen[cs]e|copying|unlicen[cs]e|copyright|patents)([-._].*)?$`)
	reNoticeName  = regexp.MustCompile(`(?i)^notice([-._].*)?$`)
)

// normalize makes text independent of the platform it was written on.
func normalize(b []byte) string {
	s := strings.ReplaceAll(string(b), "\r\n", "\n")
	return strings.TrimRight(s, "\n \t") + "\n"
}

// readTexts returns the license and notice files in the top directory of dir,
// sorted by name.
func readTexts(dir string) (lic, notice []textFile, err error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, err
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		isLic, isNotice := reLicenseName.MatchString(name), reNoticeName.MatchString(name)
		if !isLic && !isNotice {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return nil, nil, err
		}
		tf := textFile{Name: name, Text: normalize(b)}
		if isNotice {
			notice = append(notice, tf)
		} else {
			lic = append(lic, tf)
		}
	}
	return lic, notice, nil
}

func norm(s string) string { return strings.Join(strings.Fields(strings.ToLower(s)), " ") }

// classify returns the SPDX ids a license text contains, or "UNKNOWN". It
// recognizes only what the allowlist and the usual copyleft licenses look like; a
// text it does not know fails the check on purpose, so a person reads it.
func classify(text string) []string {
	t := norm(text)
	has := func(subs ...string) bool {
		for _, s := range subs {
			if !strings.Contains(t, s) {
				return false
			}
		}
		return true
	}
	var ids []string
	add := func(id string) { ids = append(ids, id) }

	switch {
	case has("mozilla public license", "version 2.0"):
		// The MPL text names the GPL as a "Secondary License"; do not read that
		// as a second license.
		add("MPL-2.0")
		return ids
	case has("apache license", "version 2.0, january 2004"),
		has("licensed under the apache license, version 2.0"): // the short header some modules use as their LICENSE
		add("Apache-2.0")
	}
	if has("gnu affero general public license") {
		add("AGPL")
	}
	if has("gnu lesser general public license") || has("gnu library general public license") {
		add("LGPL")
	}
	if has("gnu general public license") {
		add("GPL")
	}
	if has("creative commons") && has("attribution") && !has("cc0") {
		add("CC-BY")
	}
	if has("cc0 1.0 universal") {
		add("CC0-1.0")
	}
	if has("permission is hereby granted, free of charge, to any person obtaining a copy") {
		add("MIT")
	}
	if has("permission to use, copy, modify, and") && has("this software for any purpose with or without fee is hereby granted") {
		if has("provided that the above copyright notice and this permission notice appear in all copies") {
			add("ISC")
		} else {
			add("0BSD")
		}
	}
	if has("redistribution and use in source and binary forms") {
		switch {
		case has("all advertising materials"):
			add("BSD-4-Clause")
		case has("endorse or promote"):
			add("BSD-3-Clause")
		default:
			add("BSD-2-Clause")
		}
	}
	if (has("blessing") && has("disclaims copyright")) || has("sqlite is public domain") {
		add("public-domain")
	}
	if has("free and unencumbered software released into the public domain") {
		add("Unlicense")
	}
	sort.Strings(ids)
	if len(ids) == 0 {
		return []string{"UNKNOWN"}
	}
	return ids
}

// classifyFiles is the union of the ids of the classified files of a Go module.
func classifyFiles(files []textFile) []string {
	seen := map[string]bool{}
	for _, f := range files {
		if ancillaryExempt[f.Name] {
			continue
		}
		for _, id := range classify(f.Text) {
			seen[id] = true
		}
	}
	var out []string
	for id := range seen {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// checkExpr reports whether an SPDX expression ("MIT", "(MIT OR Apache-2.0)",
// "Apache-2.0 AND BSD-3-Clause") can be satisfied with allowed licenses. OR needs
// one allowed branch, AND needs all. The id "WITH exceptions" are ignored.
func checkExpr(expr string) bool {
	tokens := tokenize(expr)
	if len(tokens) == 0 {
		return false
	}
	p := &parser{toks: tokens}
	ok := p.or()
	return ok && p.pos == len(p.toks)
}

func tokenize(s string) []string {
	s = strings.NewReplacer("(", " ( ", ")", " ) ").Replace(s)
	return strings.Fields(s)
}

type parser struct {
	toks []string
	pos  int
}

func (p *parser) peek() string {
	if p.pos < len(p.toks) {
		return p.toks[p.pos]
	}
	return ""
}

func (p *parser) or() bool {
	r := p.and()
	for strings.EqualFold(p.peek(), "OR") {
		p.pos++
		// Both sides are always parsed; || would skip parsing the right side.
		l := p.and()
		r = r || l
	}
	return r
}

func (p *parser) and() bool {
	r := p.atom()
	for strings.EqualFold(p.peek(), "AND") {
		p.pos++
		l := p.atom()
		r = r && l
	}
	return r
}

func (p *parser) atom() bool {
	t := p.peek()
	p.pos++
	if t == "(" {
		r := p.or()
		if p.peek() == ")" {
			p.pos++
		}
		return r
	}
	for strings.EqualFold(p.peek(), "WITH") { // "GPL-2.0 WITH Classpath-exception": still GPL
		p.pos += 2
	}
	_, ok := allowed[strings.TrimSuffix(t, "+")]
	return ok
}

// checkIDs fails for any id that is not in the allowlist.
func checkIDs(ids []string) error {
	var bad []string
	for _, id := range ids {
		if _, ok := allowed[id]; !ok {
			bad = append(bad, id)
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("license %s is not in the allowlist (scripts/notices/license.go)", strings.Join(bad, ", "))
	}
	return nil
}

// checkComponent applies the allowlist to a component and requires license text.
func checkComponent(c *component) error {
	if len(c.Files) == 0 {
		return fmt.Errorf("no license file found")
	}
	if !checkExpr(c.License) {
		return fmt.Errorf("license %q is not in the allowlist (scripts/notices/license.go)", c.License)
	}
	return nil
}

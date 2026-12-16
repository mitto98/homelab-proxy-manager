package main

import (
	"fmt"
	"sort"
	"strings"
)

type section struct {
	Title      string
	Intro      string // free text printed under the title
	Components []*component
}

type document struct {
	Title    string
	Preamble string
	Sections []section
}

// groupKey identifies the full set of texts of a component. Components whose
// license files and notices are identical (not just the same license) share one
// printed copy; a copyright line that differs makes a different group, so no
// notice is ever lost by merging.
func groupKey(c *component) string {
	var b strings.Builder
	b.WriteString(c.License + "\x00")
	for _, f := range c.Files {
		b.WriteString("L\x00" + f.Text + "\x00")
	}
	for _, f := range c.Notices {
		b.WriteString("N\x00" + f.Text + "\x00")
	}
	return b.String()
}

type group struct {
	Rep     *component
	Members []*component
}

const rule = "================================================================================\n"
const thin = "--------------------------------------------------------------------------------\n"

// render writes the document. The output depends only on the components (sorted
// here) and never on time, paths or the machine.
func render(d document) string {
	var b strings.Builder
	b.WriteString(rule + d.Title + "\n" + rule + "\n")
	b.WriteString(d.Preamble + "\n")

	for i := range d.Sections {
		cs := d.Sections[i].Components
		sort.SliceStable(cs, func(a, c int) bool {
			if cs[a].Name != cs[c].Name {
				return cs[a].Name < cs[c].Name
			}
			return cs[a].Version < cs[c].Version
		})
	}

	// Groups across the whole document, numbered in order of first appearance
	// by component name.
	var all []*component
	for _, s := range d.Sections {
		all = append(all, s.Components...)
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].Name < all[j].Name })
	byKey := map[string]*group{}
	var groups []*group
	for _, c := range all {
		k := groupKey(c)
		g := byKey[k]
		if g == nil {
			g = &group{Rep: c}
			byKey[k] = g
			groups = append(groups, g)
		}
		g.Members = append(g.Members, c)
	}
	num := map[*component]int{}
	for i, g := range groups {
		for _, m := range g.Members {
			num[m] = i + 1
		}
	}

	b.WriteString(rule + "Components\n" + rule + "\n")
	b.WriteString("Each line is: name, version, license, and the number of the license text below\n(\"text N\") that applies to it. The text is printed in full once for all\ncomponents whose license files and notices are identical.\n\n")
	for _, s := range d.Sections {
		b.WriteString(thin + s.Title + "\n" + thin)
		if s.Intro != "" {
			b.WriteString("\n" + s.Intro + "\n")
		}
		b.WriteString("\n")
		for _, c := range s.Components {
			name := c.Name
			if c.Version != "" {
				name += " " + c.Version
			}
			if c.Replaced != "" {
				name += " (replaced by " + c.Replaced + ")"
			}
			fmt.Fprintf(&b, "  %s\n      license: %s, text %d\n", name, c.License, num[c])
		}
		b.WriteString("\n")
	}

	b.WriteString(rule + "License texts\n" + rule + "\n")
	for i, g := range groups {
		fmt.Fprintf(&b, "%stext %d: %s\n%s\nApplies to:\n", thin, i+1, g.Rep.License, thin)
		for _, m := range g.Members {
			name := m.Name
			if m.Version != "" {
				name += " " + m.Version
			}
			fmt.Fprintf(&b, "  - %s\n", name)
		}
		if strings.Contains(" "+g.Rep.License+" ", " MPL-2.0 ") {
			b.WriteString("\nMPL-2.0 section 3.2: the files of these components are included unmodified.\nTheir source code is available from:\n")
			for _, m := range g.Members {
				fmt.Fprintf(&b, "  - %s: %s\n", m.Name, m.Source)
			}
		}
		for _, f := range g.Rep.Files {
			fmt.Fprintf(&b, "\n[%s]\n\n%s", f.Name, f.Text)
		}
		for _, f := range g.Rep.Notices {
			fmt.Fprintf(&b, "\n[%s] (NOTICE)\n\n%s", f.Name, f.Text)
		}
		b.WriteString("\n")
	}
	return b.String()
}

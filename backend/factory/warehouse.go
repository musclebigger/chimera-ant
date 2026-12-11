package factory

import (
	"fmt"
	"strings"

	"harness"
	"workspace"
)

// warehouseGuide tells an agent where the warehouses it may use are and how to
// share them well: own is its own warehouse ("" for none), mounts the
// warehouse mounts of its run and dirs where each of them is located. It is
// empty when the run has no warehouse.
func warehouseGuide(own string, mounts []workspace.Mount, dirs []harness.Dir) string {
	if len(mounts) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("# Warehouses\n\n")
	b.WriteString("Warehouses are directories that outlast this run. Keep in them whatever you learn or produce " +
		"that will be worth having later, organized however you see fit — SQLite databases, files, or both.\n\n")
	for i, m := range mounts {
		access := "read-only"
		if dirs[i].Write {
			access = "read-write"
		}
		whose := fmt.Sprintf("warehouse %q", m.Path)
		if m.Path == own {
			whose = fmt.Sprintf("your own warehouse %q", own)
		}
		fmt.Fprintf(&b, "- %s — %s, %s\n", dirs[i].Path, whose, access)
	}
	b.WriteString("\nOther agents may use the same warehouses, so:\n" +
		"- Keep a README.md in each warehouse you write to, saying what every database or file in it holds; " +
		"update it whenever you change them.\n" +
		"- Leave SQLite in its default rollback-journal mode rather than WAL, which fails on read-only warehouses, " +
		"and open databases in read-only warehouses with mode=ro.\n" +
		"- Set a busy timeout when you open a database, so that concurrent writers wait instead of failing.\n")
	return b.String()
}

// joinPrompts joins the non-empty system prompt parts with blank lines.
func joinPrompts(parts ...string) string {
	var kept []string
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, "\n\n")
}

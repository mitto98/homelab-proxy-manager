// Package migrations embeds the SQL migration files.
package migrations

import (
	"embed"
	"io/fs"
	"strconv"
	"strings"
)

//go:embed *.sql
var FS embed.FS

// Latest returns the highest migration number in the binary: the schema
// version a database has once every migration is applied. Backup records it
// and restore compares against it.
func Latest() int {
	names, _ := fs.Glob(FS, "*.sql")
	latest := 0
	for _, name := range names {
		if n, err := strconv.Atoi(strings.SplitN(name, "_", 2)[0]); err == nil && n > latest {
			latest = n
		}
	}
	return latest
}

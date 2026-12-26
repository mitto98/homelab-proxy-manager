package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/mitto98/homelab-proxy-manager/internal/backup"
	"github.com/mitto98/homelab-proxy-manager/internal/traefikupdate"
	"github.com/mitto98/homelab-proxy-manager/internal/version"
)

// Exit codes.
const (
	exitOK    = 0
	exitError = 1
	exitUsage = 2
)

const usageText = `Usage: homelab-proxy-manager [command]

Commands:
  serve                  Run the Panel (the default when no command is given)
  backup [--force] FILE  Write a backup (database, secret key, acme.json) to FILE.tar.gz
                         while the Panel runs; refuses to replace FILE without --force
  restore FILE           Restore a backup into the data directory; the Panel must be stopped
  run-traefik [ARGS...]  Run Traefik with ARGS: the downloaded version when it is newer
                         than $TRAEFIK_BIN, else $TRAEFIK_BIN itself
  version                Print the Panel version and the supported schema version
  help                   Print this text

The data directory is $HPM_DATA_DIR (default ./data). A backup contains the
secret key: keep it private.
`

// cli carries what the commands need, so tests can run them in-process.
type cli struct {
	stdout, stderr io.Writer
	dataDir        func() string
	serve          func(ctx context.Context) error
	exec           func(path string, argv, env []string) error
}

// execute dispatches args (without the program name) and returns the exit code.
// No arguments mean "serve": the Docker image runs the binary bare.
func (c *cli) execute(args []string) int {
	cmd := "serve"
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	switch cmd {
	case "serve":
		if len(args) > 0 {
			return c.usageError("serve takes no arguments")
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return c.report(c.serve(ctx))
	case "backup":
		return c.backup(args)
	case "run-traefik":
		return c.runTraefik(args)
	case "restore":
		return c.restore(args)
	case "version":
		if len(args) > 0 {
			return c.usageError("version takes no arguments")
		}
		fmt.Fprintf(c.stdout, "homelab-proxy-manager %s\nsupported schema version: %d\n",
			version.Version, backup.SupportedSchema())
		return exitOK
	case "help", "-h", "--help":
		fmt.Fprint(c.stdout, usageText)
		return exitOK
	default:
		return c.usageError(fmt.Sprintf("unknown command %q", cmd))
	}
}

// runTraefik replaces this process with the Traefik that should run. It is what
// the Traefik unit starts, so it opens neither the database nor the lock, and it
// installs no signal handlers: the supervisor's signals reach Traefik directly.
func (c *cli) runTraefik(args []string) int {
	installed := os.Getenv("TRAEFIK_BIN")
	if installed == "" {
		fmt.Fprintln(c.stderr, "homelab-proxy-manager: run-traefik needs TRAEFIK_BIN, the path of the installed Traefik")
		return exitError
	}
	path, _ := traefikupdate.Select(context.Background(), c.dataDir(), installed)
	if err := c.exec(path, append([]string{path}, args...), os.Environ()); err != nil {
		return c.report(err)
	}
	return exitOK
}

func (c *cli) backup(args []string) int {
	fs := flag.NewFlagSet("backup", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	force := fs.Bool("force", false, "")
	file, err := parseOneFile(fs, args)
	if err != nil {
		return c.usageError("backup: " + err.Error())
	}
	res, err := backup.Create(context.Background(), c.dataDir(), file, backup.Options{Force: *force})
	if err != nil {
		return c.report(err)
	}
	fmt.Fprintf(c.stdout, "Backup written to %s (Panel %s, schema version %d)\n",
		res.Path, res.Manifest.PanelVersion, res.Manifest.SchemaVersion)
	for _, f := range res.Manifest.Files {
		fmt.Fprintf(c.stdout, "  %-12s %d bytes\n", f.Name, f.Size)
	}
	fmt.Fprintln(c.stdout, "It contains the secret key: store it as carefully as the key itself.")
	return exitOK
}

func (c *cli) restore(args []string) int {
	fs := flag.NewFlagSet("restore", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	file, err := parseOneFile(fs, args)
	if err != nil {
		return c.usageError("restore: " + err.Error())
	}
	res, err := backup.Restore(context.Background(), c.dataDir(), file)
	if err != nil {
		return c.report(err)
	}
	m := res.Manifest
	fmt.Fprintf(c.stdout, "Restored backup from %s (Panel %s, schema version %d) into %s:\n",
		m.CreatedAt, m.PanelVersion, m.SchemaVersion, c.dataDir())
	for _, f := range res.Files {
		if f.Kept != "" {
			fmt.Fprintf(c.stdout, "  %s (previous file kept as %s)\n", f.Name, f.Kept)
		} else {
			fmt.Fprintf(c.stdout, "  %s\n", f.Name)
		}
	}
	for _, p := range res.KeptOther {
		fmt.Fprintf(c.stdout, "  old database journal kept as %s\n", p)
	}
	fmt.Fprintln(c.stdout, "The next Panel start regenerates traefik.yml and the dynamic configuration from the restored database.")
	return exitOK
}

// parseOneFile parses flags before or after the single positional argument.
func parseOneFile(fs *flag.FlagSet, args []string) (string, error) {
	var files []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return "", err
		}
		args = fs.Args()
		if len(args) > 0 {
			files = append(files, args[0])
			args = args[1:]
		}
	}
	if len(files) != 1 {
		return "", errors.New("expected exactly one FILE argument")
	}
	return files[0], nil
}

func (c *cli) usageError(msg string) int {
	fmt.Fprintf(c.stderr, "homelab-proxy-manager: %s\n\n%s", msg, usageText)
	return exitUsage
}

func (c *cli) report(err error) int {
	if err == nil {
		return exitOK
	}
	fmt.Fprintf(c.stderr, "homelab-proxy-manager: %v\n", err)
	return exitError
}

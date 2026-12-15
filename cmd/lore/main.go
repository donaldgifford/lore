// Package main is the entry point for lore.
//
// Usage:
//
//	lore                          print the version
//	lore version                  print the version
//	lore config validate [file]   load and validate a config file; exit 1 on errors
//	lore api [--config file]      run the API role until SIGTERM
//	lore ingest [--config file]   run the webhook ingest role until SIGTERM
//	lore worker [--config file]   run the Temporal worker until SIGTERM
//	lore migrate [--config file]  apply the store schema, then exit
//	lore admin <verb> ...         an operator's one-off; see admin.go
//
// The config file defaults to $LORE_CONFIG, then /etc/lore/lore.hcl. Every
// role serves /healthz and /readyz on $LISTEN_ADDR and /metrics on
// $METRICS_ADDR, logs JSON at $LOG_LEVEL and tags its logs with $POD_NAME.
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/donaldgifford/lore/internal/config"
)

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

// Exit codes.
const (
	exitOK      = 0
	exitInvalid = 1
	exitUsage   = 2
)

const usage = `usage:
  lore [version]
  lore config validate [file]
  lore api [--config file]
  lore ingest [--config file]
  lore worker [--config file]
  lore migrate [--config file]
  lore admin rebuild [--config file]
  lore admin reindex [--config file]
  lore admin verify-index [--config file]
  lore admin resync [--config file] <owner>/<repo>
  lore admin revoke [--config file] <login>
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// Subcommand names.
const (
	cmdVersion  = "version"
	cmdConfig   = "config"
	cmdValidate = "validate"
	cmdAPI      = "api"
	cmdIngest   = "ingest"
	cmdWorker   = "worker"
	cmdMigrate  = "migrate"
	cmdAdmin    = "admin"
)

// commands are the subcommands that take their own flags.
var commands = map[string]func(args []string, stdout, stderr io.Writer) int{
	cmdAPI:     runAPI,
	cmdIngest:  runIngest,
	cmdWorker:  runWorker,
	cmdMigrate: runMigrate,
	cmdAdmin:   runAdmin,
}

func run(args []string, stdout, stderr io.Writer) int {
	switch {
	case len(args) == 0, len(args) == 1 && args[0] == cmdVersion:
		return write(stdout, exitOK, "lore %s (%s, %s)\n", version, commit, date)
	case len(args) == 2 && args[0] == cmdConfig && args[1] == cmdValidate:
		return validateConfig(configPath(), stdout, stderr)
	case len(args) == 3 && args[0] == cmdConfig && args[1] == cmdValidate:
		return validateConfig(args[2], stdout, stderr)
	}
	if cmd, ok := commands[args[0]]; ok {
		return cmd(args[1:], stdout, stderr)
	}
	return write(stderr, exitUsage, "%s", usage)
}

// write prints to w and returns code, or exitInvalid if the write fails.
func write(w io.Writer, code int, format string, args ...any) int {
	if _, err := fmt.Fprintf(w, format, args...); err != nil {
		return exitInvalid
	}
	return code
}

// validateConfig loads and validates path without reading secrets or
// starting anything. Every diagnostic goes to stderr.
func validateConfig(path string, stdout, stderr io.Writer) int {
	_, diags := config.Load(path)
	if _, err := diags.WriteTo(stderr); err != nil {
		return exitInvalid
	}
	if diags.HasErrors() {
		return exitInvalid
	}
	return write(stdout, exitOK, "%s: ok\n", path)
}

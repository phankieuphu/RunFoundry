package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

type Config struct {
	// Provider runs one stdin prompt with this provider instead of serving.
	Provider       string
	Timeout        time.Duration
	Bind           string
	Port           int
	AuthToken      string
	WorkflowsDir   string
	Database       string
	Live           bool
	CheckProviders bool
	// FullAccess runs the provider CLIs without sandbox or permission
	// checks, so agents can edit files and run commands.
	FullAccess bool
	// MaxParallel limits how many steps of a run call providers at once.
	MaxParallel int
	// SignalURL is the address of an externally managed signal-cli daemon
	// (SIGNAL_CLI_URL); empty leaves Signal unconfigured. SignalAccount
	// (SIGNAL_CLI_ACCOUNT) is the account it sends as; empty uses the
	// daemon's only account. Both are checked when Signal is used, so a bad
	// value never stops the app from starting.
	SignalURL     string
	SignalAccount string
	// SignalAttachmentsDir (SIGNAL_ATTACHMENTS_DIR) is the only folder
	// Signal steps may attach files from; the signal-cli daemon must be able
	// to read it at the same path. Empty refuses every attachment.
	SignalAttachmentsDir string
}

// The environment variables that configure Signal.
const (
	EnvSignalURL            = "SIGNAL_CLI_URL"
	EnvSignalAccount        = "SIGNAL_CLI_ACCOUNT"
	EnvSignalAttachmentsDir = "SIGNAL_ATTACHMENTS_DIR"
)

// ErrUsage means the arguments were invalid; usage has already been printed.
var ErrUsage = errors.New("invalid arguments")

// Load parses command-line arguments. It returns flag.ErrHelp for -h.
func Load(name string, args []string, output io.Writer) (Config, error) {
	var cfg Config
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(output)
	flags.StringVar(&cfg.Provider, "provider", "", "run one stdin prompt with codex, claude, or antigravity")
	flags.DurationVar(&cfg.Timeout, "timeout", 2*time.Minute, "maximum time for the provider step")
	flags.StringVar(&cfg.Bind, "bind", "127.0.0.1", "network interface to bind to (defaults to localhost; set explicitly for LAN access)")
	flags.IntVar(&cfg.Port, "port", 7340, "local web server port (0 picks a free port)")
	flags.StringVar(&cfg.AuthToken, "auth-token", "", "optional bearer token required for /api/* requests (or set RUNFOUNDRY_AUTH_TOKEN)")
	flags.StringVar(&cfg.WorkflowsDir, "workflows", "", "directory of YAML workflows (defaults to bundled workflows)")
	flags.StringVar(&cfg.Database, "db", "", "Postgres connection URL (defaults to $RUNFOUNDRY_DATABASE_URL, $DATABASE_URL, then postgres://localhost:5432/runfoundry)")
	flags.BoolVar(&cfg.Live, "live", false, "use signed-in provider CLIs in the web app")
	flags.BoolVar(&cfg.FullAccess, "full-access", false, "let provider CLIs edit files and run any command, with no sandbox or permission checks (dangerous)")
	flags.IntVar(&cfg.MaxParallel, "max-parallel", 4, "maximum steps of one run that call providers at the same time")
	flags.BoolVar(&cfg.CheckProviders, "check-providers", false, "report installed versions and available login status")
	flags.Usage = func() {
		fmt.Fprintln(output, "Usage: go run ./cmd/server [-live] or go run ./cmd/server -provider codex < prompt.txt")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return cfg, err
		}
		return cfg, ErrUsage
	}
	if flags.NArg() != 0 || cfg.Timeout <= 0 || cfg.MaxParallel < 1 || cfg.Port < 0 || cfg.Port > 65535 || (cfg.CheckProviders && cfg.Provider != "") ||
		(cfg.FullAccess && !cfg.Live && cfg.Provider == "") {
		flags.Usage()
		return cfg, ErrUsage
	}
	cfg.SignalURL = strings.TrimSpace(os.Getenv(EnvSignalURL))
	cfg.SignalAccount = strings.TrimSpace(os.Getenv(EnvSignalAccount))
	cfg.SignalAttachmentsDir = strings.TrimSpace(os.Getenv(EnvSignalAttachmentsDir))
	return cfg, nil
}

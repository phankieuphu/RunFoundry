package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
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
}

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
	return cfg, nil
}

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
	Port           int
	WorkflowsDir   string
	Database       string
	Live           bool
	CheckProviders bool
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
	flags.IntVar(&cfg.Port, "port", 7340, "local web server port (0 picks a free port)")
	flags.StringVar(&cfg.WorkflowsDir, "workflows", "", "directory of YAML workflows (defaults to bundled workflows)")
	flags.StringVar(&cfg.Database, "db", "", "Postgres connection URL (defaults to $DATABASE_URL, then postgres://localhost:5432/ai_workflow_runner)")
	flags.BoolVar(&cfg.Live, "live", false, "use signed-in provider CLIs in the web app")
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
	if flags.NArg() != 0 || cfg.Timeout <= 0 || cfg.MaxParallel < 1 || cfg.Port < 0 || cfg.Port > 65535 || (cfg.CheckProviders && cfg.Provider != "") {
		flags.Usage()
		return cfg, ErrUsage
	}
	return cfg, nil
}

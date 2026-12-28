package config

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

// Commands select what the binary does. A bare invocation (with or without
// server flags) is CommandStart.
const (
	CommandStart          = "start"
	CommandStop           = "stop"
	CommandRestart        = "restart"
	CommandStatus         = "status"
	CommandLogs           = "logs"
	CommandOpen           = "open"            // print a sign-in link for this OS user's browser
	CommandProvider       = "provider"        // -provider: one stdin prompt, in the foreground
	CommandCheckProviders = "check-providers" // -check-providers, in the foreground
	CommandService        = "service"         // native systemd / launchd management; see ServiceAction
	CommandUpdate         = "update"          // update the binary via Homebrew or GitHub Releases
	CommandUsers          = "users"           // local account administration; see UsersAction
)

// Actions of the users command (runfoundry users <action>). They run
// locally against the database, never through the API.
const (
	UsersBootstrapAdmin = "bootstrap-admin"
	UsersRecoverAdmin   = "recover-admin"
)

// Authentication modes (-auth-mode, RUNFOUNDRY_AUTH_MODE). Empty selects
// the legacy mode automatically: shared_token with an auth token, else
// local.
const (
	AuthModeLocal       = "local"
	AuthModeSharedToken = "shared_token"
	AuthModeMultiUser   = "multi_user"
)

// Actions of the service command (runfoundry service <action>).
const (
	ServiceInstall   = "install"
	ServiceUninstall = "uninstall"
	ServiceEnable    = "enable"
	ServiceDisable   = "disable"
	ServiceStatus    = "status"
	// ServiceRun is the internal entry point the native service manager
	// executes. It is not listed in the usage text.
	ServiceRun = "run"
)

// Defaults of the service lifecycle commands.
const (
	DefaultReadyTimeout = 15 * time.Second
	DefaultStopTimeout  = 30 * time.Second
	DefaultLogLines     = 100
)

// The environment variables that configure the service.
const (
	EnvLive       = "RUNFOUNDRY_LIVE"
	EnvFullAccess = "RUNFOUNDRY_FULL_ACCESS"
	EnvAuthToken  = "RUNFOUNDRY_AUTH_TOKEN"
	EnvAuthMode   = "RUNFOUNDRY_AUTH_MODE"
)

type Config struct {
	// Command is one of the Command constants.
	Command string `json:"command"`
	// Foreground keeps start attached to the terminal instead of running
	// RunFoundry as a detached background service.
	Foreground bool `json:"foreground"`
	// ReadyTimeout bounds how long start waits for the service to listen;
	// StopTimeout how long stop and restart wait for it to shut down.
	ReadyTimeout time.Duration `json:"readyTimeout"`
	StopTimeout  time.Duration `json:"stopTimeout"`
	// LogLines and Follow configure the logs command.
	LogLines int  `json:"logLines"`
	Follow   bool `json:"follow"`
	// URL is the server address the open command signs in to; empty uses
	// the running service's address.
	URL string `json:"url"`

	// Provider runs one stdin prompt with this provider instead of serving.
	Provider  string        `json:"provider"`
	Timeout   time.Duration `json:"timeout"`
	Bind      string        `json:"bind"`
	Port      int           `json:"port"`
	AuthToken string        `json:"authToken"`
	// AuthMode is one of the AuthMode constants; empty selects the legacy
	// mode automatically.
	AuthMode       string `json:"authMode,omitempty"`
	WorkflowsDir   string `json:"workflowsDir"`
	Database       string `json:"database"`
	Live           bool   `json:"live"`
	CheckProviders bool   `json:"checkProviders"`
	// FullAccess runs the provider CLIs without sandbox or permission
	// checks, so agents can edit files and run commands.
	FullAccess bool `json:"fullAccess"`
	// MaxParallel limits how many steps of a run call providers at once.
	MaxParallel int `json:"maxParallel"`
	// SignalURL is the address of an externally managed signal-cli daemon
	// (SIGNAL_CLI_URL); empty leaves Signal unconfigured. SignalAccount
	// (SIGNAL_CLI_ACCOUNT) is the account it sends as; empty uses the
	// daemon's only account. Both are checked when Signal is used, so a bad
	// value never stops the app from starting.
	SignalURL     string `json:"signalUrl"`
	SignalAccount string `json:"signalAccount"`
	// SignalAttachmentsDir (SIGNAL_ATTACHMENTS_DIR) is the only folder
	// Signal steps may attach files from; the signal-cli daemon must be able
	// to read it at the same path. Empty refuses every attachment.
	SignalAttachmentsDir string `json:"signalAttachmentsDir"`

	// ServiceAction is the action of CommandService.
	ServiceAction string `json:"serviceAction,omitempty"`
	// UsersAction, Username, DisplayName and Email configure CommandUsers.
	UsersAction string `json:"usersAction,omitempty"`
	Username    string `json:"username,omitempty"`
	DisplayName string `json:"displayName,omitempty"`
	Email       string `json:"email,omitempty"`
	// AtLogin asks service install to start RunFoundry at login. It only
	// counts when Explicit("at-login") is true.
	AtLogin bool `json:"atLogin,omitempty"`
	// Managed marks configuration of the natively managed service: its
	// credentials come only from the managed secrets file, never from the
	// environment, so EffectiveAuthToken and EffectiveDatabase ignore it.
	Managed bool `json:"managed,omitempty"`

	// UpdateCheck, UpdateVersion, UpdateForce and UpdateNoRestart configure
	// CommandUpdate.
	UpdateCheck     bool   `json:"updateCheck,omitempty"`
	UpdateVersion   string `json:"updateVersion,omitempty"`
	UpdateForce     bool   `json:"updateForce,omitempty"`
	UpdateNoRestart bool   `json:"updateNoRestart,omitempty"`

	// Ready, when set, is called with the server's address once it listens
	// and before it serves. It is set by the service manager, never parsed.
	Ready func(address string) `json:"-"`
	// sources records where each persisted setting came from: "flag",
	// "env" or "" for the built-in default.
	sources map[string]string
}

// The environment variables that configure Signal.
const (
	EnvSignalURL            = "SIGNAL_CLI_URL"
	EnvSignalAccount        = "SIGNAL_CLI_ACCOUNT"
	EnvSignalAttachmentsDir = "SIGNAL_ATTACHMENTS_DIR"
)

// ManagedSecretsFile is the owner-only file in the state directory that
// holds the credentials of the natively managed service.
const ManagedSecretsFile = "managed-secrets.json"

// ErrUsage means the arguments were invalid; usage has already been printed.
var ErrUsage = errors.New("invalid arguments")

// ServiceSettings is the non-secret configuration a background service was
// last started with. start and restart reuse it for every setting not given
// on the command line or in the environment, so an explicit opt-out (for
// example --no-full-access) survives a restart.
type ServiceSettings struct {
	Live         bool          `json:"live"`
	FullAccess   bool          `json:"fullAccess"`
	Bind         string        `json:"bind"`
	Port         int           `json:"port"`
	WorkflowsDir string        `json:"workflowsDir"`
	MaxParallel  int           `json:"maxParallel"`
	Timeout      time.Duration `json:"timeout"`
	// AuthRequired records that the service required a bearer token. The
	// token itself is never stored; a later start must supply it again or
	// opt out explicitly with -auth-token "".
	AuthRequired bool `json:"authRequired,omitempty"`
	// DatabaseFingerprint identifies the database the service used without
	// storing its URL (which may hold a password), so a restart without
	// -db cannot silently switch to another database.
	DatabaseFingerprint string `json:"databaseFingerprint,omitempty"`
	// AuthMode is the explicitly chosen authentication mode, so a restart
	// never silently leaves multi-user mode.
	AuthMode string `json:"authMode,omitempty"`
}

// Settings returns the persistable part of cfg.
func (c Config) Settings() ServiceSettings {
	return ServiceSettings{Live: c.Live, FullAccess: c.FullAccess, Bind: c.Bind, Port: c.Port,
		WorkflowsDir: c.WorkflowsDir, MaxParallel: c.MaxParallel, Timeout: c.Timeout,
		AuthRequired: c.EffectiveAuthToken() != "", DatabaseFingerprint: DatabaseFingerprint(c.EffectiveDatabase()), AuthMode: c.AuthMode}
}

// ResolvedAuthMode returns the authentication mode the server runs in,
// given its effective auth token.
func (c Config) ResolvedAuthMode(authToken string) (string, error) {
	switch c.AuthMode {
	case "":
		if authToken != "" {
			return AuthModeSharedToken, nil
		}
		return AuthModeLocal, nil
	case AuthModeLocal:
		if authToken != "" {
			return "", errors.New("-auth-mode local cannot be combined with an auth token; use shared_token or remove the token")
		}
		return AuthModeLocal, nil
	case AuthModeSharedToken:
		if authToken == "" {
			return "", fmt.Errorf("-auth-mode shared_token needs -auth-token or %s", EnvAuthToken)
		}
		return AuthModeSharedToken, nil
	case AuthModeMultiUser:
		return AuthModeMultiUser, nil
	}
	return "", fmt.Errorf("unknown auth mode %q (want local, shared_token or multi_user)", c.AuthMode)
}

func validAuthMode(mode string) bool {
	return mode == "" || mode == AuthModeLocal || mode == AuthModeSharedToken || mode == AuthModeMultiUser
}

// DefaultDatabaseURL is used when neither -db nor RUNFOUNDRY_DATABASE_URL /
// DATABASE_URL is set.
const DefaultDatabaseURL = "postgres://localhost:5432/runfoundry?sslmode=disable"

// EffectiveDatabase is -db, else $RUNFOUNDRY_DATABASE_URL, else
// $DATABASE_URL, else DefaultDatabaseURL.
func (c Config) EffectiveDatabase() string {
	if c.Database != "" {
		return c.Database
	}
	if c.Managed {
		return DefaultDatabaseURL
	}
	if env := os.Getenv("RUNFOUNDRY_DATABASE_URL"); env != "" {
		return env
	}
	if env := os.Getenv("DATABASE_URL"); env != "" {
		return env
	}
	return DefaultDatabaseURL
}

// DatabaseFingerprint is a short one-way digest of a database URL.
func DatabaseFingerprint(url string) string {
	sum := sha256.Sum256([]byte("runfoundry-database:" + url))
	return hex.EncodeToString(sum[:8])
}

const usageText = `Usage:
  runfoundry [start] [flags]        start RunFoundry as a background service (live, full access)
  runfoundry start --foreground     run attached to this terminal; Ctrl+C stops it
  runfoundry stop                   shut the background service down gracefully
  runfoundry restart [flags]        stop, then start with the previous settings plus any flags given
  runfoundry status                 report whether the service runs, its URL and access mode
  runfoundry logs [-n 100] [--follow]
                                    print the service's recent (redacted) log; --follow streams it
  runfoundry open [-url URL]        print a sign-in link for this OS user's browser (valid 10 minutes);
                                    model preferences and Supervise Run need it
  runfoundry service install [--at-login] [--no-full-access | --full-access] [flags]
                                    run RunFoundry under systemd (Linux) or launchd (macOS) for this
                                    user: restarted after a crash, optionally started at login
  runfoundry service enable | disable
                                    turn starting at login on or off for the installed service
  runfoundry service status         report the registration, the service state and its health
  runfoundry service uninstall      stop and remove the native registration (keeps data and settings)
  runfoundry update [--check] [--version vX.Y.Z] [--force] [--no-restart]
                                    update RunFoundry via Homebrew or GitHub Releases
  runfoundry users bootstrap-admin -username NAME [-display-name N] [-email E] [-db URL] [-live=false]
                                    create the first administrator for -auth-mode multi_user (asks for
                                    the password; refuses when an active administrator exists)
  runfoundry users recover-admin -username NAME [-db URL] [-live=false]
                                    lockout recovery: make NAME an active administrator and print a
                                    one-time password reset secret
  runfoundry -provider codex < prompt.txt
                                    run one prompt with a provider CLI, in the foreground
  runfoundry -check-providers       report installed provider CLIs and their sign-in status

Start defaults to -live and -full-access: AI providers can edit files and run
commands without sandbox or permission checks. Use --no-full-access (or
-full-access=false, or RUNFOUNDRY_FULL_ACCESS=false) to keep them read-only;
-live=false starts demo mode. Settings not given again are reused from the
previous start, so restart keeps a restricted configuration.

A new native service installation defaults to --no-full-access: full access
for an unattended service needs an explicit --full-access. Its auth token,
database URL and Signal settings come only from the owner-only file
managed-secrets.json in the state directory, never from the environment or
flags. Once installed, start, stop and restart act through the native
service manager; stop keeps it stopped until the next start (or login).

Flags:
`

// Load parses command-line arguments and the environment. It returns
// flag.ErrHelp for -h, and ErrUsage (after printing why) for invalid ones.
func Load(name string, args []string, output io.Writer) (Config, error) {
	cfg := Config{Command: CommandStart, ReadyTimeout: DefaultReadyTimeout, StopTimeout: DefaultStopTimeout,
		LogLines: DefaultLogLines, sources: make(map[string]string)}
	command := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		command, args = args[0], args[1:]
		switch command {
		case CommandStart, CommandStop, CommandRestart, CommandStatus, CommandLogs, CommandOpen, CommandUpdate:
			cfg.Command = command
		case CommandUsers:
			cfg.Command = command
			if len(args) == 0 || (args[0] != UsersBootstrapAdmin && args[0] != UsersRecoverAdmin) {
				if len(args) > 0 && (args[0] == "-h" || args[0] == "-help" || args[0] == "--help") {
					fmt.Fprint(output, usageText)
					return cfg, flag.ErrHelp
				}
				fmt.Fprintf(output, "error: runfoundry users needs an action: bootstrap-admin or recover-admin\n\n")
				fmt.Fprint(output, usageText)
				return cfg, ErrUsage
			}
			cfg.UsersAction, args = args[0], args[1:]
		case CommandService:
			cfg.Command = command
			if len(args) == 0 || strings.HasPrefix(args[0], "-") {
				if len(args) > 0 && (args[0] == "-h" || args[0] == "-help" || args[0] == "--help") {
					fmt.Fprint(output, usageText)
					return cfg, flag.ErrHelp
				}
				fmt.Fprintf(output, "error: runfoundry service needs an action: install, uninstall, enable, disable or status\n\n")
				fmt.Fprint(output, usageText)
				return cfg, ErrUsage
			}
			switch args[0] {
			case ServiceInstall, ServiceUninstall, ServiceEnable, ServiceDisable, ServiceStatus, ServiceRun:
				cfg.ServiceAction = args[0]
				args = args[1:]
			default:
				fmt.Fprintf(output, "error: unknown service action %q (want install, uninstall, enable, disable or status)\n\n", args[0])
				fmt.Fprint(output, usageText)
				return cfg, ErrUsage
			}
		case "help":
			fmt.Fprint(output, usageText)
			return cfg, flag.ErrHelp
		default:
			fmt.Fprintf(output, "unknown command %q\n\n", command)
			fmt.Fprint(output, usageText)
			return cfg, ErrUsage
		}
	}
	flags := flag.NewFlagSet(strings.TrimSpace(name+" "+command+" "+cfg.ServiceAction+cfg.UsersAction), flag.ContinueOnError)
	flags.SetOutput(output)
	usage := func() {
		fmt.Fprint(output, usageText)
		flags.PrintDefaults()
	}
	flags.Usage = usage
	fail := func(format string, a ...any) (Config, error) {
		fmt.Fprintf(output, "error: "+format+"\n\n", a...)
		usage()
		return cfg, ErrUsage
	}

	install := cfg.Command == CommandService && cfg.ServiceAction == ServiceInstall
	serverFlags := cfg.Command == CommandStart || cfg.Command == CommandRestart || install
	var noFullAccess, noAtLogin bool
	switch {
	case install:
		// Credentials are deliberately not flags here: they would end up
		// in shell history. The managed service reads them from
		// managed-secrets.json.
		flags.DurationVar(&cfg.Timeout, "timeout", 2*time.Minute, "maximum time for the provider step")
		flags.StringVar(&cfg.Bind, "bind", "127.0.0.1", "network interface to bind to")
		flags.IntVar(&cfg.Port, "port", 7340, "local web server port (0 picks a free port)")
		flags.StringVar(&cfg.WorkflowsDir, "workflows", "", "directory of YAML workflows (defaults to bundled workflows)")
		flags.BoolVar(&cfg.Live, "live", true, "use signed-in provider CLIs; -live=false runs demo providers")
		flags.BoolVar(&cfg.FullAccess, "full-access", false, "let provider CLIs edit files and run any command unattended (dangerous; a new installation defaults to off)")
		flags.BoolVar(&noFullAccess, "no-full-access", false, "keep provider CLIs sandboxed")
		flags.IntVar(&cfg.MaxParallel, "max-parallel", 4, "maximum steps of one run that call providers at the same time")
		flags.StringVar(&cfg.AuthMode, "auth-mode", "", "authentication: local, shared_token or multi_user (individual accounts); empty picks local or shared_token")
		flags.BoolVar(&cfg.AtLogin, "at-login", false, "also start RunFoundry when this user logs in")
		flags.BoolVar(&noAtLogin, "no-at-login", false, "do not start RunFoundry at login (same as -at-login=false)")
		flags.DurationVar(&cfg.ReadyTimeout, "ready-timeout", DefaultReadyTimeout, "how long to wait for the service to become ready")
		flags.DurationVar(&cfg.StopTimeout, "stop-timeout", DefaultStopTimeout, "how long to wait for a running service to shut down")
	case cfg.Command == CommandService && cfg.ServiceAction == ServiceUninstall:
		flags.DurationVar(&cfg.StopTimeout, "stop-timeout", DefaultStopTimeout, "how long to wait for the service to shut down")
	case cfg.Command == CommandStart || cfg.Command == CommandRestart:
		flags.DurationVar(&cfg.Timeout, "timeout", 2*time.Minute, "maximum time for the provider step")
		flags.StringVar(&cfg.Bind, "bind", "127.0.0.1", "network interface to bind to (defaults to localhost; set explicitly for LAN access)")
		flags.IntVar(&cfg.Port, "port", 7340, "local web server port (0 picks a free port)")
		flags.StringVar(&cfg.AuthToken, "auth-token", "", "optional bearer token required for /api/* requests (or set "+EnvAuthToken+")")
		flags.StringVar(&cfg.AuthMode, "auth-mode", "", "authentication: local, shared_token or multi_user (individual accounts; or set "+EnvAuthMode+"); empty picks local or shared_token")
		flags.StringVar(&cfg.WorkflowsDir, "workflows", "", "directory of YAML workflows (defaults to bundled workflows)")
		flags.StringVar(&cfg.Database, "db", "", "Postgres connection URL (defaults to $RUNFOUNDRY_DATABASE_URL, $DATABASE_URL, then postgres://localhost:5432/runfoundry)")
		flags.BoolVar(&cfg.Live, "live", true, "use signed-in provider CLIs; -live=false runs demo providers (or set "+EnvLive+")")
		flags.BoolVar(&cfg.FullAccess, "full-access", true, "let provider CLIs edit files and run any command, with no sandbox or permission checks (dangerous; or set "+EnvFullAccess+"; with -provider it defaults to false)")
		flags.BoolVar(&noFullAccess, "no-full-access", false, "keep provider CLIs sandboxed (same as -full-access=false)")
		flags.IntVar(&cfg.MaxParallel, "max-parallel", 4, "maximum steps of one run that call providers at the same time")
		flags.DurationVar(&cfg.ReadyTimeout, "ready-timeout", DefaultReadyTimeout, "how long start waits for the background service to become ready")
		flags.DurationVar(&cfg.StopTimeout, "stop-timeout", DefaultStopTimeout, "how long restart waits for the running service to shut down")
		if cfg.Command == CommandStart {
			flags.BoolVar(&cfg.Foreground, "foreground", false, "run attached to this terminal instead of in the background")
		}
		if command == "" {
			flags.StringVar(&cfg.Provider, "provider", "", "run one stdin prompt with codex, claude, or antigravity, in the foreground")
			flags.BoolVar(&cfg.CheckProviders, "check-providers", false, "report installed versions and available login status")
		}
	case cfg.Command == CommandUsers:
		flags.StringVar(&cfg.Database, "db", "", "Postgres connection URL (defaults to $RUNFOUNDRY_DATABASE_URL, $DATABASE_URL, then postgres://localhost:5432/runfoundry)")
		flags.BoolVar(&cfg.Live, "live", true, "administer the live accounts; -live=false the demo database schema")
		flags.StringVar(&cfg.Username, "username", "", "the account's username")
		if cfg.UsersAction == UsersBootstrapAdmin {
			flags.StringVar(&cfg.DisplayName, "display-name", "", "the administrator's display name (defaults to the username)")
			flags.StringVar(&cfg.Email, "email", "", "the administrator's email address (optional)")
		}
	case cfg.Command == CommandStop:
		flags.DurationVar(&cfg.StopTimeout, "stop-timeout", DefaultStopTimeout, "how long to wait for a graceful shutdown")
	case cfg.Command == CommandOpen:
		flags.StringVar(&cfg.URL, "url", "", "address of the RunFoundry web app (defaults to the running service's)")
	case cfg.Command == CommandLogs:
		flags.IntVar(&cfg.LogLines, "n", DefaultLogLines, "number of recent lines to print")
		flags.BoolVar(&cfg.Follow, "follow", false, "keep printing new lines until interrupted")
		flags.BoolVar(&cfg.Follow, "f", false, "short for -follow")
	case cfg.Command == CommandUpdate:
		flags.BoolVar(&cfg.UpdateCheck, "check", false, "only check for a newer release without installing it")
		flags.StringVar(&cfg.UpdateVersion, "version", "", "install a specific release tag (for example v1.2.0)")
		flags.BoolVar(&cfg.UpdateForce, "force", false, "install even if already on the target version or running a dev build")
		flags.BoolVar(&cfg.UpdateNoRestart, "no-restart", false, "do not restart a running service after updating")
		flags.DurationVar(&cfg.ReadyTimeout, "ready-timeout", DefaultReadyTimeout, "how long to wait for the restarted service to become ready")
		flags.DurationVar(&cfg.StopTimeout, "stop-timeout", DefaultStopTimeout, "how long to wait for a running service to shut down")
	}

	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return cfg, err
		}
		return cfg, ErrUsage
	}
	if flags.NArg() != 0 {
		return fail("unexpected argument %q", flags.Arg(0))
	}
	set := make(map[string]bool)
	flags.Visit(func(f *flag.Flag) { set[f.Name] = true })

	if cfg.Command == CommandLogs && cfg.LogLines < 0 {
		return fail("-n must not be negative")
	}
	if cfg.ReadyTimeout <= 0 || cfg.StopTimeout <= 0 {
		return fail("timeouts must be positive")
	}
	if cfg.Command == CommandUsers && strings.TrimSpace(cfg.Username) == "" {
		return fail("-username is required")
	}
	if !validAuthMode(cfg.AuthMode) {
		return fail("unknown -auth-mode %q (want local, shared_token or multi_user)", cfg.AuthMode)
	}
	if !serverFlags {
		return cfg, nil
	}
	if cfg.Timeout <= 0 || cfg.MaxParallel < 1 || cfg.Port < 0 || cfg.Port > 65535 {
		return fail("-timeout must be positive, -max-parallel at least 1 and -port between 0 and 65535")
	}

	// One-shot foreground modes keep their original semantics: full access
	// only when asked for, and no service settings.
	if cfg.CheckProviders || cfg.Provider != "" {
		if cfg.CheckProviders && cfg.Provider != "" {
			return fail("-check-providers and -provider cannot be combined")
		}
		if noFullAccess && set["full-access"] && cfg.FullAccess {
			return fail("-full-access and --no-full-access conflict")
		}
		cfg.FullAccess = set["full-access"] && cfg.FullAccess && !noFullAccess
		cfg.Command = CommandProvider
		if cfg.CheckProviders {
			cfg.Command = CommandCheckProviders
		}
		cfg.loadSignalEnv()
		return cfg, nil
	}

	for _, name := range []string{"bind", "port", "workflows", "max-parallel", "timeout", "live", "full-access", "auth-token", "db", "auth-mode"} {
		if set[name] {
			cfg.sources[name] = "flag"
		}
	}
	if install {
		// The managed service ignores the environment, so only flags
		// count; its credentials come from managed-secrets.json.
		cfg.Managed = true
		if noAtLogin {
			if set["at-login"] && cfg.AtLogin {
				return fail("-at-login and --no-at-login conflict; choose one")
			}
			cfg.AtLogin = false
		}
		if set["at-login"] || noAtLogin {
			cfg.sources["at-login"] = "flag"
		}
		if noFullAccess {
			if set["full-access"] && cfg.FullAccess {
				return fail("-full-access and --no-full-access conflict; choose one")
			}
			cfg.FullAccess = false
			cfg.sources["full-access"] = "flag"
		}
		if err := cfg.reconcileAccess(); err != nil {
			return fail("%v", err)
		}
		return cfg, nil
	}
	if noFullAccess {
		if set["full-access"] && cfg.FullAccess {
			return fail("-full-access and --no-full-access conflict; choose one")
		}
		cfg.FullAccess = false
		cfg.sources["full-access"] = "flag"
	}
	if !set["live"] {
		if value, ok, err := envBool(EnvLive); err != nil {
			return fail("%v", err)
		} else if ok {
			cfg.Live = value
			cfg.sources["live"] = "env"
		}
	}
	if cfg.sources["full-access"] == "" {
		if value, ok, err := envBool(EnvFullAccess); err != nil {
			return fail("%v", err)
		} else if ok {
			cfg.FullAccess = value
			cfg.sources["full-access"] = "env"
		}
	}
	if !set["auth-mode"] {
		if mode := strings.TrimSpace(os.Getenv(EnvAuthMode)); mode != "" {
			if !validAuthMode(mode) {
				return fail("unknown %s %q (want local, shared_token or multi_user)", EnvAuthMode, mode)
			}
			cfg.AuthMode = mode
			cfg.sources["auth-mode"] = "env"
		}
	}
	if err := cfg.reconcileAccess(); err != nil {
		return fail("%v", err)
	}
	cfg.loadSignalEnv()
	return cfg, nil
}

func (c *Config) loadSignalEnv() {
	c.SignalURL = strings.TrimSpace(os.Getenv(EnvSignalURL))
	c.SignalAccount = strings.TrimSpace(os.Getenv(EnvSignalAccount))
	c.SignalAttachmentsDir = strings.TrimSpace(os.Getenv(EnvSignalAttachmentsDir))
}

// reconcileAccess turns full access off in demo mode unless it was asked
// for explicitly, which is an error: full access needs live providers.
func (c *Config) reconcileAccess() error {
	if c.Live || !c.FullAccess {
		return nil
	}
	if c.sources["full-access"] != "" {
		return fmt.Errorf("full access needs live providers; drop -live=false or add --no-full-access")
	}
	c.FullAccess = false
	return nil
}

// ApplySettings fills every service setting that was not given on the
// command line or in the environment from previous, the settings the
// service was last started with. It does nothing for other commands or
// when previous is nil.
func (c *Config) ApplySettings(previous *ServiceSettings) error {
	if previous == nil || (c.Command != CommandStart && c.Command != CommandRestart && c.Command != CommandService) {
		return nil
	}
	if c.sources == nil {
		c.sources = make(map[string]string)
	}
	unset := func(name string) bool { return c.sources[name] == "" }
	if unset("live") {
		c.Live = previous.Live
	}
	if unset("full-access") {
		c.FullAccess = previous.FullAccess
	}
	if unset("bind") && previous.Bind != "" {
		c.Bind = previous.Bind
	}
	if unset("port") && previous.Port >= 0 && previous.Port <= 65535 {
		c.Port = previous.Port
	}
	if unset("workflows") {
		c.WorkflowsDir = previous.WorkflowsDir
	}
	if unset("max-parallel") && previous.MaxParallel >= 1 {
		c.MaxParallel = previous.MaxParallel
	}
	if unset("timeout") && previous.Timeout > 0 {
		c.Timeout = previous.Timeout
	}
	if unset("auth-mode") && previous.AuthMode != "" {
		c.AuthMode = previous.AuthMode
	}
	// Credentials are never saved, so a restart cannot reuse them; refuse
	// to quietly drop the token or switch databases instead.
	if c.Managed {
		if previous.AuthRequired && c.EffectiveAuthToken() == "" {
			return errors.New("the previous service required an auth token; add \"authToken\" to " + ManagedSecretsFile +
				" (or remove the previous settings file to deliberately run without one)")
		}
		if previous.DatabaseFingerprint != "" && DatabaseFingerprint(c.EffectiveDatabase()) != previous.DatabaseFingerprint {
			return errors.New("the previous service used a different database than the managed service would use; " +
				"set \"databaseUrl\" in " + ManagedSecretsFile + " to the same database")
		}
		return c.reconcileAccess()
	}
	if previous.AuthRequired && c.EffectiveAuthToken() == "" && unset("auth-token") {
		return fmt.Errorf("the previous service required an auth token; supply it again with -auth-token or %s "+
			"(or pass -auth-token \"\" to deliberately start without one)", EnvAuthToken)
	}
	if previous.DatabaseFingerprint != "" && unset("db") && DatabaseFingerprint(c.EffectiveDatabase()) != previous.DatabaseFingerprint {
		return errors.New("the previous service used a different database than the one this command would use; " +
			"pass -db (or set RUNFOUNDRY_DATABASE_URL) to choose the database explicitly")
	}
	return c.reconcileAccess()
}

// HasExplicitAccess reports whether both live mode and full access were
// given on the command line or in the environment, so the access mode does
// not depend on saved settings.
func (c Config) HasExplicitAccess() bool { return c.Explicit("live") && c.Explicit("full-access") }

// Explicit reports whether setting (a flag name such as "full-access") was
// given on the command line or in the environment.
func (c Config) Explicit(setting string) bool { return c.sources[setting] != "" }

// EffectiveAuthToken is -auth-token, or RUNFOUNDRY_AUTH_TOKEN when unset.
func (c Config) EffectiveAuthToken() string {
	if c.AuthToken != "" || c.Managed {
		return c.AuthToken
	}
	return os.Getenv(EnvAuthToken)
}

// IsLoopback reports whether bind only accepts connections from this
// machine. Empty means the default, 127.0.0.1.
func IsLoopback(bind string) bool {
	if bind == "" || strings.EqualFold(bind, "localhost") {
		return true
	}
	ip := net.ParseIP(strings.Trim(bind, "[]"))
	return ip != nil && ip.IsLoopback()
}

// CheckExposure refuses full access on an address other machines can reach
// unless API requests need a bearer token: otherwise anyone on the network
// could make the agents run any command.
func CheckExposure(bind string, live, fullAccess bool, authToken string) error {
	if live && fullAccess && !IsLoopback(bind) && authToken == "" {
		return fmt.Errorf("refusing to start with full access on non-loopback address %q without an auth token; set -auth-token or %s, bind to 127.0.0.1, or use --no-full-access", bind, EnvAuthToken)
	}
	return nil
}

func envBool(name string) (value, ok bool, err error) {
	raw, ok := os.LookupEnv(name)
	if !ok || strings.TrimSpace(raw) == "" {
		return false, false, nil
	}
	value, err = strconv.ParseBool(strings.TrimSpace(raw))
	if err != nil {
		return false, false, fmt.Errorf("%s must be true or false, got %q", name, raw)
	}
	return value, true, nil
}

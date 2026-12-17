package entity

import (
	"maps"
	"regexp"
)

// ProviderProfile is one account of an AI provider CLI on this machine. A
// CLI keeps its sign-in in a config folder; a profile points it at another
// folder, so one machine can run Claude or Codex as several accounts.
type ProviderProfile struct {
	Provider string `json:"provider"`
	Name     string `json:"name"`
	// ConfigDir is the CLI's config folder for this account, set through
	// the provider's own variable (ProfileConfigEnv). Empty sets none.
	ConfigDir string `json:"configDir,omitempty"`
	// Env holds more variables for the CLI, for providers without a
	// config folder variable.
	Env map[string]string `json:"env,omitempty"`
}

// ProfileConfigEnv maps a provider to the variable that moves its CLI's
// config folder, and with it the signed-in account.
var ProfileConfigEnv = map[string]string{
	"claude": "CLAUDE_CONFIG_DIR",
	"codex":  "CODEX_HOME",
}

var (
	profileName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,39}$`)
	envName     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
)

// ValidProfileName reports whether name can name a profile.
func ValidProfileName(name string) bool { return profileName.MatchString(name) }

// ValidEnvName reports whether name can be an environment variable name.
func ValidEnvName(name string) bool { return envName.MatchString(name) }

// Environment returns the variables a CLI runs with under this profile.
func (p ProviderProfile) Environment() map[string]string {
	env := maps.Clone(p.Env)
	if env == nil {
		env = make(map[string]string)
	}
	if key := ProfileConfigEnv[p.Provider]; key != "" && p.ConfigDir != "" {
		env[key] = p.ConfigDir
	}
	return env
}

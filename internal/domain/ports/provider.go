package ports

import "context"

type workDirKey struct{}

// WithWorkDir returns ctx carrying dir, the folder a provider should run in.
// Without one, a provider uses a private temporary folder.
func WithWorkDir(ctx context.Context, dir string) context.Context {
	return context.WithValue(ctx, workDirKey{}, dir)
}

// WorkDir returns the folder set with WithWorkDir, or "" when none was set.
// A provider must not delete or modify it beyond what its sandbox allows.
func WorkDir(ctx context.Context) string {
	dir, _ := ctx.Value(workDirKey{}).(string)
	return dir
}

type modelKey struct{}

// Model is the AI model and reasoning effort a step asks for. Empty fields
// use the CLI's default.
type Model struct {
	Name   string
	Effort string
}

// WithModel returns ctx carrying the model a provider should use.
func WithModel(ctx context.Context, model Model) context.Context {
	return context.WithValue(ctx, modelKey{}, model)
}

// ModelOf returns the model set with WithModel, or the zero Model.
func ModelOf(ctx context.Context) Model {
	model, _ := ctx.Value(modelKey{}).(Model)
	return model
}

type sessionRecorderKey struct{}
type resumeSessionKey struct{}

// WithSessionRecorder returns ctx asking a provider to report the ID of the
// CLI session it runs in, as soon as it is known, so the session can be
// resumed later.
func WithSessionRecorder(ctx context.Context, record func(id string)) context.Context {
	return context.WithValue(ctx, sessionRecorderKey{}, record)
}

// SessionRecorder returns the function set with WithSessionRecorder, or nil.
func SessionRecorder(ctx context.Context) func(id string) {
	record, _ := ctx.Value(sessionRecorderKey{}).(func(id string))
	return record
}

// WithResumeSession returns ctx asking a provider to continue the CLI
// session id, with everything it did so far, instead of starting a new one.
func WithResumeSession(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, resumeSessionKey{}, id)
}

// ResumeSession returns the session set with WithResumeSession, or "".
func ResumeSession(ctx context.Context) string {
	id, _ := ctx.Value(resumeSessionKey{}).(string)
	return id
}

// Provider generates the final text for a workflow step.
// Implementations should stop work when the context is canceled.
type Provider interface {
	Generate(ctx context.Context, prompt string) (string, error)
}

// StreamingProvider also reports text while it is generated. onText receives
// each new piece in order, on the calling goroutine; the returned text is the
// complete answer and may differ from the pieces (for example, trimmed).
type StreamingProvider interface {
	Provider
	GenerateStream(ctx context.Context, prompt string, onText func(string)) (string, error)
}

// ProviderKind categorizes how a provider executes work.
type ProviderKind string

const (
	ProviderKindCLI   ProviderKind = "cli"
	ProviderKindAPI   ProviderKind = "api"
	ProviderKindLocal ProviderKind = "local"
	ProviderKindShell ProviderKind = "shell"
)

// ProviderCapabilities describes optional features a provider supports.
type ProviderCapabilities struct {
	Streaming   bool `json:"streaming"`
	Workspace   bool `json:"workspace"`
	SessionAuth bool `json:"sessionAuth"`
	Resume      bool `json:"resume"`
}

// ProviderDescriptor is static metadata about a built-in or planned provider.
type ProviderDescriptor struct {
	ID                 string               `json:"id"`
	Name               string               `json:"name"`
	Kind               ProviderKind         `json:"kind"`
	Description        string               `json:"description"`
	DefaultConcurrency int                  `json:"defaultConcurrency"`
	Implemented        bool                 `json:"implemented"`
	Capabilities       ProviderCapabilities `json:"capabilities"`
}

// ProviderStatus reports the live availability of a provider on this machine.
type ProviderStatus struct {
	ProviderDescriptor
	Available bool   `json:"available"`
	Version   string `json:"version,omitempty"`
	Status    string `json:"status,omitempty"`
	Error     string `json:"error,omitempty"`
}

type envKey struct{}

// WithEnv returns ctx carrying extra environment variables for the commands
// a step starts: a provider profile's config folder, or the GitHub token of
// the account the run uses. Variables already on ctx are kept unless env
// sets them again.
func WithEnv(ctx context.Context, env map[string]string) context.Context {
	if len(env) == 0 {
		return ctx
	}
	merged := make(map[string]string, len(env))
	for key, value := range EnvOf(ctx) {
		merged[key] = value
	}
	for key, value := range env {
		merged[key] = value
	}
	return context.WithValue(ctx, envKey{}, merged)
}

// EnvOf returns the variables set with WithEnv, or nil. Callers must not
// change the map.
func EnvOf(ctx context.Context) map[string]string {
	env, _ := ctx.Value(envKey{}).(map[string]string)
	return env
}

// EnvList returns the variables set with WithEnv as KEY=value entries, ready
// to append to os.Environ().
func EnvList(ctx context.Context) []string {
	env := EnvOf(ctx)
	list := make([]string, 0, len(env))
	for key, value := range env {
		list = append(list, key+"="+value)
	}
	return list
}

type profileKey struct{}

// WithProfileName returns ctx naming the provider profile a step runs as, so
// limits apply per account.
func WithProfileName(ctx context.Context, name string) context.Context {
	return context.WithValue(ctx, profileKey{}, name)
}

// ProfileName returns the name set with WithProfileName, or "".
func ProfileName(ctx context.Context) string {
	name, _ := ctx.Value(profileKey{}).(string)
	return name
}

// ProfileStatus reports whether a provider CLI is signed in under a profile.
type ProfileStatus struct {
	Available bool   `json:"available"`
	Version   string `json:"version,omitempty"`
	Status    string `json:"status,omitempty"`
	Error     string `json:"error,omitempty"`
	// SignIn is the terminal command that signs the CLI in under the profile.
	SignIn string `json:"signIn,omitempty"`
}

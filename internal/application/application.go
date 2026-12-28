// Package application is the composition root: it wires adapters to the
// domain services and runs the selected mode.
package application

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"runfoundry/config"
	"runfoundry/internal/adapters/aiprovider"
	database_provider "runfoundry/internal/adapters/database/provider"
	"runfoundry/internal/adapters/github"
	apphttp "runfoundry/internal/adapters/http"
	"runfoundry/internal/adapters/http/handler"
	"runfoundry/internal/adapters/jira"
	"runfoundry/internal/adapters/library"
	"runfoundry/internal/adapters/localsession"
	"runfoundry/internal/adapters/metrics"
	"runfoundry/internal/adapters/profiles"
	"runfoundry/internal/adapters/repository"
	"runfoundry/internal/adapters/shell"
	"runfoundry/internal/adapters/signal"
	"runfoundry/internal/adapters/yaml"
	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
	"runfoundry/internal/domain/services"
	"runfoundry/web"
	"runfoundry/workflows"
)

// shutdownTimeout bounds how long in-flight HTTP requests get to finish.
const shutdownTimeout = 5 * time.Second

// Run executes the mode selected by cfg until it finishes or ctx is canceled.
func Run(ctx context.Context, cfg config.Config, stdin io.Reader, stdout io.Writer) error {
	switch {
	case cfg.Command == config.CommandUsers:
		return usersCommand(ctx, cfg, stdin, stdout)
	case cfg.CheckProviders:
		return checkProviders(ctx, stdout)
	case cfg.Provider != "":
		return runOnce(ctx, cfg.Provider, cfg.FullAccess, cfg.Timeout, stdin, stdout)
	default:
		return serve(ctx, cfg, stdout)
	}
}

func serve(ctx context.Context, cfg config.Config, out io.Writer) (err error) {
	base, err := workflowBase(cfg.WorkflowsDir)
	if err != nil {
		return err
	}
	editsDir := filepath.Join(cfg.WorkflowsDir, ".edits")
	if cfg.WorkflowsDir == "" {
		configDir, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		editsDir = resolveCompatDir(
			filepath.Join(configDir, "runfoundry", "workflow-edits"),
			filepath.Join(configDir, "ai-workflow-runner", "workflow-edits"),
		)
	}

	// The user's skills and scripts, for agent steps.
	configDir, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	skillsAndScripts := library.New(resolveCompatDir(
		filepath.Join(configDir, "runfoundry", "library"),
		filepath.Join(configDir, "ai-workflow-runner", "library"),
	))

	// Provider profiles: other accounts the AI CLIs can run as.
	profileStore := profiles.New(filepath.Join(resolveCompatDir(
		filepath.Join(configDir, "runfoundry"),
		filepath.Join(configDir, "ai-workflow-runner"),
	), "profiles.json"))
	profileService := services.NewProfileService(profileStore, aiprovider.IDs)

	// database
	database, err := database_provider.NewPostgresClient(ctx, cfg.EffectiveDatabase(), databaseSchema(cfg.Live))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, database.Close()) }()

	// Authentication mode. Multi-user mode never falls back to the legacy
	// credentials, whatever happens to the database or configuration.
	authToken := cfg.EffectiveAuthToken()
	authMode, err := cfg.ResolvedAuthMode(authToken)
	if err != nil {
		return err
	}
	var identity *services.IdentityService
	if authMode == config.AuthModeMultiUser {
		if identity, err = newIdentityService(repository.NewIdentityRepository(database.DB)); err != nil {
			return err
		}
		if authToken != "" {
			slog.Warn("multi-user mode ignores the shared auth token; use personal access tokens instead")
		}
	}

	// repository & service
	runRepository := repository.NewRunRepository(database.DB)
	providerLimits := make(map[string]int)
	for _, desc := range aiprovider.Catalog() {
		if desc.Implemented && desc.DefaultConcurrency > 0 {
			providerLimits[desc.ID] = desc.DefaultConcurrency
		}
	}
	runner := services.NewRunner(providers(cfg.Live, cfg.FullAccess)).WithProviderLimits(providerLimits)
	// GitHub steps and the picker use the signed-in gh CLI. Demo mode reads
	// from GitHub but creates no issues or pull requests.
	var gh ports.GitHub = github.New()
	if !cfg.Live {
		gh = github.DryRun{GitHub: gh}
	}
	// Run workflow steps find the workflows they run in the catalog, which is
	// created below; runs start only after it exists.
	// Jira steps and the run form use JIRA_URL, JIRA_EMAIL and JIRA_API_TOKEN.
	// Demo mode reads from Jira but creates no issues or comments.
	var jiraClient ports.Jira = jira.FromEnv()
	if !cfg.Live {
		jiraClient = jira.DryRun{Jira: jiraClient}
	}
	signalClient := signalPort(cfg)
	var workflowService *services.WorkflowService
	runOptions := []services.RunOption{
		// Supervise mode's AI diagnosis reads untrusted failure evidence:
		// it always runs on the sandboxed, read-only providers (no workspace,
		// so Claude has no tools), never on full-access ones.
		services.WithDiagnosisRunner(services.NewRunner(providers(cfg.Live, false))),
		services.WithMaxParallel(cfg.MaxParallel), services.WithGitHub(gh), services.WithJira(jiraClient),
		services.WithSignal(signalClient), services.WithSignalLiveWrites(cfg.Live), services.WithSignalAttachments(cfg.SignalAttachmentsDir),
		services.WithWorkflows(func(id string) (entity.Definition, bool) { return workflowService.Lookup(id) }),
		services.WithLibrary(skillsAndScripts),
		// Step checks run on this machine in the run's folder.
		services.WithCommands(shell.Runner{}),
		// Agents end with STEP_STATUS, so unfinished work fails the step.
		services.WithStepStatus(),
		services.WithDefaultSupervisor(),
		services.WithProfiles(profileStore),
	}
	var chatOptions []services.ChatOption
	// Live runs and chats get short AI-written titles; demo providers would
	// only return sample text.
	// A live run without a chosen workspace gets a kept folder of its own (a
	// clone of its GitHub repository, if any) instead of a temporary folder
	// per step: agent work is never deleted, and Retry or Continue pick it up.
	if cfg.Live {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		runsDir := resolveCompatDir(
			filepath.Join(home, "runfoundry", "runs"),
			filepath.Join(home, "ai-workflow-runner", "runs"),
		)
		runOptions = append(runOptions, services.WithRunFolders(runsDir),
			services.WithToolsDir(filepath.Join(filepath.Dir(runsDir), "tools")))
	}
	if cfg.Live {
		titler := services.NewTitler(runner)
		runOptions = append(runOptions, services.WithTitler(titler))
		chatOptions = append(chatOptions, services.WithChatTitler(titler))
	}
	runService, err := services.NewRunService(runner, runRepository, slog.Default(), runOptions...)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, runService.Close()) }()
	workflowService, err = services.NewWorkflowService(yaml.NewRepository(base, editsDir), runService.ValidateWith)
	if err != nil {
		return err
	}
	chatService, err := services.NewChatService(runner, repository.NewChatRepository(database.DB), chatOptions...)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, chatService.Close()) }()
	runManagers := services.AuthenticatedRunManagers
	if identity != nil {
		runManagers = services.IndividualRunManagers
	}
	features, err := newModelFeatures(ctx, database.DB, configDir, cfg.Live, runService, runManagers)
	if err != nil {
		return err
	}
	defer features.supervision.Close()
	// Supervise mode (policy-driven supervised execution) is on unless
	// RUNFOUNDRY_SUPERVISE_MODE=off; turning it off leaves supervised runs'
	// state and scheduled work stored for when it is on again.
	var executions ports.SupervisedExecutionService
	supervisionMetrics := metrics.NewSupervision()
	if superviseModeEnabled() {
		options := services.SupervisedExecutionOptions{Workflow: workflowService.Get, Logger: slog.Default(),
			Capabilities: supervisionCapabilities(cfg.Live, cfg.FullAccess, os.Getenv(EnvSupervisionCapabilities)),
			Metrics:      supervisionMetrics, Authorize: runManagers}
		if identity != nil {
			// Scheduled retries run only while their initiator may retry.
			options.Reauthorize = identity.AuthorizeInitiator
		}
		// Hybrid policies diagnose with the AI supervisor's provider.
		if diagnoser, ok := runService.(ports.FailureDiagnoser); ok {
			options.Diagnoser = diagnoser
		}
		// pr.* and ci.* come from read-only gh pr view calls.
		if status, ok := gh.(ports.PullRequestStatus); ok {
			options.PullRequests = status
		}
		executionService := services.NewSupervisedExecutionService(runService, repository.NewSupervisedExecutionRepository(database.DB), options)
		if err := executionService.Start(ctx); err != nil {
			return fmt.Errorf("recover supervised executions: %w", err)
		}
		defer executionService.Close()
		executions = executionService
	}

	// The natively managed service takes its token only from its secrets
	// file; otherwise -auth-token, then RUNFOUNDRY_AUTH_TOKEN. Multi-user
	// mode authenticates every request itself.
	exposureCredential := authToken
	if identity != nil {
		exposureCredential = "individual accounts"
	}
	if err := config.CheckExposure(cfg.Bind, cfg.Live, cfg.FullAccess, exposureCredential); err != nil {
		return err
	}
	// Without a token, the local OS user's browser signs in with a key only
	// they can read (runfoundry open prints the link).
	var sessionKey []byte
	if authToken == "" && identity == nil {
		keyPath, err := localsession.KeyPath()
		if err != nil {
			return err
		}
		if sessionKey, err = localsession.LoadOrCreateKey(keyPath); err != nil {
			return fmt.Errorf("local session key: %w", err)
		}
	}
	if identity != nil && !config.IsLoopback(cfg.Bind) {
		slog.Warn("multi-user mode on a non-loopback address: serve it behind HTTPS (session cookies are Secure for remote clients)", "bind", cfg.Bind)
	}
	if cfg.Bind != "" && cfg.Bind != "127.0.0.1" && cfg.Bind != "localhost" && authToken == "" && identity == nil {
		slog.Warn("RunFoundry is binding to a non-loopback address without an auth token; set -auth-token or RUNFOUNDRY_AUTH_TOKEN", "bind", cfg.Bind)
	}

	// HTTP server
	var identityPort ports.IdentityService // a nil *IdentityService must stay a nil interface
	if identity != nil {
		identityPort = identity
	}
	httpServer, err := apphttp.NewServerOn(cfg.Bind, cfg.Port, handler.Options{
		Runs: runService, Workflows: workflowService, DraftAgent: runner.RunStep, Chats: chatService, Library: skillsAndScripts, GitHub: gh, Jira: jiraClient, Signal: signalClient, Live: cfg.Live, AuthToken: authToken, LocalSessionKey: sessionKey, UI: web.Dist(),
		Profiles: profileService,
		Models:   features.catalog, Preferences: features.preferences, Supervision: features.supervision, Executions: executions,
		SupervisionMetrics: supervisionMetrics, Metrics: supervisionMetrics.Handler(), AuthMode: entity.AuthMode(authMode), Identity: identityPort,
		FullAccess: cfg.Live && cfg.FullAccess,
		ProfileStatus: func(ctx context.Context, profile entity.ProviderProfile) ports.ProfileStatus {
			return aiprovider.CheckProfile(ctx, profile, cfg.Live)
		},
	})
	if err != nil {
		return err
	}
	mode := "demo providers"
	if cfg.Live {
		mode = "live providers"
	}
	if cfg.Live && cfg.FullAccess {
		mode = "live providers, FULL ACCESS: agents can edit files and run any command"
	}
	fmt.Fprintf(out, "RunFoundry (Jenkins for the AI agent era) at http://%s (%s)\n", httpServer.Addr(), mode)
	if cfg.Ready != nil {
		cfg.Ready(httpServer.Addr())
	}

	serverErr := make(chan error, 1)
	go func() { serverErr <- httpServer.Start() }()
	select {
	case err := <-serverErr:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		return httpServer.Shutdown(shutdownCtx)
	}
}

// signalPort returns the Signal client for Signal steps and the
// Integrations page. It never contacts the daemon, so an unreachable or
// misconfigured daemon affects only Signal. Demo mode reads groups but sends
// nothing.
func signalPort(cfg config.Config) ports.Signal {
	var client ports.Signal = signal.New(cfg.SignalURL, cfg.SignalAccount)
	if cfg.SignalURL != "" {
		if err := client.Configured(); err != nil {
			slog.Warn("Signal is configured but unusable; Signal steps will fail until it is fixed", "error", err)
		}
	}
	if !cfg.Live {
		client = signal.DryRun{Signal: client}
	}
	return client
}

// workflowBase returns the read-only workflows: the -workflows directory when
// set, otherwise the bundled ones.
func workflowBase(directory string) (fs.FS, error) {
	if directory == "" {
		return workflows.Bundled, nil
	}
	files := os.DirFS(directory)
	if _, err := fs.ReadDir(files, "."); err != nil {
		return nil, err
	}
	return files, nil
}

// resolveCompatDir prefers preferred, but falls back to legacy if legacy
// already exists on disk and preferred does not yet exist.
func resolveCompatDir(preferred, legacy string) string {
	if _, err := os.Stat(preferred); err == nil {
		return preferred
	}
	if _, err := os.Stat(legacy); err == nil {
		return legacy
	}
	return preferred
}

// EnvSuperviseMode turns supervise mode off when set to "off" (or "false",
// "0").
const EnvSuperviseMode = "RUNFOUNDRY_SUPERVISE_MODE"

// EnvSupervisionCapabilities lists the correction capabilities supervise
// mode may grant ("auto_fix,metadata_fix", or "none"). Unset grants both,
// except with live full-access providers, which get none whatever it
// says: their agents run without a sandbox, so a correction's limits could
// not be enforced independently. conflict_resolution is never granted.
const EnvSupervisionCapabilities = "RUNFOUNDRY_SUPERVISION_CAPABILITIES"

func supervisionCapabilities(live, fullAccess bool, setting string) []string {
	if live && fullAccess {
		return nil
	}
	setting = strings.TrimSpace(setting)
	if setting == "" {
		return []string{entity.CapabilityAutoFix, entity.CapabilityMetadataFix}
	}
	var granted []string
	for _, capability := range strings.Split(setting, ",") {
		capability = strings.TrimSpace(capability)
		if (capability == entity.CapabilityAutoFix || capability == entity.CapabilityMetadataFix) && !slices.Contains(granted, capability) {
			granted = append(granted, capability)
		}
	}
	return granted
}

func superviseModeEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(EnvSuperviseMode))) {
	case "off", "false", "0", "no":
		return false
	}
	return true
}

// databaseSchema keeps demo and live history apart in the same database.
func databaseSchema(live bool) string {
	if live {
		return "live"
	}
	return "demo"
}

func providers(live, fullAccess bool) map[string]ports.Provider {
	if !live {
		return aiprovider.DemoProviders()
	}
	result := make(map[string]ports.Provider)
	for id, provider := range aiprovider.CLIProviders(fullAccess) {
		result[id] = aiprovider.Checked{Provider: provider, ID: id}
	}
	return result
}

func runOnce(ctx context.Context, provider string, fullAccess bool, timeout time.Duration, input io.Reader, output io.Writer) error {
	providers := make(map[string]ports.Provider)
	for id, cli := range aiprovider.CLIProviders(fullAccess) {
		providers[id] = cli
	}
	if _, ok := providers[provider]; !ok {
		return fmt.Errorf("unknown provider %q, choose codex, claude, or antigravity", provider)
	}
	prompt, err := io.ReadAll(io.LimitReader(input, entity.MaxPromptBytes+1))
	if err != nil {
		return fmt.Errorf("read prompt: %w", err)
	}
	if len(prompt) > entity.MaxPromptBytes {
		return fmt.Errorf("prompt exceeds %d bytes", entity.MaxPromptBytes)
	}
	if strings.TrimSpace(string(prompt)) == "" {
		return fmt.Errorf("provide a non-empty prompt on stdin")
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	result, err := services.NewRunner(providers).RunStep(ctx, provider, string(prompt))
	if err != nil {
		return fmt.Errorf("%s step failed: %w", provider, err)
	}
	_, err = io.WriteString(output, result)
	return err
}

func checkProviders(ctx context.Context, out io.Writer) error {
	providers := aiprovider.CLIProviders(false)
	var failed []string
	for _, id := range aiprovider.IDs {
		checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		version, status, err := providers[id].Check(checkCtx)
		cancel()
		if err != nil {
			fmt.Fprintf(out, "%s %s: %v", id, version, err)
			if status != "" {
				fmt.Fprintf(out, " (%s)", status)
			}
			fmt.Fprintln(out)
			failed = append(failed, id)
			continue
		}
		fmt.Fprintf(out, "%s %s: %s\n", id, version, status)
	}
	if len(failed) > 0 {
		return fmt.Errorf("provider checks failed for %s", strings.Join(failed, ", "))
	}
	return nil
}

// Package application is the composition root: it wires adapters to the
// domain services and runs the selected mode.
package application

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ai-workflow-runner/config"
	"ai-workflow-runner/internal/adapters/aiprovider"
	database_provider "ai-workflow-runner/internal/adapters/database/provider"
	apphttp "ai-workflow-runner/internal/adapters/http"
	"ai-workflow-runner/internal/adapters/http/handler"
	"ai-workflow-runner/internal/adapters/repository"
	"ai-workflow-runner/internal/adapters/yaml"
	"ai-workflow-runner/internal/domain/entity"
	"ai-workflow-runner/internal/domain/ports"
	"ai-workflow-runner/internal/domain/services"
	"ai-workflow-runner/web"
	"ai-workflow-runner/workflows"
)

// shutdownTimeout bounds how long in-flight HTTP requests get to finish.
const shutdownTimeout = 5 * time.Second

// Run executes the mode selected by cfg until it finishes or ctx is canceled.
func Run(ctx context.Context, cfg config.Config, stdin io.Reader, stdout io.Writer) error {
	switch {
	case cfg.CheckProviders:
		return checkProviders(ctx, stdout)
	case cfg.Provider != "":
		return runOnce(ctx, cfg.Provider, cfg.Timeout, stdin, stdout)
	default:
		return serve(ctx, cfg, stdout)
	}
}

func serve(ctx context.Context, cfg config.Config, out io.Writer) (err error) {
	definitions, err := loadDefinitions(cfg.WorkflowsDir)
	if err != nil {
		return err
	}

	workflowDirectory := cfg.WorkflowsDir
	if workflowDirectory == "" {
		configDirectory, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		workflowDirectory = filepath.Join(configDirectory, "ai-workflow-runner", "workflows")
		if _, err := os.Stat(workflowDirectory); err == nil {
			custom, err := loadDefinitions(workflowDirectory)
			if err != nil {
				return err
			}
			for id, definition := range custom {
				if _, exists := definitions[id]; exists {
					return fmt.Errorf("duplicate workflow ID %q", id)
				}
				definitions[id] = definition
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}

	// database
	database, err := database_provider.NewPostgresClient(ctx, databaseURL(cfg.Database), databaseSchema(cfg.Live))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, database.Close()) }()

	// repository & service
	runRepository := repository.NewRunRepository(database.DB)
	runService, err := services.NewRunService(services.NewRunner(providers(cfg.Live)), runRepository)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, runService.Close()) }()
	for _, definition := range definitions {
		if err := runService.Validate(definition); err != nil {
			return fmt.Errorf("workflow %q: %w", definition.ID, err)
		}
	}
	chatService, err := services.NewChatService(services.NewRunner(providers(cfg.Live)), repository.NewChatRepository(database.DB))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, chatService.Close()) }()

	// HTTP server
	httpServer, err := apphttp.NewServer(cfg.Port, handler.Options{
		Runs: runService, Definitions: definitions, SaveWorkflow: func(definition entity.Definition) error {
			return yaml.Save(workflowDirectory, definition)
		}, Chats: chatService, Live: cfg.Live, UI: web.Dist(),
	})
	if err != nil {
		return err
	}
	mode := "demo providers"
	if cfg.Live {
		mode = "live providers"
	}
	fmt.Fprintf(out, "AI Workflow Runner at http://%s (%s)\n", httpServer.Addr(), mode)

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

func loadDefinitions(directory string) (map[string]entity.Definition, error) {
	var files fs.FS = workflows.Bundled
	if directory != "" {
		files = os.DirFS(directory)
		if _, err := fs.ReadDir(files, "."); err != nil {
			return nil, err
		}
	}
	return yaml.Load(files)
}

// defaultDatabaseURL is used when neither -db nor DATABASE_URL is set.
const defaultDatabaseURL = "postgres://localhost:5432/ai_workflow_runner?sslmode=disable"

func databaseURL(flag string) string {
	if flag != "" {
		return flag
	}
	if env := os.Getenv("DATABASE_URL"); env != "" {
		return env
	}
	return defaultDatabaseURL
}

// databaseSchema keeps demo and live history apart in the same database.
func databaseSchema(live bool) string {
	if live {
		return "live"
	}
	return "demo"
}

func providers(live bool) map[string]ports.Provider {
	if !live {
		return aiprovider.DemoProviders()
	}
	result := make(map[string]ports.Provider)
	for id, provider := range aiprovider.CLIProviders() {
		result[id] = aiprovider.Checked{Provider: provider, ID: id}
	}
	return result
}

func runOnce(ctx context.Context, provider string, timeout time.Duration, input io.Reader, output io.Writer) error {
	providers := make(map[string]ports.Provider)
	for id, cli := range aiprovider.CLIProviders() {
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
	providers := aiprovider.CLIProviders()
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

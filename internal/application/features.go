package application

import (
	"context"
	"database/sql"
	"log/slog"
	"path/filepath"

	"runfoundry/internal/adapters/aiprovider"
	"runfoundry/internal/adapters/repository"
	"runfoundry/internal/domain/ports"
	"runfoundry/internal/domain/services"
)

// modelFeatures are the model catalog, model preferences and run
// supervision services.
type modelFeatures struct {
	catalog     *services.ModelCatalogService
	preferences *services.ModelPreferenceService
	supervision *services.SupervisionService
}

// newModelFeatures wires the model catalog (configDir/runfoundry/models.json
// when present, else the built-in catalog), preferences and supervision,
// and settles supervision sessions a previous process left open.
func newModelFeatures(ctx context.Context, db *sql.DB, configDir string, live bool, runs ports.RunService, managers services.RunAuthorizer) (*modelFeatures, error) {
	models, err := aiprovider.LoadModels(filepath.Join(configDir, "runfoundry", "models.json"))
	if err != nil {
		return nil, err
	}
	catalog := services.NewModelCatalog(models, providerAvailability(live), 0)
	supervision := services.NewSupervisionService(runs, repository.NewSupervisionRepository(db),
		managers, slog.Default())
	if err := supervision.Recover(ctx); err != nil {
		supervision.Close()
		return nil, err
	}
	// Check the providers once in the background so the first model list
	// is served from the cache.
	go catalog.Models(context.WithoutCancel(ctx))
	return &modelFeatures{
		catalog:     catalog,
		preferences: services.NewModelPreferenceService(catalog, repository.NewPreferenceRepository(db)),
		supervision: supervision,
	}, nil
}

// providerAvailability checks the provider CLIs (installed and signed in)
// in live mode; demo providers are always available.
func providerAvailability(live bool) services.ProviderAvailability {
	return func(ctx context.Context) (map[string]bool, map[string]string) {
		available, reasons := make(map[string]bool), make(map[string]string)
		for _, status := range aiprovider.CheckCatalog(ctx, live) {
			if !status.Implemented {
				continue
			}
			available[status.ID] = status.Available
			if !status.Available {
				reasons[status.ID] = "The " + status.Name + " CLI is not installed or not signed in; run runfoundry -check-providers for details."
			}
		}
		return available, reasons
	}
}

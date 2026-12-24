package services

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

// ProviderAvailability reports which providers can run now and, for the
// others, why not.
type ProviderAvailability func(ctx context.Context) (available map[string]bool, reasons map[string]string)

// DefaultModelCacheTTL is how long provider availability checks are reused,
// so opening the model selector never starts provider processes.
const DefaultModelCacheTTL = 5 * time.Minute

// ModelCatalogService serves the configured models with cached provider
// availability.
type ModelCatalogService struct {
	models []entity.AIModel
	check  ProviderAvailability
	ttl    time.Duration
	now    func() time.Time

	mu        sync.Mutex
	checked   time.Time
	available map[string]bool
	reasons   map[string]string
}

// NewModelCatalog returns a catalog of models whose availability check
// results are kept for ttl (DefaultModelCacheTTL when ttl <= 0).
func NewModelCatalog(models []entity.AIModel, check ProviderAvailability, ttl time.Duration) *ModelCatalogService {
	if ttl <= 0 {
		ttl = DefaultModelCacheTTL
	}
	return &ModelCatalogService{models: slices.Clone(models), check: check, ttl: ttl, now: time.Now}
}

var _ ports.ModelCatalog = (*ModelCatalogService)(nil)

// Refresh drops the cached availability so the next call checks again.
func (c *ModelCatalogService) Refresh() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.checked = time.Time{}
}

func (c *ModelCatalogService) availability(ctx context.Context) (map[string]bool, map[string]string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.available == nil || c.now().Sub(c.checked) >= c.ttl {
		c.available, c.reasons = c.check(ctx)
		c.checked = c.now()
	}
	return c.available, c.reasons
}

// Models implements ports.ModelCatalog.
func (c *ModelCatalogService) Models(ctx context.Context) ([]entity.AIModel, error) {
	available, reasons := c.availability(ctx)
	models := make([]entity.AIModel, len(c.models))
	for i, model := range c.models {
		model.Capabilities = slices.Clone(model.Capabilities)
		model.Available = available[model.Provider]
		if !model.Available {
			model.UnavailableReason = reasons[model.Provider]
			if model.UnavailableReason == "" {
				model.UnavailableReason = fmt.Sprintf("The %s provider is not available.", model.Provider)
			}
		}
		models[i] = model
	}
	return models, nil
}

// Lookup implements ports.ModelCatalog.
func (c *ModelCatalogService) Lookup(ctx context.Context, id string) (entity.AIModel, error) {
	models, err := c.Models(ctx)
	if err != nil {
		return entity.AIModel{}, err
	}
	for _, model := range models {
		if model.ID == id {
			return model, nil
		}
	}
	return entity.AIModel{}, fmt.Errorf("%w: %q", entity.ErrInvalidModel, id)
}

// ModelPreferenceService implements ports.ModelPreferenceService.
type ModelPreferenceService struct {
	catalog     ports.ModelCatalog
	preferences ports.PreferenceRepository
}

// NewModelPreferenceService validates preferences against catalog.
func NewModelPreferenceService(catalog ports.ModelCatalog, preferences ports.PreferenceRepository) *ModelPreferenceService {
	return &ModelPreferenceService{catalog: catalog, preferences: preferences}
}

var _ ports.ModelPreferenceService = (*ModelPreferenceService)(nil)

func checkPrincipal(principal string) error {
	if !entity.ValidPrincipalID(principal) {
		return entity.ErrUnauthenticated
	}
	return nil
}

// Get implements ports.ModelPreferenceService.
func (s *ModelPreferenceService) Get(ctx context.Context, principal string) (entity.ModelPreference, error) {
	if err := checkPrincipal(principal); err != nil {
		return entity.ModelPreference{}, err
	}
	preference, found, err := s.preferences.ModelPreference(ctx, principal)
	if err != nil || !found {
		return entity.ModelPreference{PrincipalID: principal}, err
	}
	return preference, nil
}

// usable returns the model when it is known, available and runs workflows.
func (s *ModelPreferenceService) usable(ctx context.Context, id string) (entity.AIModel, error) {
	if !entity.ValidModelID(id) {
		return entity.AIModel{}, fmt.Errorf("%w: %q", entity.ErrInvalidModel, id)
	}
	model, err := s.catalog.Lookup(ctx, id)
	if err != nil {
		return entity.AIModel{}, err
	}
	if !model.Available {
		return model, fmt.Errorf("%w: %s", entity.ErrModelUnavailable, model.UnavailableReason)
	}
	if !slices.Contains(model.Capabilities, entity.ModelCapabilityRun) {
		return model, fmt.Errorf("%w: %s cannot run workflow steps", entity.ErrModelIncompatible, model.Name)
	}
	return model, nil
}

// Set implements ports.ModelPreferenceService.
func (s *ModelPreferenceService) Set(ctx context.Context, principal, modelID string) (entity.ModelPreference, error) {
	if err := checkPrincipal(principal); err != nil {
		return entity.ModelPreference{}, err
	}
	if _, err := s.usable(ctx, modelID); err != nil {
		return entity.ModelPreference{}, err
	}
	return s.preferences.SetModelPreference(ctx, principal, modelID)
}

// Clear implements ports.ModelPreferenceService.
func (s *ModelPreferenceService) Clear(ctx context.Context, principal string) error {
	if err := checkPrincipal(principal); err != nil {
		return err
	}
	return s.preferences.ClearModelPreference(ctx, principal)
}

// Resolve implements ports.ModelPreferenceService.
func (s *ModelPreferenceService) Resolve(ctx context.Context, principal, explicitID string) (*entity.ModelSelection, error) {
	id, explicit := explicitID, explicitID != ""
	if !explicit {
		if principal == "" {
			// Nobody signed in: there is no saved model to use.
			return nil, nil
		}
		preference, err := s.Get(ctx, principal)
		if err != nil {
			return nil, err
		}
		if preference.ModelID == "" {
			return nil, nil
		}
		id = preference.ModelID
	}
	model, err := s.usable(ctx, id)
	if err != nil {
		if !explicit {
			return nil, fmt.Errorf("your saved model %q cannot be used (%w); choose another model or \"Use workflow defaults\"", id, err)
		}
		return nil, err
	}
	return &entity.ModelSelection{ID: model.ID, Provider: model.Provider, ProviderModel: model.ProviderModel, Explicit: explicit}, nil
}

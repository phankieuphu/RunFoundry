package aiprovider

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"

	"runfoundry/internal/domain/entity"
)

// providerModelName is what a CLI's --model flag may receive: no spaces,
// no leading dash, so it can never be read as another flag.
var providerModelName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/\[\]-]{0,99}$`)

// DefaultModels is the built-in model catalog. Claude Code accepts the
// aliases opus, sonnet and haiku for the newest model of each family; Codex
// and Antigravity run their CLI's configured default model.
func DefaultModels() []entity.AIModel {
	run := []string{entity.ModelCapabilityRun}
	return []entity.AIModel{
		{ID: "claude:opus", Name: "Claude Opus", Provider: "claude", ProviderModel: "opus", IsDefault: true, Capabilities: run},
		{ID: "claude:sonnet", Name: "Claude Sonnet", Provider: "claude", ProviderModel: "sonnet", Capabilities: run},
		{ID: "claude:haiku", Name: "Claude Haiku", Provider: "claude", ProviderModel: "haiku", Capabilities: run},
		{ID: "codex:default", Name: "Codex (CLI default model)", Provider: "codex", Capabilities: run},
		{ID: "antigravity:default", Name: "Antigravity (CLI default model)", Provider: "antigravity", Capabilities: run},
	}
}

// modelFileEntry is one model in a models.json catalog file.
type modelFileEntry struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Provider      string   `json:"provider"`
	ProviderModel string   `json:"providerModel"`
	IsDefault     bool     `json:"isDefault"`
	Capabilities  []string `json:"capabilities"`
}

// LoadModels reads a model catalog file: {"models": [...]}. A missing file
// returns DefaultModels. Entries must use a known provider, an ID of the
// form "<provider>:<name>" and a provider model the CLI flag accepts.
func LoadModels(path string) ([]entity.AIModel, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return DefaultModels(), nil
	}
	if err != nil {
		return nil, fmt.Errorf("read model catalog: %w", err)
	}
	var file struct {
		Models []modelFileEntry `json:"models"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("parse model catalog %s: %w", path, err)
	}
	models := make([]entity.AIModel, 0, len(file.Models))
	for _, entry := range file.Models {
		caps := entry.Capabilities
		if len(caps) == 0 {
			caps = []string{entity.ModelCapabilityRun}
		}
		models = append(models, entity.AIModel{ID: entry.ID, Name: entry.Name, Provider: entry.Provider,
			ProviderModel: entry.ProviderModel, IsDefault: entry.IsDefault, Capabilities: caps})
	}
	if err := ValidateModels(models); err != nil {
		return nil, fmt.Errorf("model catalog %s: %w", path, err)
	}
	return models, nil
}

// ValidateModels checks a catalog: unique well-formed IDs, implemented
// providers, safe provider model names and at most one default.
func ValidateModels(models []entity.AIModel) error {
	seen := make(map[string]bool)
	defaults := 0
	for _, model := range models {
		if !entity.ValidModelID(model.ID) {
			return fmt.Errorf("invalid model id %q", model.ID)
		}
		if seen[model.ID] {
			return fmt.Errorf("duplicate model id %q", model.ID)
		}
		seen[model.ID] = true
		if !slices.Contains(IDs, model.Provider) {
			return fmt.Errorf("model %q uses unknown provider %q", model.ID, model.Provider)
		}
		if !strings.HasPrefix(model.ID, model.Provider+":") {
			return fmt.Errorf("model id %q must start with %q", model.ID, model.Provider+":")
		}
		if model.ProviderModel != "" && !providerModelName.MatchString(model.ProviderModel) {
			return fmt.Errorf("model %q has an invalid provider model %q", model.ID, model.ProviderModel)
		}
		if model.Name == "" || len(model.Name) > 100 {
			return fmt.Errorf("model %q needs a name of at most 100 bytes", model.ID)
		}
		for _, capability := range model.Capabilities {
			if capability != entity.ModelCapabilityRun && capability != entity.ModelCapabilityChat {
				return fmt.Errorf("model %q has unknown capability %q", model.ID, capability)
			}
		}
		if model.IsDefault {
			defaults++
		}
	}
	if defaults > 1 {
		return errors.New("at most one model may be the default")
	}
	return nil
}

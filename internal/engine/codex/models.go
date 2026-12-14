package codex

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/zhouyg1992/nectar/internal/engine"
)

type richModelCatalog struct {
	Models []richModelEntry `json:"models"`
}

type richModelEntry struct {
	Slug          string `json:"slug"`
	DisplayName   string `json:"display_name"`
	Description   string `json:"description"`
	ContextWindow int    `json:"context_window"`
}

// SupportedEfforts returns the reasoning effort levels accepted by Codex.
func (a *Adapter) SupportedEfforts() []string {
	return []string{"none", "minimal", "low", "medium", "high", "xhigh"}
}

// ResolveContextWindow resolves the context window for model using Codex's
// model catalog.
func (a *Adapter) ResolveContextWindow(model string) int {
	return ResolveContextWindow(model, 0)
}

// ListModels returns models declared in Codex's configured model catalog or
// models_cache.json, if present.
func (a *Adapter) ListModels(_ context.Context) ([]engine.ModelInfo, error) {
	return listCodexModels(ResolveModel(a.cfg.Model))
}

// SupportedEfforts returns the reasoning effort levels accepted by Codex.
func (a *AppServerAdapter) SupportedEfforts() []string {
	return []string{"none", "minimal", "low", "medium", "high", "xhigh"}
}

// ResolveContextWindow resolves the context window for model using Codex's
// model catalog.
func (a *AppServerAdapter) ResolveContextWindow(model string) int {
	return ResolveContextWindow(model, 0)
}

// ListModels returns models declared in Codex's configured model catalog or
// models_cache.json, if present.
func (a *AppServerAdapter) ListModels(_ context.Context) ([]engine.ModelInfo, error) {
	return listCodexModels(ResolveModel(a.cfg.Model))
}

func listCodexModels(defaultModel string) ([]engine.ModelInfo, error) {
	home := codexHome()
	if home == "" {
		return nil, nil
	}

	var cfg codexConfig
	_, _ = toml.DecodeFile(filepath.Join(home, "config.toml"), &cfg)

	catalogPath := strings.TrimSpace(cfg.ModelCatalogJSON)
	if catalogPath != "" {
		catalogPath = expandHome(catalogPath)
		if !filepath.IsAbs(catalogPath) {
			catalogPath = filepath.Join(home, catalogPath)
		}
	} else {
		candidate := filepath.Join(home, "models_cache.json")
		if _, err := os.Stat(candidate); err == nil {
			catalogPath = candidate
		}
	}
	if catalogPath == "" {
		return nil, nil
	}

	data, err := os.ReadFile(catalogPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var catalog richModelCatalog
	if err := json.Unmarshal(data, &catalog); err != nil {
		return nil, err
	}

	models := make([]engine.ModelInfo, 0, len(catalog.Models))
	for _, entry := range catalog.Models {
		slug := strings.TrimSpace(entry.Slug)
		if slug == "" {
			continue
		}
		models = append(models, engine.ModelInfo{
			ID:          slug,
			DisplayName: strings.TrimSpace(entry.DisplayName),
			Description: strings.TrimSpace(entry.Description),
			IsDefault:   defaultModel != "" && strings.EqualFold(slug, defaultModel),
		})
	}
	return models, nil
}

var (
	_ engine.ModelProvider         = (*Adapter)(nil)
	_ engine.EffortProvider        = (*Adapter)(nil)
	_ engine.ContextWindowResolver = (*Adapter)(nil)
	_ engine.ModelProvider         = (*AppServerAdapter)(nil)
	_ engine.EffortProvider        = (*AppServerAdapter)(nil)
	_ engine.ContextWindowResolver = (*AppServerAdapter)(nil)
)

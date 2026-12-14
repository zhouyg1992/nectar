package claude

import (
	"context"
	"strings"

	"github.com/zhouyg1992/nectar/internal/engine"
)

var defaultClaudeModels = []engine.ModelInfo{
	{ID: "sonnet", DisplayName: "Claude Sonnet"},
	{ID: "opus", DisplayName: "Claude Opus"},
	{ID: "haiku", DisplayName: "Claude Haiku"},
}

// SupportedEfforts returns the effort levels accepted by `claude --effort`.
func (a *Adapter) SupportedEfforts() []string {
	return []string{"low", "medium", "high", "xhigh", "max"}
}

// ListModels returns Claude Code's built-in model aliases plus any configured
// explicit model.
func (a *Adapter) ListModels(_ context.Context) ([]engine.ModelInfo, error) {
	return listClaudeModels(ResolveModel(a.cfg.Model)), nil
}

// SupportedEfforts returns the effort levels accepted by `claude --effort`.
func (a *StreamAdapter) SupportedEfforts() []string {
	return []string{"low", "medium", "high", "xhigh", "max"}
}

// ListModels returns Claude Code's built-in model aliases plus any configured
// explicit model.
func (a *StreamAdapter) ListModels(_ context.Context) ([]engine.ModelInfo, error) {
	return listClaudeModels(ResolveModel(a.cfg.Model)), nil
}

func listClaudeModels(defaultModel string) []engine.ModelInfo {
	models := make([]engine.ModelInfo, 0, len(defaultClaudeModels)+1)
	matched := false
	for _, item := range defaultClaudeModels {
		if defaultModel != "" && strings.EqualFold(item.ID, defaultModel) {
			item.IsDefault = true
			matched = true
		}
		models = append(models, item)
	}
	if defaultModel != "" && !matched {
		models = append([]engine.ModelInfo{{
			ID:        defaultModel,
			IsDefault: true,
		}}, models...)
	}
	return models
}

var (
	_ engine.ModelProvider  = (*Adapter)(nil)
	_ engine.EffortProvider = (*Adapter)(nil)
	_ engine.ModelProvider  = (*StreamAdapter)(nil)
	_ engine.EffortProvider = (*StreamAdapter)(nil)
)

package antigravity

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

type settingsFile struct {
	Model              string             `json:"model"`
	CustomModelsConfig customModelsConfig `json:"customModelsConfig"`
}

type customModelsConfig struct {
	CustomModels map[string]customModel `json:"customModels"`
}

type customModel struct {
	ModelName string `json:"modelName"`
	Label     string `json:"label"`
	MaxTokens int    `json:"maxTokens"`
}

// ResolveModel returns the model Nectar should display. An explicit Nectar
// model wins, then Antigravity CLI's own settings.json.
func ResolveModel(model string) string {
	if trimmed := strings.TrimSpace(model); trimmed != "" {
		return trimmed
	}
	settings, ok := loadSettings()
	if !ok {
		return ""
	}
	return strings.TrimSpace(settings.Model)
}

// ResolveContextWindow returns the override, a matching custom model's
// maxTokens from settings.json, or the known context window for built-in
// Antigravity models. Zero means unknown and the card omits the percentage.
func ResolveContextWindow(model string, override int) int {
	if override > 0 {
		return override
	}

	settings, hasSettings := loadSettings()
	model = strings.TrimSpace(model)
	if model == "" && hasSettings {
		model = strings.TrimSpace(settings.Model)
	}
	if model == "" {
		return 0
	}

	if hasSettings {
		for key, entry := range settings.CustomModelsConfig.CustomModels {
			if entry.MaxTokens <= 0 {
				continue
			}
			if matchesCustomModel(model, key, entry) {
				return entry.MaxTokens
			}
		}
	}

	return knownContextWindow(model)
}

func matchesCustomModel(model, key string, entry customModel) bool {
	for _, candidate := range []string{key, entry.Label, entry.ModelName} {
		candidate = strings.TrimSpace(candidate)
		if candidate != "" && strings.EqualFold(model, candidate) {
			return true
		}
	}
	return false
}

func knownContextWindow(model string) int {
	norm := normalizeModelKey(model)
	if norm == "" {
		return 0
	}

	switch {
	case strings.Contains(norm, "gemini-4-neon") || strings.Contains(norm, "orchestrator-neon"):
		return 524288
	case strings.HasPrefix(norm, "gemini-") || strings.HasPrefix(norm, "orchestrator"):
		return 1048576
	case strings.HasPrefix(norm, "claude-opus-5-5") || strings.HasPrefix(norm, "claude-sonnet-5-5"):
		return 512000
	case strings.HasPrefix(norm, "claude-"):
		return 200000
	default:
		return 0
	}
}

func normalizeModelKey(model string) string {
	var b strings.Builder
	b.Grow(len(model))
	lastHyphen := true
	for i := 0; i < len(model); i++ {
		c := model[i]
		switch {
		case c >= 'A' && c <= 'Z':
			b.WriteByte(c + ('a' - 'A'))
			lastHyphen = false
		case (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9'):
			b.WriteByte(c)
			lastHyphen = false
		default:
			if !lastHyphen {
				b.WriteByte('-')
				lastHyphen = true
			}
		}
	}
	return strings.Trim(b.String(), "-")
}

func loadSettings() (settingsFile, bool) {
	home := antigravityHome()
	if home == "" {
		return settingsFile{}, false
	}
	data, err := os.ReadFile(filepath.Join(home, "settings.json"))
	if err != nil {
		return settingsFile{}, false
	}
	var settings settingsFile
	if err := json.Unmarshal(data, &settings); err != nil {
		return settingsFile{}, false
	}
	return settings, true
}

func antigravityHome() string {
	if home := strings.TrimSpace(os.Getenv("ANTIGRAVITY_CLI_HOME")); home != "" {
		return home
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(userHome, ".gemini", "antigravity-cli")
}

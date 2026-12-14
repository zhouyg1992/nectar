package antigravity

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/zhouyg1992/nectar/internal/engine"
)

const (
	defaultModelsTTL     = 5 * time.Minute
	defaultModelsTimeout = 25 * time.Second
	maxModelsOutputBytes = 512 * 1024
)

var ansiCSIPattern = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

// SupportedEfforts returns the reasoning effort levels accepted by `agy --effort`.
func (a *Adapter) SupportedEfforts() []string {
	return []string{"none", "low", "medium", "high", "xhigh", "max"}
}

// ResolveContextWindow resolves the context window for model using
// Antigravity's settings and built-in model table.
func (a *Adapter) ResolveContextWindow(model string) int {
	return ResolveContextWindow(model, 0)
}

// ListModels returns available Antigravity models from `agy models` merged
// with customModelsConfig entries from settings.json. Results are cached for
// defaultModelsTTL.
func (a *Adapter) ListModels(ctx context.Context) ([]engine.ModelInfo, error) {
	a.modelsMu.Lock()
	if len(a.modelsCache) > 0 && a.modelsTTL > 0 && time.Since(a.modelsFetchedAt) < a.modelsTTL {
		out := append([]engine.ModelInfo(nil), a.modelsCache...)
		a.modelsMu.Unlock()
		return out, nil
	}
	a.modelsMu.Unlock()

	if ctx == nil {
		ctx = context.Background()
	}
	runCtx := ctx
	cancel := func() {}
	if a.modelsTimeout > 0 {
		runCtx, cancel = context.WithTimeout(ctx, a.modelsTimeout)
	}
	defer cancel()

	cmd := exec.CommandContext(runCtx, a.cfg.Executable, "models")
	workdir := strings.TrimSpace(a.cfg.WorkingDir)
	if workdir != "" {
		if info, err := os.Stat(workdir); err == nil && info.IsDir() {
			cmd.Dir = workdir
		}
	}
	envDir := cmd.Dir
	if envDir == "" {
		envDir, _ = os.Getwd()
	}
	cmd.Env = engineEnv(envDir, nil)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &limitedWriter{w: &stdout, max: maxModelsOutputBytes}
	cmd.Stderr = &limitedWriter{w: &stderr, max: 64 * 1024}

	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if hint, ok := antigravityAuthHint(msg); ok {
			return nil, errors.New(hint)
		}
		return nil, fmt.Errorf("agy models: %s", processError(runCtx, err, msg))
	}

	models := ParseModelsOutput(stdout.Bytes())
	models = mergeCustomModels(models, ResolveModel(a.cfg.Model))

	a.modelsMu.Lock()
	a.modelsCache = append([]engine.ModelInfo(nil), models...)
	a.modelsFetchedAt = time.Now()
	a.modelsMu.Unlock()

	return models, nil
}

// ParseModelsOutput parses the text output of `agy models`, stripping spinner
// carriage-return frames and ANSI escapes.
func ParseModelsOutput(data []byte) []engine.ModelInfo {
	normalized := strings.ReplaceAll(string(data), "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	models := make([]engine.ModelInfo, 0, len(lines))
	seen := make(map[string]struct{}, len(lines))

	for _, rawLine := range lines {
		if idx := strings.LastIndexByte(rawLine, '\r'); idx >= 0 {
			rawLine = rawLine[idx+1:]
		}
		line := ansiCSIPattern.ReplaceAllString(rawLine, "")
		line = strings.Trim(line, " \t\u200b\ufeff")
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "Fetching ") ||
			strings.EqualFold(line, "Available models") ||
			strings.HasPrefix(line, "Error:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		id := fields[0]
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		displayName := strings.TrimSpace(strings.TrimPrefix(line, id))
		models = append(models, engine.ModelInfo{
			ID:          id,
			DisplayName: displayName,
		})
	}
	return models
}

func mergeCustomModels(models []engine.ModelInfo, defaultModel string) []engine.ModelInfo {
	seen := make(map[string]struct{}, len(models))
	for _, item := range models {
		seen[strings.ToLower(item.ID)] = struct{}{}
	}

	if settings, ok := loadSettings(); ok && len(settings.CustomModelsConfig.CustomModels) > 0 {
		keys := make([]string, 0, len(settings.CustomModelsConfig.CustomModels))
		for key := range settings.CustomModelsConfig.CustomModels {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			entry := settings.CustomModelsConfig.CustomModels[key]
			id := strings.TrimSpace(entry.ModelName)
			if id == "" {
				id = strings.TrimSpace(key)
			}
			if id == "" {
				continue
			}
			if _, ok := seen[strings.ToLower(id)]; ok {
				continue
			}
			seen[strings.ToLower(id)] = struct{}{}
			label := strings.TrimSpace(entry.Label)
			if label == "" {
				label = strings.TrimSpace(key)
			}
			models = append(models, engine.ModelInfo{
				ID:          id,
				DisplayName: label,
				Description: "custom",
			})
		}
	}

	if defaultModel != "" {
		for i := range models {
			if strings.EqualFold(models[i].ID, defaultModel) ||
				(models[i].DisplayName != "" && strings.EqualFold(models[i].DisplayName, defaultModel)) {
				models[i].IsDefault = true
			}
		}
	}
	return models
}

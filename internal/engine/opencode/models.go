package opencode

import (
	"bytes"
	"context"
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
	defaultModelsTimeout = 15 * time.Second
	maxModelsOutputBytes = 512 * 1024
)

var ansiCSIPattern = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

// ResolveContextWindow resolves the context window for model from OpenCode's
// configuration file.
func (a *Adapter) ResolveContextWindow(model string) int {
	return ResolveContextWindow(model, 0)
}

// ListModels runs `opencode models` (falling back to opencode.json provider
// definitions on failure) and caches the result for defaultModelsTTL.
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

	args := append([]string{"models"}, a.serverModeArgs()...)
	cmd := exec.CommandContext(runCtx, a.cfg.Executable, args...)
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

	defaultModel := ResolveModel(a.cfg.Model)
	var models []engine.ModelInfo
	if err := cmd.Run(); err != nil {
		models = modelsFromConfig(defaultModel)
		if len(models) == 0 {
			return nil, fmt.Errorf("opencode models: %s", processError(runCtx, err, stderr.String()))
		}
	} else {
		models = ParseModelsOutput(stdout.Bytes())
		if len(models) == 0 {
			models = modelsFromConfig(defaultModel)
		}
		markDefaultModel(models, defaultModel)
	}

	a.modelsMu.Lock()
	a.modelsCache = append([]engine.ModelInfo(nil), models...)
	a.modelsFetchedAt = time.Now()
	a.modelsMu.Unlock()

	return models, nil
}

// ParseModelsOutput parses `opencode models` output into ModelInfo entries.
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
		if line == "" || strings.ContainsAny(line, " \t") {
			continue
		}
		if _, dup := seen[line]; dup {
			continue
		}
		seen[line] = struct{}{}
		models = append(models, engine.ModelInfo{ID: line})
	}
	return models
}

func modelsFromConfig(defaultModel string) []engine.ModelInfo {
	cfg, ok := loadFileConfig()
	if !ok || len(cfg.Provider) == 0 {
		return nil
	}
	providers := make([]string, 0, len(cfg.Provider))
	for name := range cfg.Provider {
		providers = append(providers, name)
	}
	sort.Strings(providers)

	var models []engine.ModelInfo
	for _, providerName := range providers {
		provider := cfg.Provider[providerName]
		modelIDs := make([]string, 0, len(provider.Models))
		for id := range provider.Models {
			modelIDs = append(modelIDs, id)
		}
		sort.Strings(modelIDs)
		for _, id := range modelIDs {
			fullID := providerName + "/" + id
			models = append(models, engine.ModelInfo{
				ID:        fullID,
				IsDefault: defaultModel != "" && (strings.EqualFold(fullID, defaultModel) || strings.EqualFold(id, defaultModel)),
			})
		}
	}
	return models
}

func markDefaultModel(models []engine.ModelInfo, defaultModel string) {
	if defaultModel == "" {
		return
	}
	for i := range models {
		if strings.EqualFold(models[i].ID, defaultModel) {
			models[i].IsDefault = true
		}
	}
}

var (
	_ engine.ModelProvider         = (*Adapter)(nil)
	_ engine.ContextWindowResolver = (*Adapter)(nil)
)

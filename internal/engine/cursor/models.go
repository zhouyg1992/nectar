package cursor

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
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

// ListModels runs `<executable> models` and caches the parsed model list for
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
		return nil, fmt.Errorf("cursor models: %s", processError(runCtx, err, stderr.String()))
	}

	models := ParseModelsOutput(stdout.Bytes())
	if configured := strings.TrimSpace(a.cfg.Model); configured != "" {
		for i := range models {
			if strings.EqualFold(models[i].ID, configured) {
				models[i].IsDefault = true
			} else {
				models[i].IsDefault = false
			}
		}
	}

	a.modelsMu.Lock()
	a.modelsCache = append([]engine.ModelInfo(nil), models...)
	a.modelsFetchedAt = time.Now()
	a.modelsMu.Unlock()

	return models, nil
}

// ParseModelsOutput parses `cursor-agent models` output (`id - Display Name`).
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
		if line == "" || strings.EqualFold(line, "Available models") {
			continue
		}
		id, displayName, found := strings.Cut(line, " - ")
		if !found {
			continue
		}
		id = strings.TrimSpace(id)
		displayName = strings.Trim(strings.TrimSpace(displayName), "\u200b\ufeff")
		if id == "" || strings.ContainsAny(id, " \t") {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		lowerDisplay := strings.ToLower(displayName)
		isDefault := strings.Contains(lowerDisplay, "(default)") || strings.Contains(lowerDisplay, "(current, default)")
		models = append(models, engine.ModelInfo{
			ID:          id,
			DisplayName: displayName,
			IsDefault:   isDefault,
		})
	}
	return models
}

var _ engine.ModelProvider = (*Adapter)(nil)

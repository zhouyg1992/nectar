package pi

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/zhouyg1992/nectar/internal/engine"
)

const (
	defaultModelsTTL     = 5 * time.Minute
	defaultModelsTimeout = 15 * time.Second
	maxModelsOutputBytes = 512 * 1024
)

var ansiCSIPattern = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

type modelCache struct {
	mu        sync.Mutex
	items     []engine.ModelInfo
	fetchedAt time.Time
	ttl       time.Duration
	timeout   time.Duration
}

func newModelCache() modelCache {
	return modelCache{
		ttl:     defaultModelsTTL,
		timeout: defaultModelsTimeout,
	}
}

// SupportedEfforts returns the thinking levels accepted by `pi --thinking`.
func (a *Adapter) SupportedEfforts() []string {
	return supportedEfforts()
}

// SupportedEfforts returns the thinking levels accepted by `pi --thinking`.
func (a *RPCAdapter) SupportedEfforts() []string {
	return supportedEfforts()
}

func supportedEfforts() []string {
	return []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}
}

// ListModels runs `pi --list-models` and caches the result.
func (a *Adapter) ListModels(ctx context.Context) ([]engine.ModelInfo, error) {
	return a.models.list(ctx, a.cfg)
}

// ListModels runs `pi --list-models` and caches the result.
func (a *RPCAdapter) ListModels(ctx context.Context) ([]engine.ModelInfo, error) {
	return a.models.list(ctx, a.cfg)
}

func (c *modelCache) list(ctx context.Context, cfg Config) ([]engine.ModelInfo, error) {
	c.mu.Lock()
	if len(c.items) > 0 && c.ttl > 0 && time.Since(c.fetchedAt) < c.ttl {
		out := append([]engine.ModelInfo(nil), c.items...)
		c.mu.Unlock()
		return out, nil
	}
	c.mu.Unlock()

	if ctx == nil {
		ctx = context.Background()
	}
	runCtx := ctx
	cancel := func() {}
	if c.timeout > 0 {
		runCtx, cancel = context.WithTimeout(ctx, c.timeout)
	}
	defer cancel()

	cmd := exec.CommandContext(runCtx, cfg.Executable, "--list-models")
	workdir := strings.TrimSpace(cfg.WorkingDir)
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
		return nil, fmt.Errorf("pi --list-models: %s", processError(runCtx, err, stderr.String()))
	}

	models := ParseModelsOutput(stdout.Bytes())
	defaultModel := ResolveModel(cfg.Model)
	if defaultModel == "" && strings.TrimSpace(cfg.Provider) != "" && strings.TrimSpace(cfg.Model) != "" {
		defaultModel = strings.TrimSpace(cfg.Provider) + "/" + strings.TrimSpace(cfg.Model)
	}
	if defaultModel != "" {
		for i := range models {
			if strings.EqualFold(models[i].ID, defaultModel) || strings.EqualFold(models[i].DisplayName, defaultModel) {
				models[i].IsDefault = true
			}
		}
	}

	c.mu.Lock()
	c.items = append([]engine.ModelInfo(nil), models...)
	c.fetchedAt = time.Now()
	c.mu.Unlock()

	return models, nil
}

// ParseModelsOutput parses `pi --list-models` tabular output.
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
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		if strings.EqualFold(fields[0], "provider") && strings.EqualFold(fields[1], "model") {
			continue
		}
		id := fields[0] + "/" + fields[1]
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		var descParts []string
		if len(fields) >= 3 && fields[2] != "" {
			descParts = append(descParts, "ctx "+fields[2])
		}
		if len(fields) >= 5 && strings.EqualFold(fields[4], "yes") {
			descParts = append(descParts, "thinking")
		}
		models = append(models, engine.ModelInfo{
			ID:          id,
			DisplayName: fields[1],
			Description: strings.Join(descParts, ", "),
		})
	}
	return models
}

var (
	_ engine.ModelProvider  = (*Adapter)(nil)
	_ engine.EffortProvider = (*Adapter)(nil)
	_ engine.ModelProvider  = (*RPCAdapter)(nil)
	_ engine.EffortProvider = (*RPCAdapter)(nil)
)

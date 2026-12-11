package antigravity

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/zhouyg1992/nectar/internal/engine"
)

const (
	defaultQuotaTTL     = 2 * time.Minute
	defaultQuotaTimeout = 25 * time.Second
	maxQuotaOutputBytes = 512 * 1024
)

type rawUsageResponse struct {
	Status   string `json:"status"`
	Error    string `json:"error"`
	Response string `json:"response"`
	Command  *struct {
		Name string `json:"name"`
		Data *struct {
			Groups []rawUsageGroup `json:"groups"`
		} `json:"data"`
	} `json:"command"`
}

type rawUsageGroup struct {
	Name        string           `json:"name"`
	Description string           `json:"description"`
	Buckets     []rawUsageBucket `json:"buckets"`
}

type rawUsageBucket struct {
	ID                string  `json:"id"`
	Name              string  `json:"name"`
	Description       string  `json:"description"`
	Window            string  `json:"window"`
	RemainingFraction float64 `json:"remaining_fraction"`
	ResetTime         string  `json:"reset_time"`
}

// ParseUsageJSON parses the JSON output of `agy usage --json` into an
// engine-neutral QuotaSnapshot.
func ParseUsageJSON(data []byte, now time.Time) (engine.QuotaSnapshot, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return engine.QuotaSnapshot{}, errors.New("agy usage returned empty output")
	}

	var envelope rawUsageResponse
	if err := json.Unmarshal(trimmed, &envelope); err != nil {
		return engine.QuotaSnapshot{}, fmt.Errorf("parse agy usage json: %w", err)
	}

	if errMsg := usageEnvelopeError(envelope); errMsg != "" {
		return engine.QuotaSnapshot{}, errors.New(authErrorMessage(errMsg))
	}

	if envelope.Command == nil || envelope.Command.Data == nil || len(envelope.Command.Data.Groups) == 0 {
		return engine.QuotaSnapshot{}, errors.New("antigravity usage returned no quota groups")
	}

	groups := make([]engine.QuotaGroup, 0, len(envelope.Command.Data.Groups))
	for _, rawGroup := range envelope.Command.Data.Groups {
		buckets := make([]engine.QuotaBucket, 0, len(rawGroup.Buckets))
		for _, rawBucket := range rawGroup.Buckets {
			fraction := rawBucket.RemainingFraction
			if fraction < 0 {
				fraction = 0
			} else if fraction > 1 {
				fraction = 1
			}
			var reset time.Time
			if ts := strings.TrimSpace(rawBucket.ResetTime); ts != "" {
				if parsed, err := time.Parse(time.RFC3339, ts); err == nil {
					reset = parsed
				} else if parsed, err := time.Parse(time.RFC3339Nano, ts); err == nil {
					reset = parsed
				}
			}
			buckets = append(buckets, engine.QuotaBucket{
				ID:                strings.TrimSpace(rawBucket.ID),
				Name:              strings.TrimSpace(rawBucket.Name),
				Window:            strings.TrimSpace(rawBucket.Window),
				RemainingFraction: fraction,
				ResetTime:         reset,
			})
		}
		groups = append(groups, engine.QuotaGroup{
			Name:        strings.TrimSpace(rawGroup.Name),
			Description: strings.TrimSpace(rawGroup.Description),
			Buckets:     buckets,
		})
	}

	return engine.QuotaSnapshot{
		Groups:    groups,
		FetchedAt: now,
	}, nil
}

func usageEnvelopeError(envelope rawUsageResponse) string {
	status := strings.ToUpper(strings.TrimSpace(envelope.Status))
	errText := strings.TrimSpace(envelope.Error)
	if (status != "" && status != "SUCCESS") || (status == "" && errText != "") {
		if errText != "" {
			return errText
		}
		if resp := strings.TrimSpace(envelope.Response); resp != "" {
			return resp
		}
		return "antigravity usage reported " + status
	}
	return ""
}

// CachedQuota returns the most recently fetched quota snapshot, if any.
func (a *Adapter) CachedQuota() (engine.QuotaSnapshot, bool) {
	a.quotaMu.Lock()
	defer a.quotaMu.Unlock()
	if !a.hasQuotaCache {
		return engine.QuotaSnapshot{}, false
	}
	return a.quotaCache, true
}

// FetchQuota runs `agy usage --json`, updates the in-memory cache, and returns
// the parsed snapshot.
func (a *Adapter) FetchQuota(ctx context.Context) (engine.QuotaSnapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	runCtx := ctx
	cancel := func() {}
	if a.quotaTimeout > 0 {
		runCtx, cancel = context.WithTimeout(ctx, a.quotaTimeout)
	}
	defer cancel()

	cmd := exec.CommandContext(runCtx, a.cfg.Executable, "usage", "--json")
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
	cmd.Stdout = &limitedWriter{w: &stdout, max: maxQuotaOutputBytes}
	cmd.Stderr = &limitedWriter{w: &stderr, max: 64 * 1024}

	if err := cmd.Run(); err != nil {
		if raw := bytes.TrimSpace(stdout.Bytes()); len(raw) > 0 {
			var envelope rawUsageResponse
			if jsonErr := json.Unmarshal(raw, &envelope); jsonErr == nil {
				if errMsg := usageEnvelopeError(envelope); errMsg != "" {
					return engine.QuotaSnapshot{}, errors.New(authErrorMessage(errMsg))
				}
			}
		}
		return engine.QuotaSnapshot{}, fmt.Errorf("agy usage: %s", processError(runCtx, err, stderr.String()))
	}

	snapshot, err := ParseUsageJSON(stdout.Bytes(), time.Now())
	if err != nil {
		return engine.QuotaSnapshot{}, err
	}

	a.quotaMu.Lock()
	a.quotaCache = snapshot
	a.hasQuotaCache = true
	a.quotaMu.Unlock()

	return snapshot, nil
}

// TriggerQuotaRefresh starts a non-blocking background refresh when no refresh
// is currently running and the cached snapshot is missing or older than TTL.
func (a *Adapter) TriggerQuotaRefresh(ctx context.Context) {
	a.quotaMu.Lock()
	if a.quotaRefreshing {
		a.quotaMu.Unlock()
		return
	}
	if a.hasQuotaCache && a.quotaTTL > 0 && time.Since(a.quotaCache.FetchedAt) < a.quotaTTL {
		a.quotaMu.Unlock()
		return
	}
	a.quotaRefreshing = true
	a.quotaMu.Unlock()

	if ctx == nil {
		ctx = context.Background()
	}

	go func() {
		defer func() {
			a.quotaMu.Lock()
			a.quotaRefreshing = false
			a.quotaMu.Unlock()
		}()
		_, _ = a.FetchQuota(ctx)
	}()
}

// QuotaGroupForModel selects the quota group matching the active model,
// falling back to the first available group.
func (a *Adapter) QuotaGroupForModel(snapshot engine.QuotaSnapshot, model string) (engine.QuotaGroup, bool) {
	if len(snapshot.Groups) == 0 {
		return engine.QuotaGroup{}, false
	}

	norm := normalizeModelKey(model)
	wantThirdParty := strings.HasPrefix(norm, "claude-") || strings.HasPrefix(norm, "gpt-") || strings.Contains(norm, "claude")
	wantGemini := strings.HasPrefix(norm, "gemini-") || strings.HasPrefix(norm, "orchestrator")

	if wantThirdParty {
		for _, group := range snapshot.Groups {
			lowerName := strings.ToLower(group.Name)
			if strings.Contains(lowerName, "claude") || strings.Contains(lowerName, "gpt") || hasBucketPrefix(group.Buckets, "3p-") {
				return group, true
			}
		}
	} else if wantGemini {
		for _, group := range snapshot.Groups {
			lowerName := strings.ToLower(group.Name)
			if strings.Contains(lowerName, "gemini") || hasBucketPrefix(group.Buckets, "gemini-") {
				return group, true
			}
		}
	}

	return snapshot.Groups[0], true
}

func hasBucketPrefix(buckets []engine.QuotaBucket, prefix string) bool {
	for _, bucket := range buckets {
		if strings.HasPrefix(strings.ToLower(bucket.ID), prefix) {
			return true
		}
	}
	return false
}

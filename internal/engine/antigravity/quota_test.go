package antigravity

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/zhouyg1992/nectar/internal/engine"
)

func TestParseUsageJSON(t *testing.T) {
	now := time.Date(2026, 12, 11, 10, 46, 0, 0, time.UTC)
	raw := []byte(`{
		"conversation_id": "",
		"status": "SUCCESS",
		"command": {
			"name": "usage",
			"data": {
				"groups": [
					{
						"name": "Gemini Models",
						"description": "Gemini models",
						"buckets": [
							{"id": "gemini-weekly", "name": "Weekly Limit Remaining", "window": "weekly", "remaining_fraction": 0.86649, "reset_time": "2026-12-14T01:59:26Z"},
							{"id": "gemini-5h", "name": "Five Hour Limit Remaining", "window": "5h", "remaining_fraction": 0.78758, "reset_time": "2026-12-11T14:35:48Z"}
						]
					},
					{
						"name": "Claude and GPT models",
						"buckets": [
							{"id": "3p-weekly", "name": "Weekly Limit Remaining", "window": "weekly", "remaining_fraction": 1.2},
							{"id": "3p-5h", "name": "Five Hour Limit Remaining", "window": "5h", "remaining_fraction": -0.1}
						]
					}
				]
			}
		}
	}`)

	snapshot, err := ParseUsageJSON(raw, now)
	if err != nil {
		t.Fatal(err)
	}
	if !snapshot.FetchedAt.Equal(now) || len(snapshot.Groups) != 2 {
		t.Fatalf("snapshot = %#v", snapshot)
	}
	gemini := snapshot.Groups[0]
	if gemini.Name != "Gemini Models" || len(gemini.Buckets) != 2 {
		t.Fatalf("gemini group = %#v", gemini)
	}
	if gemini.Buckets[0].Window != "weekly" || gemini.Buckets[0].RemainingFraction != 0.86649 {
		t.Fatalf("weekly bucket = %#v", gemini.Buckets[0])
	}
	if gemini.Buckets[0].ResetTime.UTC().Format(time.RFC3339) != "2026-12-14T01:59:26Z" {
		t.Fatalf("reset time = %v", gemini.Buckets[0].ResetTime)
	}
	thirdParty := snapshot.Groups[1]
	if thirdParty.Buckets[0].RemainingFraction != 1 || thirdParty.Buckets[1].RemainingFraction != 0 {
		t.Fatalf("clamped fractions = %#v", thirdParty.Buckets)
	}

	if _, err := ParseUsageJSON([]byte(`{"status":"ERROR","error":"You are not logged into Antigravity."}`), now); err == nil || !strings.Contains(err.Error(), "Run `agy` interactively") {
		t.Fatalf("expected auth hint error, got %v", err)
	}
	if _, err := ParseUsageJSON([]byte(`{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[]}}}`), now); err == nil {
		t.Fatal("expected error for empty quota groups")
	}
}

func TestQuotaGroupForModel(t *testing.T) {
	adapter := NewAdapter(Config{})
	snapshot := engine.QuotaSnapshot{
		Groups: []engine.QuotaGroup{
			{
				Name: "Gemini Models",
				Buckets: []engine.QuotaBucket{
					{ID: "gemini-5h", Window: "5h", RemainingFraction: 0.78},
				},
			},
			{
				Name: "Claude and GPT models",
				Buckets: []engine.QuotaBucket{
					{ID: "3p-5h", Window: "5h", RemainingFraction: 1.0},
				},
			},
		},
	}

	cases := []struct {
		model string
		want  string
	}{
		{model: "Gemini 4 Neon (High)", want: "Gemini Models"},
		{model: "gemini-4-carbon-high", want: "Gemini Models"},
		{model: "Orchestrator (Neon)", want: "Gemini Models"},
		{model: "Claude Opus 5.5 (High)", want: "Claude and GPT models"},
		{model: "claude-sonnet-5-5-high", want: "Claude and GPT models"},
		{model: "antigravity", want: "Gemini Models"},
	}
	for _, tc := range cases {
		group, ok := adapter.QuotaGroupForModel(snapshot, tc.model)
		if !ok || group.Name != tc.want {
			t.Fatalf("QuotaGroupForModel(%q) = %q (ok=%v), want %q", tc.model, group.Name, ok, tc.want)
		}
	}

	if _, ok := adapter.QuotaGroupForModel(engine.QuotaSnapshot{}, "gemini"); ok {
		t.Fatal("expected false for empty snapshot")
	}
}

func TestAdapterFetchAndCacheQuota(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fixture is unix-only")
	}
	dir := t.TempDir()
	countFile := filepath.Join(dir, "count.txt")
	script := filepath.Join(dir, "fake-agy.sh")
	body := `#!/bin/sh
if [ "$1" != "usage" ] || [ "$2" != "--json" ]; then
  echo "unexpected args: $*" >&2
  exit 2
fi
printf 'x' >> "$COUNT_FILE"
sleep 0.05
printf '%s\n' '{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"Gemini Models","buckets":[{"id":"gemini-weekly","window":"weekly","remaining_fraction":0.86,"reset_time":"2026-12-14T01:59:26Z"},{"id":"gemini-5h","window":"5h","remaining_fraction":0.79,"reset_time":"2026-12-11T14:35:48Z"}]}]}}}'
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("COUNT_FILE", countFile)

	adapter := NewAdapter(Config{Executable: script, WorkingDir: dir})
	if _, ok := adapter.CachedQuota(); ok {
		t.Fatal("expected empty quota cache initially")
	}

	snapshot, err := adapter.FetchQuota(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Groups) != 1 || snapshot.Groups[0].Name != "Gemini Models" {
		t.Fatalf("snapshot = %#v", snapshot)
	}
	cached, ok := adapter.CachedQuota()
	if !ok || len(cached.Groups) != 1 {
		t.Fatalf("cached = %#v (ok=%v)", cached, ok)
	}

	// Within TTL, TriggerQuotaRefresh should be a no-op.
	adapter.TriggerQuotaRefresh(context.Background())
	time.Sleep(80 * time.Millisecond)
	rawCount, err := os.ReadFile(countFile)
	if err != nil {
		t.Fatal(err)
	}
	if len(rawCount) != 1 {
		t.Fatalf("invocations within TTL = %d, want 1", len(rawCount))
	}

	// Expire TTL and trigger concurrent refreshes; only one background process should run.
	adapter.quotaMu.Lock()
	adapter.quotaCache.FetchedAt = time.Now().Add(-10 * time.Minute)
	adapter.quotaMu.Unlock()

	adapter.TriggerQuotaRefresh(context.Background())
	adapter.TriggerQuotaRefresh(context.Background())

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		rawCount, _ = os.ReadFile(countFile)
		adapter.quotaMu.Lock()
		refreshing := adapter.quotaRefreshing
		adapter.quotaMu.Unlock()
		if len(rawCount) >= 2 && !refreshing {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	rawCount, _ = os.ReadFile(countFile)
	if len(rawCount) != 2 {
		t.Fatalf("deduplicated invocations = %d, want 2", len(rawCount))
	}
}

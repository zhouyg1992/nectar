package antigravity

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestParseModelsOutput(t *testing.T) {
	raw := "\r\x1b[2K⠋ Fetching available models...\r⠙ Fetching available models...\r" +
		"gemini-4-neon-high             Gemini 4 Neon (High)\n" +
		"gemini-4-carbon-medium         Gemini 4 Carbon (Medium)\n" +
		"claude-sonnet-5-5-high         Claude Sonnet 5.5 (High)\n"

	got := ParseModelsOutput([]byte(raw))
	if len(got) != 3 {
		t.Fatalf("len(models) = %d (%#v)", len(got), got)
	}
	if got[0].ID != "gemini-4-neon-high" || got[0].DisplayName != "Gemini 4 Neon (High)" {
		t.Fatalf("first model = %#v", got[0])
	}
	if got[2].ID != "claude-sonnet-5-5-high" || got[2].DisplayName != "Claude Sonnet 5.5 (High)" {
		t.Fatalf("third model = %#v", got[2])
	}
}

func TestListModelsMergesCustomAndCaches(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fixture is unix-only")
	}
	dir := t.TempDir()
	home := filepath.Join(dir, "agy-home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	settingsJSON := `{
  "model": "gemini-4-neon-high",
  "customModelsConfig": {
    "customModels": {
      "my-custom": {
        "modelName": "custom-model-1",
        "label": "My Custom",
        "maxTokens": 128000
      }
    }
  }
}`
	if err := os.WriteFile(filepath.Join(home, "settings.json"), []byte(settingsJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTIGRAVITY_CLI_HOME", home)

	counterFile := filepath.Join(dir, "count")
	script := filepath.Join(dir, "fake-agy.sh")
	body := "#!/bin/sh\n" +
		"echo x >> \"" + counterFile + "\"\n" +
		"printf 'gemini-4-neon-high             Gemini 4 Neon (High)\\n'\n" +
		"printf 'gemini-4-carbon-low            Gemini 4 Carbon (Low)\\n'\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}

	adapter := NewAdapter(Config{Executable: script, WorkingDir: dir})
	models, err := adapter.ListModels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 3 {
		t.Fatalf("models = %#v", models)
	}
	if !models[0].IsDefault || models[0].ID != "gemini-4-neon-high" {
		t.Fatalf("default model = %#v", models[0])
	}
	if models[2].ID != "custom-model-1" || models[2].DisplayName != "My Custom" {
		t.Fatalf("custom model = %#v", models[2])
	}

	// Second call should hit cache.
	if _, err := adapter.ListModels(context.Background()); err != nil {
		t.Fatal(err)
	}
	countData, err := os.ReadFile(counterFile)
	if err != nil {
		t.Fatal(err)
	}
	if len(countData) != 2 { // "x\n" once
		t.Fatalf("expected 1 CLI call, counter=%q", string(countData))
	}

	// Expire cache and verify refresh runs again.
	adapter.modelsMu.Lock()
	adapter.modelsFetchedAt = time.Now().Add(-10 * time.Minute)
	adapter.modelsMu.Unlock()
	if _, err := adapter.ListModels(context.Background()); err != nil {
		t.Fatal(err)
	}
	countData, _ = os.ReadFile(counterFile)
	if len(countData) != 4 {
		t.Fatalf("expected 2 CLI calls after expiry, counter=%q", string(countData))
	}
}

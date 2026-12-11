package antigravity

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveModel(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ANTIGRAVITY_CLI_HOME", home)

	if got := ResolveModel(""); got != "" {
		t.Fatalf("missing settings model = %q, want empty", got)
	}

	if err := os.WriteFile(
		filepath.Join(home, "settings.json"),
		[]byte(`{"model":"Gemini 4 Neon (High)"}`),
		0o600,
	); err != nil {
		t.Fatal(err)
	}

	if got := ResolveModel(""); got != "Gemini 4 Neon (High)" {
		t.Fatalf("settings model = %q", got)
	}
	if got := ResolveModel("gemini-4-carbon-high"); got != "gemini-4-carbon-high" {
		t.Fatalf("explicit model = %q", got)
	}

	if err := os.WriteFile(
		filepath.Join(home, "settings.json"),
		[]byte(`{"model":""}`),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	if got := ResolveModel(""); got != "" {
		t.Fatalf("empty settings model = %q, want empty", got)
	}
}

func TestResolveContextWindow(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ANTIGRAVITY_CLI_HOME", home)

	settingsJSON := `{
  "model": "Gemini 4 Neon (High)",
  "customModelsConfig": {
    "customModels": {
      "my-custom-key": {
        "modelName": "gemini-api://localhost:8000/models/custom-pro",
        "label": "Custom Pro Model",
        "maxTokens": 327680
      }
    }
  }
}`
	if err := os.WriteFile(filepath.Join(home, "settings.json"), []byte(settingsJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	if got := ResolveContextWindow("Gemini 4 Neon (High)", 123456); got != 123456 {
		t.Fatalf("override = %d, want 123456", got)
	}

	if got := ResolveContextWindow("", 0); got != 524288 {
		t.Fatalf("default settings model window = %d, want 524288", got)
	}

	// Custom model matching by key, label, and modelName (case-insensitive).
	for _, query := range []string{
		"MY-CUSTOM-KEY",
		"custom pro model",
		"gemini-api://localhost:8000/models/custom-pro",
	} {
		if got := ResolveContextWindow(query, 0); got != 327680 {
			t.Fatalf("custom model %q window = %d, want 327680", query, got)
		}
	}

	cases := []struct {
		model string
		want  int
	}{
		{model: "Gemini 4 Neon (High)", want: 524288},
		{model: "gemini-4-neon-high", want: 524288},
		{model: "Orchestrator (Neon)", want: 524288},
		{model: "gemini-pro-orchestrator-neon", want: 524288},
		{model: "Gemini 4 Carbon (High)", want: 1048576},
		{model: "gemini-4-carbon-high", want: 1048576},
		{model: "Gemini 4 Hydrogen (High)", want: 1048576},
		{model: "Gemini 4 Argon (Medium)", want: 1048576},
		{model: "Orchestrator (Carbon)", want: 1048576},
		{model: "gemini-pro-orchestrator", want: 1048576},
		{model: "Gemini 3.8 Flash (High)", want: 1048576},
		{model: "Claude Opus 5.5 (High)", want: 512000},
		{model: "claude-sonnet-5-5-high", want: 512000},
		{model: "claude-sonnet-4-5", want: 200000},
		{model: "unknown-model", want: 0},
	}
	for _, tc := range cases {
		if got := ResolveContextWindow(tc.model, 0); got != tc.want {
			t.Fatalf("ResolveContextWindow(%q, 0) = %d, want %d", tc.model, got, tc.want)
		}
	}

	// Empty model with empty settings.json returns 0.
	if err := os.WriteFile(filepath.Join(home, "settings.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ResolveContextWindow("", 0); got != 0 {
		t.Fatalf("empty model window = %d, want 0", got)
	}
}

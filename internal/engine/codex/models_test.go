package codex

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestCodexListModelsAndEfforts(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)

	catalogPath := filepath.Join(home, "catalog.json")
	catalog := `{
  "models": [
    {"slug": "gpt-5.3-codex", "display_name": "GPT-5.3 Codex", "description": "Coding model", "context_window": 272000},
    {"slug": "gpt-5.2", "display_name": "GPT-5.2", "context_window": 128000}
  ]
}`
	if err := os.WriteFile(catalogPath, []byte(catalog), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("model = \"gpt-5.3-codex\"\nmodel_catalog_json = \"catalog.json\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	adapter := NewAdapter(Config{})
	models, err := adapter.ListModels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 2 {
		t.Fatalf("models = %#v", models)
	}
	if !models[0].IsDefault || models[0].ID != "gpt-5.3-codex" || models[0].DisplayName != "GPT-5.3 Codex" {
		t.Fatalf("first model = %#v", models[0])
	}
	if cw := adapter.ResolveContextWindow("gpt-5.2"); cw != 128000 {
		t.Fatalf("ResolveContextWindow(gpt-5.2) = %d", cw)
	}

	app := NewAppServerAdapter(Config{})
	if len(app.SupportedEfforts()) == 0 {
		t.Fatal("expected supported efforts")
	}
	appModels, err := app.ListModels(context.Background())
	if err != nil || len(appModels) != 2 {
		t.Fatalf("app ListModels = %#v, err=%v", appModels, err)
	}
}

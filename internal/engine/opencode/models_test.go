package opencode

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestOpenCodeListModelsAndFallback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fixture is unix-only")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "fake-opencode.sh")
	body := "#!/bin/sh\n" +
		"printf 'deepseek/deepseek-flash\\n'\n" +
		"printf 'opencode/big-pickle\\n'\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}

	adapter := NewAdapter(Config{Executable: script, Model: "opencode/big-pickle", WorkingDir: dir})
	models, err := adapter.ListModels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 2 || models[0].ID != "deepseek/deepseek-flash" || !models[1].IsDefault {
		t.Fatalf("models = %#v", models)
	}

	// Config fallback when CLI command fails.
	cfgPath := filepath.Join(dir, "opencode.json")
	cfgJSON := `{"model":"p1/m1","provider":{"p1":{"models":{"m1":{"limit":{"context":128000}}}}}}`
	if err := os.WriteFile(cfgPath, []byte(cfgJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENCODE_CONFIG", cfgPath)

	badScript := filepath.Join(dir, "bad-opencode.sh")
	if err := os.WriteFile(badScript, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	fallbackAdapter := NewAdapter(Config{Executable: badScript, WorkingDir: dir})
	fallbackModels, err := fallbackAdapter.ListModels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(fallbackModels) != 1 || fallbackModels[0].ID != "p1/m1" || !fallbackModels[0].IsDefault {
		t.Fatalf("fallback models = %#v", fallbackModels)
	}
	if cw := fallbackAdapter.ResolveContextWindow("p1/m1"); cw != 128000 {
		t.Fatalf("ResolveContextWindow = %d", cw)
	}
}

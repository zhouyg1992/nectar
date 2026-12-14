package cursor

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestCursorParseModelsOutput(t *testing.T) {
	raw := "Available models\n\n" +
		"auto - Auto (current, default)\n" +
		"grok-4.7-low - Grok 4.7 Low\u200b\u200b\n" +
		"composer-2.5 - Composer 2.5\n"

	got := ParseModelsOutput([]byte(raw))
	if len(got) != 3 {
		t.Fatalf("models = %#v", got)
	}
	if !got[0].IsDefault || got[0].ID != "auto" {
		t.Fatalf("first = %#v", got[0])
	}
	if got[1].ID != "grok-4.7-low" || got[1].DisplayName != "Grok 4.7 Low" {
		t.Fatalf("second = %#v", got[1])
	}
}

func TestCursorListModels(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fixture is unix-only")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "fake-cursor.sh")
	body := "#!/bin/sh\nprintf 'Available models\\nauto - Auto (default)\\ncomposer-2.5 - Composer 2.5\\n'\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	adapter := NewAdapter(Config{Executable: script, Model: "composer-2.5", WorkingDir: dir})
	models, err := adapter.ListModels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 2 || models[0].IsDefault || !models[1].IsDefault {
		t.Fatalf("models = %#v", models)
	}
}

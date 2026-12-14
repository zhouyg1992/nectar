package claude

import (
	"context"
	"strings"
	"testing"

	"github.com/zhouyg1992/nectar/internal/engine"
)

func TestBuildArgsEffortOverride(t *testing.T) {
	adapter := NewAdapter(Config{Executable: "claude", Model: "sonnet", Effort: "medium"})
	args := strings.Join(adapter.buildArgs("", engine.EngineOptions{Effort: "high"}), " ")
	if !strings.Contains(args, "--effort high") {
		t.Fatalf("adapter args = %q", args)
	}

	stream := NewStreamAdapter(Config{Executable: "claude", Model: "sonnet", Effort: "low"})
	sArgs := strings.Join(stream.buildStreamArgs("", engine.EngineOptions{Effort: "xhigh"}), " ")
	if !strings.Contains(sArgs, "--effort xhigh") {
		t.Fatalf("stream args = %q", sArgs)
	}
}

func TestClaudeListModelsAndEfforts(t *testing.T) {
	t.Setenv("ANTHROPIC_MODEL", "")
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())

	adapter := NewAdapter(Config{Model: "claude-opus-4-5"})
	models, err := adapter.ListModels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 4 || models[0].ID != "claude-opus-4-5" || !models[0].IsDefault {
		t.Fatalf("models = %#v", models)
	}

	stream := NewStreamAdapter(Config{Model: "opus"})
	sModels, err := stream.ListModels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(sModels) != 3 || !sModels[1].IsDefault || sModels[1].ID != "opus" {
		t.Fatalf("stream models = %#v", sModels)
	}
	if len(stream.SupportedEfforts()) == 0 {
		t.Fatal("expected supported efforts")
	}
}

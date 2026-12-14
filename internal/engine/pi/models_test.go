package pi

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/zhouyg1992/nectar/internal/engine"
)

func TestPiEffortOverrideAndProviderModel(t *testing.T) {
	adapter := NewAdapter(Config{
		Executable: "pi",
		Provider:   "anthropic",
		Model:      "claude-sonnet-4-5",
		Thinking:   "low",
	})
	args := strings.Join(adapter.buildArgs("", engine.EngineOptions{
		Model:  "openai/gpt-5",
		Effort: "xhigh",
	}), " ")
	if strings.Contains(args, "--provider") {
		t.Fatalf("expected --provider to be omitted for provider/model override, got %q", args)
	}
	if !strings.Contains(args, "--model openai/gpt-5") || !strings.Contains(args, "--thinking xhigh") {
		t.Fatalf("args = %q", args)
	}

	rpc := NewRPCAdapter(Config{Executable: "pi", Provider: "anthropic", Thinking: "low"})
	rpcArgs := strings.Join(rpc.buildRPCArgs("", engine.EngineOptions{
		Model:  "openai/gpt-5",
		Effort: "high",
	}), " ")
	if strings.Contains(rpcArgs, "--provider") {
		t.Fatalf("expected --provider to be omitted in rpc args, got %q", rpcArgs)
	}
	if !strings.Contains(rpcArgs, "--model openai/gpt-5") || !strings.Contains(rpcArgs, "--thinking high") {
		t.Fatalf("rpcArgs = %q", rpcArgs)
	}
}

func TestPiParseModelsAndList(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fixture is unix-only")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "fake-pi.sh")
	body := "#!/bin/sh\n" +
		"printf 'provider   model            context  max-out  thinking  images\\n'\n" +
		"printf 'anthropic  claude-sonnet-5  200K     64K      yes       yes\\n'\n" +
		"printf 'openai     gpt-5            400K     128K     no        yes\\n'\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PI_CODING_AGENT_DIR", dir)

	adapter := NewAdapter(Config{Executable: script, Provider: "anthropic", Model: "claude-sonnet-5", WorkingDir: dir})
	models, err := adapter.ListModels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 2 {
		t.Fatalf("models = %#v", models)
	}
	if models[0].ID != "anthropic/claude-sonnet-5" || !models[0].IsDefault || models[0].Description != "ctx 200K, thinking" {
		t.Fatalf("first model = %#v", models[0])
	}
	if models[1].ID != "openai/gpt-5" || models[1].IsDefault || models[1].Description != "ctx 400K" {
		t.Fatalf("second model = %#v", models[1])
	}
	if len(adapter.SupportedEfforts()) == 0 {
		t.Fatal("expected supported efforts")
	}
}

package core

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zhouyg1992/nectar/internal/core/decision"
	"github.com/zhouyg1992/nectar/internal/engine"
	execguard "github.com/zhouyg1992/nectar/internal/exec"
	"github.com/zhouyg1992/nectar/internal/platform"
)

type fakeModelEngine struct {
	mu          sync.Mutex
	name        string
	models      []engine.ModelInfo
	listErr     error
	efforts     []string
	windows     map[string]int
	seenOpts    []engine.EngineOptions
	seenPrompts []string
	holdTurn    chan struct{}
	turnStarted chan struct{}
}

func (f *fakeModelEngine) Name() string {
	if f.name != "" {
		return f.name
	}
	return "antigravity"
}

func (f *fakeModelEngine) Start(ctx context.Context, prompt string, opts engine.EngineOptions) (<-chan engine.Event, error) {
	f.mu.Lock()
	f.seenOpts = append(f.seenOpts, opts)
	f.seenPrompts = append(f.seenPrompts, prompt)
	hold := f.holdTurn
	started := f.turnStarted
	f.mu.Unlock()

	ch := make(chan engine.Event, 4)
	go func() {
		defer close(ch)
		ch <- engine.Event{Type: engine.EventSessionStarted, SessionID: "eng-sess-1"}
		if started != nil {
			select {
			case started <- struct{}{}:
			default:
			}
		}
		if hold != nil {
			select {
			case <-hold:
			case <-ctx.Done():
				return
			}
		}
		ch <- engine.Event{Type: engine.EventMessage, Text: "ok"}
		ch <- engine.Event{
			Type: engine.EventDone,
			Meta: map[string]any{
				"usage": `{"input_tokens":100,"output_tokens":20,"context_tokens":120}`,
			},
		}
	}()
	return ch, nil
}

func (f *fakeModelEngine) Resume(ctx context.Context, _ string, prompt string, opts engine.EngineOptions) (<-chan engine.Event, error) {
	return f.Start(ctx, prompt, opts)
}

func (f *fakeModelEngine) Cancel(context.Context, string) error { return nil }

func (f *fakeModelEngine) ListModels(context.Context) ([]engine.ModelInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listErr != nil {
		return nil, f.listErr
	}
	return append([]engine.ModelInfo(nil), f.models...), nil
}

func (f *fakeModelEngine) SupportedEfforts() []string {
	return append([]string(nil), f.efforts...)
}

func (f *fakeModelEngine) ResolveContextWindow(model string) int {
	if f.windows != nil {
		return f.windows[model]
	}
	return 0
}

func newModelTestRouter(t *testing.T, eng engine.EngineAdapter, cards bool) (*Router, *fakePlatform) {
	t.Helper()
	plat := &fakePlatform{cards: cards}
	sessions := NewSessionStore()
	queue := NewQueue()
	workspaces, err := execguard.NewWorkspace(t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	router := NewRouter(
		context.Background(),
		plat,
		eng,
		sessions,
		queue,
		workspaces,
		nil,
		nil,
		decision.Noop{},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		RouterConfig{
			AgentID:       eng.Name(),
			ModelName:     "gemini-4-neon-high",
			ContextWindow: 524288,
			EngineOptions: engine.EngineOptions{
				Model:  "gemini-4-neon-high",
				Effort: "high",
			},
			AdminUsers: []string{"admin-1"},
		},
	)
	return router, plat
}

func waitForCardUpdateIndex(t *testing.T, plat *fakePlatform, wantCount int) platform.Card {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		plat.mu.Lock()
		if len(plat.updates) >= wantCount {
			card := plat.updates[wantCount-1]
			plat.mu.Unlock()
			return card
		}
		plat.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %d card updates", wantCount)
	return platform.Card{}
}

func TestRouterModelListSearchSwitchResetAndSessionScope(t *testing.T) {
	eng := &fakeModelEngine{
		models: []engine.ModelInfo{
			{ID: "gemini-4-neon-high", DisplayName: "Gemini 4 Neon (High)", IsDefault: true},
			{ID: "gemini-4-carbon-high", DisplayName: "Gemini 4 Carbon (High)", Description: "fast"},
			{ID: "claude-opus-5-5-high", DisplayName: "Claude Opus 5.5 (High)"},
		},
		efforts: []string{"none", "low", "medium", "high", "xhigh", "max"},
		windows: map[string]int{
			"gemini-4-neon-high":   524288,
			"gemini-4-carbon-high": 1048576,
			"claude-opus-5-5-high": 512000,
		},
	}
	router, plat := newModelTestRouter(t, eng, true)

	// 1. /model sends placeholder card and updates asynchronously with numbered table.
	router.Handle(platform.Message{Channel: "feishu", ChatID: "c1", UserID: "admin-1", MessageID: "m1", Text: "/model"})
	listCard := waitForCardUpdateIndex(t, plat, 1)
	if !strings.Contains(listCard.Body, "gemini-4-carbon-high") || !strings.Contains(listCard.Body, "| 2 |") {
		t.Fatalf("list card = %#v", listCard)
	}

	// 2. /model search filters the list and re-indexes #1 for selection.
	router.Handle(platform.Message{Channel: "feishu", ChatID: "c1", UserID: "admin-1", MessageID: "m2", Text: "/model search claude"})
	searchCard := waitForCardUpdateIndex(t, plat, 2)
	if !strings.Contains(searchCard.Body, "claude-opus-5-5-high") || strings.Contains(searchCard.Body, "gemini-4-carbon-high") {
		t.Fatalf("search card = %#v", searchCard)
	}

	// 3. /model 1 picks from the last displayed (filtered) list -> claude-opus-5-5-high.
	beforeSends := len(plat.sentCards)
	router.Handle(platform.Message{Channel: "feishu", ChatID: "c1", UserID: "admin-1", MessageID: "m3", Text: "/model 1"})
	waitForCardSends(t, plat, beforeSends+1)
	plat.mu.Lock()
	switchCard := plat.sentCards[len(plat.sentCards)-1]
	plat.mu.Unlock()
	if switchCard.Title != "🤖 Model Switched" || !strings.Contains(switchCard.Body, "claude-opus-5-5-high") {
		t.Fatalf("switch card = %#v", switchCard)
	}

	// 4. Executing a turn passes overridden model, env, identity, and resolved context window.
	beforeUpdates := plat.cardUpdateCount()
	router.Handle(platform.Message{Channel: "feishu", ChatID: "c1", UserID: "admin-1", MessageID: "m4", Text: "hello"})
	deadline := time.Now().Add(2 * time.Second)
	var completeFooter string
	for time.Now().Before(deadline) {
		plat.mu.Lock()
		for i := beforeUpdates; i < len(plat.updates); i++ {
			if plat.updates[i].Status == platform.CardComplete {
				completeFooter = plat.updates[i].Footer
			}
		}
		plat.mu.Unlock()
		if completeFooter != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(completeFooter, "120/512k") || !strings.Contains(completeFooter, "claude-opus-5-5-high") {
		t.Fatalf("complete footer = %q", completeFooter)
	}
	eng.mu.Lock()
	opts := eng.seenOpts[0]
	prompt := eng.seenPrompts[0]
	eng.mu.Unlock()
	if opts.Model != "claude-opus-5-5-high" || opts.Env["NECTAR_MODEL"] != "claude-opus-5-5-high" {
		t.Fatalf("opts = %#v", opts)
	}
	if !strings.Contains(prompt, "Current model: claude-opus-5-5-high") {
		t.Fatalf("identity brief missing overridden model: %q", prompt)
	}

	// 5. /status and /current reflect session model override.
	beforeSends = len(plat.sentCards)
	router.Handle(platform.Message{Channel: "feishu", ChatID: "c1", UserID: "admin-1", MessageID: "m5", Text: "/status"})
	waitForCardSends(t, plat, beforeSends+1)
	plat.mu.Lock()
	statusCard := plat.sentCards[len(plat.sentCards)-1]
	plat.mu.Unlock()
	if !strings.Contains(statusCard.Body, "| Model | claude-opus-5-5-high |") {
		t.Fatalf("status body = %s", statusCard.Body)
	}

	// 6. /new starts a fresh session back on the default model; /switch 2 restores claude-opus-5-5-high.
	beforeSends = len(plat.sentCards)
	router.Handle(platform.Message{Channel: "feishu", ChatID: "c1", UserID: "admin-1", MessageID: "m6", Text: "/new second"})
	waitForCardSends(t, plat, beforeSends+1)

	beforeSends = len(plat.sentCards)
	router.Handle(platform.Message{Channel: "feishu", ChatID: "c1", UserID: "admin-1", MessageID: "m7", Text: "/current"})
	waitForCardSends(t, plat, beforeSends+1)
	plat.mu.Lock()
	curCard := plat.sentCards[len(plat.sentCards)-1]
	plat.mu.Unlock()
	if !strings.Contains(curCard.Body, "| Model | gemini-4-neon-high |") {
		t.Fatalf("new session should use default model, got:\n%s", curCard.Body)
	}

	beforeSends = len(plat.sentCards)
	router.Handle(platform.Message{Channel: "feishu", ChatID: "c1", UserID: "admin-1", MessageID: "m8", Text: "/switch 2"})
	waitForCardSends(t, plat, beforeSends+1)
	plat.mu.Lock()
	restoredCard := plat.sentCards[len(plat.sentCards)-1]
	plat.mu.Unlock()
	if !strings.Contains(restoredCard.Body, "| Model | claude-opus-5-5-high |") {
		t.Fatalf("switched session should restore claude model, got:\n%s", restoredCard.Body)
	}

	// 7. /model reset restores default.
	beforeSends = len(plat.sentCards)
	router.Handle(platform.Message{Channel: "feishu", ChatID: "c1", UserID: "admin-1", MessageID: "m9", Text: "/model reset"})
	waitForCardSends(t, plat, beforeSends+1)
	plat.mu.Lock()
	resetCard := plat.sentCards[len(plat.sentCards)-1]
	plat.mu.Unlock()
	if resetCard.Title != "🤖 Model Reset" || !strings.Contains(resetCard.Body, "gemini-4-neon-high") {
		t.Fatalf("reset card = %#v", resetCard)
	}
}

func TestRouterModelFetchErrorAndPlainFallback(t *testing.T) {
	eng := &fakeModelEngine{
		listErr: errors.New("not logged in"),
	}
	router, plat := newModelTestRouter(t, eng, false)
	router.Handle(platform.Message{Channel: "dingtalk", ChatID: "c1", UserID: "u1", MessageID: "m1", Text: "/models"})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if plat.replyCount() > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	reply := plat.lastReply()
	if !strings.Contains(reply, "not logged in") || !strings.Contains(reply, "/model <name>") {
		t.Fatalf("plain fallback reply = %q", reply)
	}
}

func TestRouterEffortCommandsAndRunningNotice(t *testing.T) {
	eng := &fakeModelEngine{
		efforts:     []string{"none", "low", "medium", "high", "xhigh", "max"},
		holdTurn:    make(chan struct{}),
		turnStarted: make(chan struct{}, 1),
	}
	router, plat := newModelTestRouter(t, eng, true)

	// Unsupported level returns CardError.
	router.Handle(platform.Message{Channel: "feishu", ChatID: "c1", UserID: "admin-1", MessageID: "m1", Text: "/effort turbo"})
	waitForCardSends(t, plat, 1)
	plat.mu.Lock()
	errCard := plat.sentCards[0]
	plat.mu.Unlock()
	if errCard.Status != platform.CardError || !strings.Contains(errCard.Body, "`xhigh`") {
		t.Fatalf("errCard = %#v", errCard)
	}

	// Group non-admin rejected for both /model and /effort.
	router.Handle(platform.Message{Channel: "feishu", ChatID: "g1", ChatType: "group", UserID: "guest", MessageID: "m2", Text: "/model foo"})
	router.Handle(platform.Message{Channel: "feishu", ChatID: "g1", ChatType: "group", UserID: "guest", MessageID: "m3", Text: "/effort low"})
	waitForCardSends(t, plat, 3)
	plat.mu.Lock()
	if plat.sentCards[1].Status != platform.CardError || plat.sentCards[2].Status != platform.CardError {
		t.Fatalf("expected admin-only errors, got %#v", plat.sentCards[1:])
	}
	plat.mu.Unlock()

	// Start a running turn, then change /effort while it is running -> next-turn notice.
	router.Handle(platform.Message{Channel: "feishu", ChatID: "c1", UserID: "admin-1", MessageID: "m4", Text: "run something"})
	select {
	case <-eng.turnStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for turn to start")
	}

	beforeSends := func() int {
		plat.mu.Lock()
		defer plat.mu.Unlock()
		return len(plat.sentCards)
	}()
	router.Handle(platform.Message{Channel: "feishu", ChatID: "c1", UserID: "admin-1", MessageID: "m5", Text: "/thinking xhigh"})
	waitForCardSends(t, plat, beforeSends+1)
	plat.mu.Lock()
	effortCard := plat.sentCards[len(plat.sentCards)-1]
	plat.mu.Unlock()
	if effortCard.Title != "🧠 Effort Updated" || !strings.Contains(effortCard.Body, "Takes effect on the next turn.") {
		t.Fatalf("effortCard = %#v", effortCard)
	}

	close(eng.holdTurn)

	// Next turn receives the updated effort.
	router.Handle(platform.Message{Channel: "feishu", ChatID: "c1", UserID: "admin-1", MessageID: "m6", Text: "next turn"})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		eng.mu.Lock()
		count := len(eng.seenOpts)
		eng.mu.Unlock()
		if count >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	eng.mu.Lock()
	secondOpts := eng.seenOpts[1]
	eng.mu.Unlock()
	if secondOpts.Effort != "xhigh" || secondOpts.Env["NECTAR_EFFORT"] != "xhigh" {
		t.Fatalf("second turn opts = %#v", secondOpts)
	}

	// /effort reset clears override.
	beforeSends = func() int {
		plat.mu.Lock()
		defer plat.mu.Unlock()
		return len(plat.sentCards)
	}()
	router.Handle(platform.Message{Channel: "feishu", ChatID: "c1", UserID: "admin-1", MessageID: "m7", Text: "/effort reset"})
	waitForCardSends(t, plat, beforeSends+1)
	plat.mu.Lock()
	resetCard := plat.sentCards[len(plat.sentCards)-1]
	plat.mu.Unlock()
	if resetCard.Title != "🧠 Effort Reset" {
		t.Fatalf("resetCard = %#v", resetCard)
	}
}

func TestRouterUnsupportedEffortHint(t *testing.T) {
	eng := &fakeEngine{name: "opencode"}
	router, plat := newModelTestRouter(t, eng, true)
	router.Handle(platform.Message{Channel: "feishu", ChatID: "c1", UserID: "admin-1", MessageID: "m1", Text: "/effort high"})
	waitForCardSends(t, plat, 1)
	plat.mu.Lock()
	card := plat.sentCards[0]
	plat.mu.Unlock()
	if !strings.Contains(card.Body, "#variant") {
		t.Fatalf("expected opencode variant hint, got %#v", card)
	}
}

package core

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zhouyg1992/nectar/internal/core/decision"
	"github.com/zhouyg1992/nectar/internal/engine"
	execguard "github.com/zhouyg1992/nectar/internal/exec"
	"github.com/zhouyg1992/nectar/internal/platform"
)

type fakeQuotaEngine struct {
	mu           sync.Mutex
	name         string
	cached       engine.QuotaSnapshot
	hasCached    bool
	fetched      engine.QuotaSnapshot
	fetchErr     error
	refreshCalls atomic.Int32
	fetchCalls   atomic.Int32
}

func (f *fakeQuotaEngine) Name() string {
	if f.name != "" {
		return f.name
	}
	return "antigravity"
}

func (f *fakeQuotaEngine) Start(context.Context, string, engine.EngineOptions) (<-chan engine.Event, error) {
	ch := make(chan engine.Event, 3)
	ch <- engine.Event{Type: engine.EventSessionStarted, SessionID: "s-quota"}
	ch <- engine.Event{Type: engine.EventMessage, Text: "done"}
	ch <- engine.Event{Type: engine.EventDone}
	close(ch)
	return ch, nil
}

func (f *fakeQuotaEngine) Resume(ctx context.Context, _ string, prompt string, opts engine.EngineOptions) (<-chan engine.Event, error) {
	return f.Start(ctx, prompt, opts)
}

func (f *fakeQuotaEngine) Cancel(context.Context, string) error { return nil }

func (f *fakeQuotaEngine) CachedQuota() (engine.QuotaSnapshot, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cached, f.hasCached
}

func (f *fakeQuotaEngine) FetchQuota(context.Context) (engine.QuotaSnapshot, error) {
	f.fetchCalls.Add(1)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fetchErr != nil {
		return engine.QuotaSnapshot{}, f.fetchErr
	}
	f.cached = f.fetched
	f.hasCached = true
	return f.fetched, nil
}

func (f *fakeQuotaEngine) TriggerQuotaRefresh(context.Context) {
	f.refreshCalls.Add(1)
}

func (f *fakeQuotaEngine) QuotaGroupForModel(snapshot engine.QuotaSnapshot, model string) (engine.QuotaGroup, bool) {
	if len(snapshot.Groups) == 0 {
		return engine.QuotaGroup{}, false
	}
	if strings.Contains(strings.ToLower(model), "claude") && len(snapshot.Groups) > 1 {
		return snapshot.Groups[1], true
	}
	return snapshot.Groups[0], true
}

func TestFormatQuotaCountdown(t *testing.T) {
	now := time.Date(2026, 12, 11, 10, 47, 0, 0, time.UTC)
	cases := []struct {
		reset time.Time
		want  string
	}{
		{reset: time.Time{}, want: ""},
		{reset: now.Add(-time.Minute), want: ""},
		{reset: now, want: ""},
		{reset: now.Add(30 * time.Second), want: "<1m"},
		{reset: now.Add(45 * time.Minute), want: "45m"},
		{reset: now.Add(3*time.Hour + 48*time.Minute), want: "3h48m"},
		{reset: now.Add(2 * time.Hour), want: "2h"},
		{reset: now.Add(2*24*time.Hour + 15*time.Hour), want: "2d15h"},
		{reset: now.Add(3 * 24 * time.Hour), want: "3d"},
	}
	for _, tc := range cases {
		if got := formatQuotaCountdown(tc.reset, now); got != tc.want {
			t.Fatalf("formatQuotaCountdown(%v) = %q, want %q", tc.reset, got, tc.want)
		}
	}
}

func TestFormatQuotaFooter(t *testing.T) {
	now := time.Date(2026, 12, 11, 10, 47, 0, 0, time.UTC)
	group := engine.QuotaGroup{
		Name: "Gemini Models",
		Buckets: []engine.QuotaBucket{
			{Window: "weekly", RemainingFraction: 0.866, ResetTime: now.Add(2*24*time.Hour + 15*time.Hour)},
			{Window: "5h", RemainingFraction: 0.788, ResetTime: now.Add(3*time.Hour + 48*time.Minute)},
		},
	}
	got := formatQuotaFooter(group, now)
	want := "5h: 79%(3h48m) · wk: 87%(2d15h)"
	if got != want {
		t.Fatalf("formatQuotaFooter = %q, want %q", got, want)
	}

	fullGroup := engine.QuotaGroup{
		Name: "Claude and GPT models",
		Buckets: []engine.QuotaBucket{
			{Window: "weekly", RemainingFraction: 1},
			{Window: "5h", RemainingFraction: 1},
		},
	}
	if gotFull := formatQuotaFooter(fullGroup, now); gotFull != "5h: 100% · wk: 100%" {
		t.Fatalf("full footer = %q", gotFull)
	}
}

func TestFormatQuotaDetailCard(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 11, 18, 47, 0, 0, loc)
	snapshot := engine.QuotaSnapshot{
		Groups: []engine.QuotaGroup{
			{
				Name: "Gemini Models",
				Buckets: []engine.QuotaBucket{
					{Window: "weekly", RemainingFraction: 0.87, ResetTime: now.Add(2*24*time.Hour + 15*time.Hour)},
					{Window: "5h", RemainingFraction: 0.79, ResetTime: now.Add(3*time.Hour + 48*time.Minute)},
				},
			},
			{
				Name: "Claude and GPT models",
				Buckets: []engine.QuotaBucket{
					{Window: "5h", RemainingFraction: 1},
					{Window: "weekly", RemainingFraction: 1},
				},
			},
		},
	}
	got := formatQuotaDetailCard(snapshot, now)
	for _, want := range []string{
		"**Gemini Models**",
		"- 5h remaining: **79%** (resets in 3h48m, 22:35)",
		"- Weekly remaining: **87%** (resets in 2d15h, 12-14 09:47)",
		"**Claude and GPT models**",
		"- 5h remaining: **100%**",
		"- Weekly remaining: **100%**",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("detail card missing %q in:\n%s", want, got)
		}
	}
}

func TestCardFooterWithQuota(t *testing.T) {
	got := cardFooterWithQuota("Gemini 4 Neon (High)", 6700*time.Millisecond, &tokenUsage{
		ContextTokens: 16233,
	}, 524288, "5h: 79%(3h48m) · wk: 87%(2d15h)")
	want := "ctx: 16.2k/524.3k (3.1%) · 5h: 79%(3h48m) · wk: 87%(2d15h) · Gemini 4 Neon (High) · 6.7s"
	if got != want {
		t.Fatalf("footer = %q, want %q", got, want)
	}
}

func TestRouterQuotaInFooterStatusAndUsageCommand(t *testing.T) {
	snapshot := engine.QuotaSnapshot{
		Groups: []engine.QuotaGroup{
			{
				Name: "Gemini Models",
				Buckets: []engine.QuotaBucket{
					{Window: "weekly", RemainingFraction: 0.87, ResetTime: time.Now().Add(48 * time.Hour)},
					{Window: "5h", RemainingFraction: 0.79, ResetTime: time.Now().Add(2 * time.Hour)},
				},
			},
			{
				Name: "Claude and GPT models",
				Buckets: []engine.QuotaBucket{
					{Window: "5h", RemainingFraction: 1},
					{Window: "weekly", RemainingFraction: 1},
				},
			},
		},
	}
	plat := &fakePlatform{cards: true}
	eng := &fakeQuotaEngine{
		cached:    snapshot,
		hasCached: true,
		fetched:   snapshot,
	}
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
			ModelName:     "Gemini 4 Neon (High)",
			ContextWindow: 524288,
			AdminUsers:    []string{"admin-1"},
		},
	)

	// 1. /status should show cached Quota even before any session starts and trigger refresh.
	router.Handle(platform.Message{
		Channel:   "feishu",
		ChatID:    "c1",
		UserID:    "admin-1",
		MessageID: "m1",
		Text:      "/status",
	})
	if len(plat.sentCards) != 1 || !strings.Contains(plat.sentCards[0].Body, "| Quota | 5h: 79%(") {
		t.Fatalf("status card = %#v", plat.sentCards)
	}
	if eng.refreshCalls.Load() < 1 {
		t.Fatalf("expected /status to trigger background refresh")
	}

	// 2. Normal turn completion footer includes quota and triggers refresh.
	router.Handle(platform.Message{
		Channel:   "feishu",
		ChatID:    "c1",
		UserID:    "admin-1",
		MessageID: "m2",
		Text:      "hello",
	})
	deadline := time.Now().Add(2 * time.Second)
	var completeFooter string
	for time.Now().Before(deadline) {
		plat.mu.Lock()
		for _, c := range plat.updates {
			if c.Status == platform.CardComplete {
				completeFooter = c.Footer
			}
		}
		plat.mu.Unlock()
		if completeFooter != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(completeFooter, "5h: 79%(") || !strings.Contains(completeFooter, "wk: 87%(") {
		t.Fatalf("complete footer = %q", completeFooter)
	}

	// 3. /usage sends placeholder card and asynchronously updates it with full multi-group quota.
	beforeUpdates := func() int {
		plat.mu.Lock()
		defer plat.mu.Unlock()
		return len(plat.updates)
	}()
	router.Handle(platform.Message{
		Channel:   "feishu",
		ChatID:    "c1",
		UserID:    "admin-1",
		MessageID: "m3",
		Text:      "/usage",
	})
	var usageCard *platform.Card
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		plat.mu.Lock()
		if len(plat.updates) > beforeUpdates {
			card := plat.updates[len(plat.updates)-1]
			usageCard = &card
		}
		plat.mu.Unlock()
		if usageCard != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if usageCard == nil || usageCard.Status != platform.CardInfo ||
		!strings.Contains(usageCard.Body, "**Gemini Models**") ||
		!strings.Contains(usageCard.Body, "**Claude and GPT models**") {
		t.Fatalf("usage card = %#v", usageCard)
	}

	// 4. /quota alias handles fetch errors cleanly.
	eng.mu.Lock()
	eng.fetchErr = errors.New("not logged in")
	eng.mu.Unlock()
	beforeUpdates = func() int {
		plat.mu.Lock()
		defer plat.mu.Unlock()
		return len(plat.updates)
	}()
	router.Handle(platform.Message{
		Channel:   "feishu",
		ChatID:    "c1",
		UserID:    "admin-1",
		MessageID: "m4",
		Text:      "/quota",
	})
	var errCard *platform.Card
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		plat.mu.Lock()
		if len(plat.updates) > beforeUpdates {
			card := plat.updates[len(plat.updates)-1]
			errCard = &card
		}
		plat.mu.Unlock()
		if errCard != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if errCard == nil || errCard.Status != platform.CardError || errCard.Body != "not logged in" {
		t.Fatalf("error quota card = %#v", errCard)
	}

	// 5. Group non-admin is rejected for /usage.
	beforeCards := len(plat.sentCards)
	router.Handle(platform.Message{
		Channel:   "feishu",
		ChatID:    "g1",
		ChatType:  "group",
		UserID:    "guest",
		MessageID: "m5",
		Text:      "/usage",
	})
	if len(plat.sentCards) <= beforeCards || plat.sentCards[len(plat.sentCards)-1].Status != platform.CardError {
		t.Fatalf("expected admin-only error card, got %#v", plat.sentCards)
	}
}

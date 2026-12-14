package core

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/zhouyg1992/nectar/internal/engine"
	"github.com/zhouyg1992/nectar/internal/platform"
)

func (r *Router) quotaProvider() engine.QuotaProvider {
	provider, ok := r.engine.(engine.QuotaProvider)
	if !ok {
		return nil
	}
	return provider
}

func (r *Router) cachedQuotaSummary(model string) string {
	provider := r.quotaProvider()
	if provider == nil {
		return ""
	}
	snapshot, ok := provider.CachedQuota()
	if !ok {
		return ""
	}
	group, ok := provider.QuotaGroupForModel(snapshot, model)
	if !ok {
		return ""
	}
	return formatQuotaFooter(group, time.Now())
}

func (r *Router) triggerQuotaRefresh() {
	if provider := r.quotaProvider(); provider != nil {
		provider.TriggerQuotaRefresh(r.ctx)
	}
}

func (r *Router) footer(model string, elapsed time.Duration, usage *tokenUsage, contextWindow int) string {
	return cardFooterWithQuota(model, elapsed, usage, contextWindow, r.cachedQuotaSummary(model))
}

func (r *Router) handleUsageCommand(key SessionKey, msg platform.Message) {
	if !r.canManageSessions(msg) {
		r.sendCommandResult(msg, platform.CardError, "⚠️ Admin Only", "Only configured admin users can inspect quota in group chats.")
		return
	}
	provider := r.quotaProvider()
	if provider == nil {
		r.sendCommandResult(msg, platform.CardInfo, "📊 Account Quota",
			fmt.Sprintf("Quota reporting is not supported by the current engine (%s).", r.engine.Name()))
		return
	}

	cardID := ""
	if caps := r.platform.Capabilities(); caps.Card && caps.Streaming {
		reply := replyTarget(msg)
		reply.Card = &platform.Card{
			Status: platform.CardThinking,
			Title:  "📊 Account Quota",
			Body:   "⏳ Fetching account quota…",
		}
		if id, err := r.platform.Send(r.ctx, reply); err != nil {
			r.logger.Debug("send initial quota card failed", "chat", msg.ChatID, "error", err)
		} else {
			cardID = id
		}
	}

	go r.fetchAndRenderQuota(key, msg, provider, cardID)
}

func (r *Router) fetchAndRenderQuota(key SessionKey, msg platform.Message, provider engine.QuotaProvider, cardID string) {
	snapshot, err := provider.FetchQuota(r.ctx)

	var card *platform.Card
	var fallback string
	if err != nil {
		fallback = err.Error()
		card = &platform.Card{
			Status: platform.CardError,
			Title:  "⚠️ Quota Unavailable",
			Body:   fallback,
		}
	} else {
		body := formatQuotaDetailCard(snapshot, time.Now())
		fallback = body
		card = &platform.Card{
			Status: platform.CardInfo,
			Title:  "📊 Account Quota",
			Body:   body,
			Footer: displayModelName(r.resolvedModelForKey(key)),
		}
	}

	if cardID != "" {
		reply := replyTarget(msg)
		reply.Card = card
		if err := r.platform.Update(r.ctx, cardID, reply); err == nil {
			return
		} else {
			r.logger.Debug("update quota card failed", "chat", msg.ChatID, "error", err)
		}
	}
	r.sendCardOrText(msg, card, fallback)
}

func cardFooterWithQuota(model string, elapsed time.Duration, usage *tokenUsage, contextWindow int, quotaSummary string) string {
	model = displayModelName(model)
	parts := make([]string, 0, 4)
	if usage != nil {
		if line := formatContextUsage(usage, contextWindow); line != "" {
			parts = append(parts, "ctx: "+line)
		}
	}
	if strings.TrimSpace(quotaSummary) != "" {
		parts = append(parts, strings.TrimSpace(quotaSummary))
	}
	parts = append(parts, model, fmt.Sprintf("%.1fs", elapsed.Seconds()))
	return strings.Join(parts, " · ")
}

func formatQuotaFooter(group engine.QuotaGroup, now time.Time) string {
	buckets := orderedQuotaBuckets(group.Buckets)
	if len(buckets) == 0 {
		return ""
	}
	parts := make([]string, 0, len(buckets))
	for _, bucket := range buckets {
		label := quotaShortWindowLabel(bucket.Window)
		if label == "" {
			continue
		}
		pct := formatQuotaPercent(bucket.RemainingFraction)
		if countdown := formatQuotaCountdown(bucket.ResetTime, now); countdown != "" {
			parts = append(parts, fmt.Sprintf("%s: %s(%s)", label, pct, countdown))
		} else {
			parts = append(parts, fmt.Sprintf("%s: %s", label, pct))
		}
	}
	return strings.Join(parts, " · ")
}

func formatQuotaDetailCard(snapshot engine.QuotaSnapshot, now time.Time) string {
	sections := make([]string, 0, len(snapshot.Groups))
	for _, group := range snapshot.Groups {
		lines := make([]string, 0, len(group.Buckets)+1)
		title := strings.TrimSpace(group.Name)
		if title == "" {
			title = "Quota"
		}
		lines = append(lines, "**"+title+"**")

		for _, bucket := range orderedQuotaBuckets(group.Buckets) {
			label := quotaDetailLabel(bucket)
			pct := formatQuotaPercent(bucket.RemainingFraction)
			if countdown := formatQuotaCountdown(bucket.ResetTime, now); countdown != "" {
				clock := formatQuotaClock(bucket.ResetTime, now)
				lines = append(lines, fmt.Sprintf("- %s: **%s** (resets in %s, %s)", label, pct, countdown, clock))
			} else {
				lines = append(lines, fmt.Sprintf("- %s: **%s**", label, pct))
			}
		}
		sections = append(sections, strings.Join(lines, "\n"))
	}
	return strings.Join(sections, "\n\n")
}

func orderedQuotaBuckets(buckets []engine.QuotaBucket) []engine.QuotaBucket {
	if len(buckets) <= 1 {
		return buckets
	}
	ordered := make([]engine.QuotaBucket, 0, len(buckets))
	for _, target := range []string{"5h", "weekly"} {
		for _, bucket := range buckets {
			if strings.EqualFold(strings.TrimSpace(bucket.Window), target) {
				ordered = append(ordered, bucket)
			}
		}
	}
	for _, bucket := range buckets {
		w := strings.ToLower(strings.TrimSpace(bucket.Window))
		if w != "5h" && w != "weekly" {
			ordered = append(ordered, bucket)
		}
	}
	return ordered
}

func quotaShortWindowLabel(window string) string {
	switch strings.ToLower(strings.TrimSpace(window)) {
	case "5h":
		return "5h"
	case "weekly":
		return "wk"
	default:
		return strings.TrimSpace(window)
	}
}

func quotaDetailLabel(bucket engine.QuotaBucket) string {
	switch strings.ToLower(strings.TrimSpace(bucket.Window)) {
	case "5h":
		return "5h remaining"
	case "weekly":
		return "Weekly remaining"
	default:
		if strings.TrimSpace(bucket.Name) != "" {
			return strings.TrimSpace(bucket.Name)
		}
		return strings.TrimSpace(bucket.Window)
	}
}

func formatQuotaPercent(fraction float64) string {
	pct := int(math.Round(fraction * 100))
	if pct < 0 {
		pct = 0
	} else if pct > 100 {
		pct = 100
	}
	return fmt.Sprintf("%d%%", pct)
}

func formatQuotaCountdown(reset time.Time, now time.Time) string {
	if reset.IsZero() || !reset.After(now) {
		return ""
	}
	d := reset.Sub(now)
	if d < time.Minute {
		return "<1m"
	}
	mins := int((d + 30*time.Second) / time.Minute)
	if mins < 1 {
		mins = 1
	}
	if mins >= 24*60 {
		days := mins / (24 * 60)
		hours := (mins % (24 * 60)) / 60
		if hours > 0 {
			return fmt.Sprintf("%dd%dh", days, hours)
		}
		return fmt.Sprintf("%dd", days)
	}
	if mins >= 60 {
		hours := mins / 60
		rem := mins % 60
		if rem > 0 {
			return fmt.Sprintf("%dh%dm", hours, rem)
		}
		return fmt.Sprintf("%dh", hours)
	}
	return fmt.Sprintf("%dm", mins)
}

func formatQuotaClock(reset time.Time, now time.Time) string {
	localReset := reset.In(now.Location())
	localNow := now.In(now.Location())
	if localReset.Year() == localNow.Year() && localReset.YearDay() == localNow.YearDay() {
		return localReset.Format("15:04")
	}
	return localReset.Format("01-02 15:04")
}

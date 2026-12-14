package core

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/zhouyg1992/nectar/internal/engine"
	"github.com/zhouyg1992/nectar/internal/platform"
)

const maxDisplayedModels = 50

// handleModelCommand returns true when text was a /model or /effort command.
func (r *Router) handleModelCommand(key SessionKey, msg platform.Message, text string) bool {
	if arg, ok := commandArg(text, "/model", "/models"); ok {
		if !r.canManageSessions(msg) {
			r.sendCommandResult(msg, platform.CardError, "⚠️ Admin Only", "Only configured admin users can change models in group chats.")
			return true
		}
		r.handleModel(key, msg, arg)
		return true
	}

	if arg, ok := commandArg(text, "/effort", "/thinking"); ok {
		if !r.canManageSessions(msg) {
			r.sendCommandResult(msg, platform.CardError, "⚠️ Admin Only", "Only configured admin users can change reasoning effort in group chats.")
			return true
		}
		r.handleEffort(key, msg, arg)
		return true
	}

	return false
}

func (r *Router) handleModel(key SessionKey, msg platform.Message, arg string) {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		r.startModelList(key, msg, "")
		return
	}

	fields := strings.Fields(arg)
	if len(fields) > 0 && (strings.EqualFold(fields[0], "search") || strings.EqualFold(fields[0], "find")) {
		keyword := strings.TrimSpace(strings.TrimPrefix(arg, fields[0]))
		if keyword == "" {
			r.sendCommandResult(msg, platform.CardError, "⚠️ Usage", "Usage: `/model search <keyword>`")
			return
		}
		r.startModelList(key, msg, keyword)
		return
	}

	if strings.EqualFold(arg, "reset") || strings.EqualFold(arg, "default") {
		r.resetSessionModel(key, msg)
		return
	}

	chosenID := arg
	chosenLabel := ""
	if idx, ok := parseModelIndex(arg); ok {
		list := r.getModelList(key)
		if len(list) == 0 {
			if provider, hasProvider := r.modelProvider(); hasProvider {
				fetched, err := provider.ListModels(r.ctx)
				if err != nil {
					r.sendCommandResult(msg, platform.CardError, "⚠️ Model Switch Failed", "Could not fetch model list: "+err.Error()+"\n\nYou can still pass an explicit model name: `/model <name>`.")
					return
				}
				r.setModelList(key, fetched)
				list = fetched
			}
		}
		if len(list) == 0 {
			r.sendCommandResult(msg, platform.CardError, "⚠️ No Model List", "No model list is available for this engine. Use `/model <name>` directly.")
			return
		}
		if idx < 1 || idx > len(list) {
			r.sendCommandResult(msg, platform.CardError, "⚠️ Model Out of Range", fmt.Sprintf("Model #%d is out of range (1-%d). Run `/model` to see available numbers.", idx, len(list)))
			return
		}
		chosen := list[idx-1]
		chosenID = chosen.ID
		chosenLabel = chosen.DisplayName
	} else {
		for _, item := range r.getModelList(key) {
			if strings.EqualFold(item.ID, arg) || (item.DisplayName != "" && strings.EqualFold(item.DisplayName, arg)) {
				chosenID = item.ID
				chosenLabel = item.DisplayName
				break
			}
		}
	}

	session, err := r.sessions.EnsureActive(key, "")
	if err != nil {
		r.sendCommandResult(msg, platform.CardError, "⚠️ Session Error", "Could not access active session: "+err.Error())
		return
	}
	if err := r.sessions.SetModel(session.ID, chosenID); err != nil {
		r.sendCommandResult(msg, platform.CardError, "⚠️ Model Switch Failed", err.Error())
		return
	}
	r.triggerQuotaRefresh()

	body := fmt.Sprintf("Session **%s** (`%s`) model set to `%s`.", session.DisplayName(), shortSessionID(session.ID), chosenID)
	if chosenLabel != "" && !strings.EqualFold(chosenLabel, chosenID) {
		body = fmt.Sprintf("Session **%s** (`%s`) model set to **%s** (`%s`).", session.DisplayName(), shortSessionID(session.ID), chosenLabel, chosenID)
	}
	if r.isSessionRunning(session.ID) {
		body += "\n\nTakes effect on the next turn."
	}
	body += "\n\nUse `/model reset` to restore the default (`" + r.resolvedModel() + "`)."
	r.sendCommandResult(msg, platform.CardInfo, "🤖 Model Switched", body)
}

func (r *Router) resetSessionModel(key SessionKey, msg platform.Message) {
	session, ok := r.sessions.Active(key)
	defaultModel := r.resolvedModel()
	if !ok || strings.TrimSpace(session.Model) == "" {
		r.sendCommandResult(msg, platform.CardInfo, "🤖 Model Reset", fmt.Sprintf("Already using the default model (`%s`).", defaultModel))
		return
	}
	if err := r.sessions.SetModel(session.ID, ""); err != nil {
		r.sendCommandResult(msg, platform.CardError, "⚠️ Model Reset Failed", err.Error())
		return
	}
	r.triggerQuotaRefresh()
	body := fmt.Sprintf("Session **%s** (`%s`) restored to the default model (`%s`).", session.DisplayName(), shortSessionID(session.ID), defaultModel)
	if r.isSessionRunning(session.ID) {
		body += "\n\nTakes effect on the next turn."
	}
	r.sendCommandResult(msg, platform.CardInfo, "🤖 Model Reset", body)
}

func (r *Router) startModelList(key SessionKey, msg platform.Message, filter string) {
	provider, ok := r.modelProvider()
	if !ok {
		if filter != "" {
			r.sendCommandResult(msg, platform.CardInfo, "🤖 Models",
				fmt.Sprintf("Model listing is not supported by %s. Use `/model <name>` directly.", r.engine.Name()))
			return
		}
		r.sendCommandResult(msg, platform.CardInfo, "🤖 Model", r.currentModelSummary(key, false))
		return
	}

	cardID := ""
	if caps := r.platform.Capabilities(); caps.Card && caps.Streaming {
		reply := replyTarget(msg)
		reply.Card = &platform.Card{
			Status: platform.CardThinking,
			Title:  "🤖 Models",
			Body:   "⏳ Fetching available models…",
		}
		if id, err := r.platform.Send(r.ctx, reply); err != nil {
			r.logger.Debug("send initial models card failed", "chat", msg.ChatID, "error", err)
		} else {
			cardID = id
		}
	}

	go r.fetchAndRenderModels(key, msg, provider, filter, cardID)
}

func (r *Router) fetchAndRenderModels(key SessionKey, msg platform.Message, provider engine.ModelProvider, filter, cardID string) {
	models, err := provider.ListModels(r.ctx)

	var card *platform.Card
	var fallback string
	if err != nil {
		body := r.currentModelSummary(key, false) + "\n\n⚠️ Could not list models: " + err.Error() + "\nYou can still switch directly with `/model <name>`."
		fallback = body
		card = &platform.Card{
			Status: platform.CardInfo,
			Title:  "🤖 Models",
			Body:   body,
			Footer: displayModelName(r.resolvedModelForKey(key)),
		}
	} else {
		filtered := filterModels(models, filter)
		r.setModelList(key, filtered)
		body := r.formatModelListBody(key, filtered, filter)
		fallback = body
		card = &platform.Card{
			Status: platform.CardInfo,
			Title:  "🤖 Models",
			Body:   body,
			Footer: displayModelName(r.resolvedModelForKey(key)),
		}
	}

	if cardID != "" {
		reply := replyTarget(msg)
		reply.Card = card
		if updateErr := r.platform.Update(r.ctx, cardID, reply); updateErr == nil {
			return
		} else {
			r.logger.Debug("update models card failed", "chat", msg.ChatID, "error", updateErr)
		}
	}
	r.sendCardOrText(msg, card, fallback)
}

func (r *Router) currentModelSummary(key SessionKey, hasList bool) string {
	activeModel := r.resolvedModelForKey(key)
	defaultModel := r.resolvedModel()
	source := "default"
	if session, ok := r.sessions.Active(key); ok && strings.TrimSpace(session.Model) != "" {
		source = "session override"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "**Current model:** `%s` (%s)", activeModel, source)
	if source == "session override" {
		fmt.Fprintf(&b, "\n**Default model:** `%s`", defaultModel)
	}
	if !hasList {
		b.WriteString("\n\nUse `/model <name>` to switch, or `/model reset` to restore the default.")
	}
	return b.String()
}

func (r *Router) formatModelListBody(key SessionKey, models []engine.ModelInfo, filter string) string {
	var b strings.Builder
	b.WriteString(r.currentModelSummary(key, true))
	b.WriteString("\n\n")

	if filter != "" {
		fmt.Fprintf(&b, "**Matches for `%s`:**\n\n", filter)
	}

	if len(models) == 0 {
		if filter != "" {
			fmt.Fprintf(&b, "No models matched `%s`. Run `/model` to list all models or `/model <name>` directly.", filter)
		} else {
			b.WriteString("No models reported by this engine. Use `/model <name>` to set one explicitly.")
		}
		return b.String()
	}

	activeModel := r.resolvedModelForKey(key)
	total := len(models)
	shown := models
	if len(shown) > maxDisplayedModels {
		shown = shown[:maxDisplayedModels]
	}

	b.WriteString("| # | Model | Details |\n")
	b.WriteString("|---|---|---|\n")
	for i, item := range shown {
		var tags []string
		if item.DisplayName != "" && !strings.EqualFold(item.DisplayName, item.ID) {
			tags = append(tags, item.DisplayName)
		}
		if item.Description != "" {
			tags = append(tags, item.Description)
		}
		if strings.EqualFold(item.ID, activeModel) || (item.DisplayName != "" && strings.EqualFold(item.DisplayName, activeModel)) {
			tags = append(tags, "active")
		} else if item.IsDefault {
			tags = append(tags, "default")
		}
		details := strings.Join(tags, " · ")
		if details == "" {
			details = "—"
		}
		fmt.Fprintf(&b, "| %d | `%s` | %s |\n", i+1, markdownCell(item.ID), markdownCell(details))
	}

	if total > len(shown) {
		fmt.Fprintf(&b, "\n… showing %d of %d; use `/model search <keyword>` to narrow results.\n", len(shown), total)
	}
	b.WriteString("\nUse `/model <#>` or `/model <name>` to switch, `/model search <keyword>` to filter, or `/model reset` to restore default.")
	return strings.TrimSpace(b.String())
}

func (r *Router) handleEffort(key SessionKey, msg platform.Message, arg string) {
	provider, ok := r.effortProvider()
	var supported []string
	if ok {
		supported = provider.SupportedEfforts()
	}
	if !ok || len(supported) == 0 {
		r.sendCommandResult(msg, platform.CardInfo, "🧠 Reasoning Effort", r.unsupportedEffortMessage())
		return
	}

	arg = strings.TrimSpace(arg)
	if arg == "" {
		r.sendCommandResult(msg, platform.CardInfo, "🧠 Reasoning Effort", r.currentEffortSummary(key, supported))
		return
	}

	if strings.EqualFold(arg, "reset") || strings.EqualFold(arg, "default") {
		session, hasSession := r.sessions.Active(key)
		defaultEffort := r.defaultEffort()
		if !hasSession || strings.TrimSpace(session.Effort) == "" {
			r.sendCommandResult(msg, platform.CardInfo, "🧠 Effort Reset", effortDefaultLabel(defaultEffort))
			return
		}
		if err := r.sessions.SetEffort(session.ID, ""); err != nil {
			r.sendCommandResult(msg, platform.CardError, "⚠️ Effort Reset Failed", err.Error())
			return
		}
		body := fmt.Sprintf("Session **%s** (`%s`) reasoning effort restored to %s.", session.DisplayName(), shortSessionID(session.ID), effortDisplayValue(defaultEffort))
		if r.isSessionRunning(session.ID) {
			body += "\n\nTakes effect on the next turn."
		}
		r.sendCommandResult(msg, platform.CardInfo, "🧠 Effort Reset", body)
		return
	}

	level := strings.ToLower(arg)
	if !containsFold(supported, level) {
		r.sendCommandResult(msg, platform.CardError, "⚠️ Unsupported Effort",
			fmt.Sprintf("Unsupported effort level `%s` for %s.\n\nSupported levels: %s", level, r.engine.Name(), formatCodeList(supported)))
		return
	}

	session, err := r.sessions.EnsureActive(key, "")
	if err != nil {
		r.sendCommandResult(msg, platform.CardError, "⚠️ Session Error", "Could not access active session: "+err.Error())
		return
	}
	if err := r.sessions.SetEffort(session.ID, level); err != nil {
		r.sendCommandResult(msg, platform.CardError, "⚠️ Effort Update Failed", err.Error())
		return
	}

	body := fmt.Sprintf("Session **%s** (`%s`) reasoning effort set to `%s`.", session.DisplayName(), shortSessionID(session.ID), level)
	if r.isSessionRunning(session.ID) {
		body += "\n\nTakes effect on the next turn."
	}
	body += "\n\nUse `/effort reset` to restore the default."
	r.sendCommandResult(msg, platform.CardInfo, "🧠 Effort Updated", body)
}

func (r *Router) currentEffortSummary(key SessionKey, supported []string) string {
	active := r.resolvedEffortForKey(key)
	defaultEffort := r.defaultEffort()
	source := "default"
	if session, ok := r.sessions.Active(key); ok && strings.TrimSpace(session.Effort) != "" {
		source = "session override"
	}

	var b strings.Builder
	if active == "" {
		b.WriteString("**Current effort:** engine default")
	} else {
		fmt.Fprintf(&b, "**Current effort:** `%s` (%s)", active, source)
	}
	if source == "session override" {
		fmt.Fprintf(&b, "\n**Default effort:** %s", effortDisplayValue(defaultEffort))
	}
	fmt.Fprintf(&b, "\n**Supported levels:** %s", formatCodeList(supported))
	b.WriteString("\n\nUse `/effort <level>` to change, or `/effort reset` to restore the default.")
	return b.String()
}

func (r *Router) unsupportedEffortMessage() string {
	switch strings.ToLower(strings.TrimSpace(r.engine.Name())) {
	case "opencode":
		return "OpenCode does not use a standalone effort flag. Configure variants in the model ID instead (for example `/model provider/model#variant`)."
	case "cursor":
		return "Cursor encodes reasoning effort in the model ID itself. Use `/model` to select an effort variant."
	default:
		return fmt.Sprintf("Standalone reasoning effort is not supported by %s.", r.engine.Name())
	}
}

func (r *Router) modelProvider() (engine.ModelProvider, bool) {
	provider, ok := r.engine.(engine.ModelProvider)
	return provider, ok
}

func (r *Router) effortProvider() (engine.EffortProvider, bool) {
	provider, ok := r.engine.(engine.EffortProvider)
	return provider, ok
}

func (r *Router) setModelList(key SessionKey, models []engine.ModelInfo) {
	r.modelMu.Lock()
	r.modelLists[key] = append([]engine.ModelInfo(nil), models...)
	r.modelMu.Unlock()
}

func (r *Router) getModelList(key SessionKey) []engine.ModelInfo {
	r.modelMu.Lock()
	defer r.modelMu.Unlock()
	return append([]engine.ModelInfo(nil), r.modelLists[key]...)
}

func parseModelIndex(arg string) (int, bool) {
	trimmed := strings.TrimSpace(arg)
	trimmed = strings.TrimPrefix(trimmed, "#")
	if trimmed == "" {
		return 0, false
	}
	value, err := strconv.Atoi(trimmed)
	if err != nil {
		return 0, false
	}
	return value, true
}

func filterModels(models []engine.ModelInfo, keyword string) []engine.ModelInfo {
	keyword = strings.ToLower(strings.TrimSpace(keyword))
	if keyword == "" {
		return append([]engine.ModelInfo(nil), models...)
	}
	out := make([]engine.ModelInfo, 0, len(models))
	for _, item := range models {
		if strings.Contains(strings.ToLower(item.ID), keyword) ||
			strings.Contains(strings.ToLower(item.DisplayName), keyword) ||
			strings.Contains(strings.ToLower(item.Description), keyword) {
			out = append(out, item)
		}
	}
	return out
}

func containsFold(items []string, target string) bool {
	for _, item := range items {
		if strings.EqualFold(item, target) {
			return true
		}
	}
	return false
}

func formatCodeList(items []string) string {
	parts := make([]string, 0, len(items))
	for _, item := range items {
		parts = append(parts, "`"+item+"`")
	}
	return strings.Join(parts, ", ")
}

func effortDisplayValue(effort string) string {
	if strings.TrimSpace(effort) == "" {
		return "engine default"
	}
	return "`" + effort + "`"
}

func effortDefaultLabel(effort string) string {
	if strings.TrimSpace(effort) == "" {
		return "Already using the engine default reasoning effort."
	}
	return fmt.Sprintf("Already using the default reasoning effort (`%s`).", effort)
}

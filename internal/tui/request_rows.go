package tui

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/fm39hz/gobroom/internal/control"
)

// usageEntries shows one row per client request. The daemon records one event
// per attempt, so a request that fell back arrives as several events that
// share an invocation.
func usageEntries(values []usageRecord, providers []providerNode) []entry {
	var requests [][]usageRecord // newest first, attempts in dispatch order
	known := map[string]int{}
	for _, value := range values {
		index, ok := known[value.InvocationID]
		if !ok || value.InvocationID == "" {
			index = len(requests)
			known[value.InvocationID] = index
			requests = append(requests, nil)
		}
		requests[index] = append(requests[index], value)
	}
	entries := make([]entry, 0, len(requests))
	for _, attempts := range requests {
		slices.SortFunc(attempts, func(a, b usageRecord) int { return int(a.ID - b.ID) })
		entries = append(entries, usageEntry(attempts, providers))
	}
	return entries
}

func usageEntry(attempts []usageRecord, providers []providerNode) entry {
	last := attempts[len(attempts)-1]
	provider := func(value usageRecord) string { return providerLabel(value.ProviderNodeID, providers) }
	var total int64
	timed := false
	for _, attempt := range attempts {
		if attempt.LatencyMS != nil {
			total, timed = total+*attempt.LatencyMS, true
		}
	}
	took := when(timed, durationText(total))
	at, _ := time.Parse(time.RFC3339Nano, last.Timestamp)
	clock := ""
	if !at.IsZero() {
		clock = shortTime(at)
	}

	summary, verdict := "", ""
	switch last.Status {
	case "ok":
		var failed []string
		for _, attempt := range attempts[:len(attempts)-1] {
			if name := provider(attempt); !slices.Contains(failed, name) {
				failed = append(failed, name)
			}
		}
		served := provider(last)
		summary = join("✓ "+clock, took, served+when(len(failed) > 0, " after "+strings.Join(failed, ", ")))
		verdict = "✓ Answered" + when(served != "", " by "+served) + when(len(attempts) > 1, " after "+plural(len(attempts)-1, "failed attempt"))
	case "cancelled":
		summary = join("– "+clock, "cancelled", provider(last))
		verdict = "– Cancelled by the client" + when(timed, " after "+took)
	case "error":
		summary = join("✗ "+clock, failureReason(last), provider(last))
		verdict = "✗ Failed" + when(len(attempts) > 1, " on "+plural(len(attempts), "attempt")) + " · " + failureReason(last)
	default:
		summary, verdict = join(last.Status, clock, took), join("Request", last.Status)
	}

	r := newReport(verdict)
	r.row("Asked for", join(last.LogicalModel, requestClassLabel(last.RequestClass)))
	r.row("When", localTime(last.Timestamp))
	first, speed := "", ""
	if last.TTFTMS != nil {
		first = "first token after " + durationText(*last.TTFTMS)
	}
	if last.OutputTokensPerSecond != nil {
		speed = fmt.Sprintf("%.0f tokens/s", *last.OutputTokensPerSecond)
	}
	r.row("Took", join(took, first, speed))
	r.row("Tokens", tokensText(last))
	if last.EstimatedCost != nil {
		r.row("Cost", fmt.Sprintf("%.6f", *last.EstimatedCost))
	}
	for _, issue := range last.AccountingIssues {
		r.row("Accounting", "incomplete · "+strings.ReplaceAll(issue.Code, "_", " "))
	}

	r.section(when(len(attempts) == 1, "Route") + when(len(attempts) > 1, "Routes tried, in order"))
	for _, attempt := range attempts {
		mark := map[string]string{"ok": "✓", "cancelled": "–", "error": "✗"}[attempt.Status]
		duration := ""
		if attempt.LatencyMS != nil && len(attempts) > 1 {
			duration = durationText(*attempt.LatencyMS)
		}
		r.line(strings.TrimSpace(mark + " " + join(provider(attempt), attempt.ExternalModel, duration)))
		r.nested("account", attempt.ConnectionName)
		if attempt.Status == "error" {
			r.nested("reason", strings.TrimPrefix(failureReason(attempt), "reason "))
		}
	}
	r.adaptation(last.CompatibilityPlan, last.CompatibilityLosses)
	item := entry{key: fmt.Sprintf("%d", last.ID), title: last.LogicalModel, summary: summary, payload: last}
	item.show(r)
	return item
}

func (r *report) nested(label, text string) {
	if text != "" {
		label = fmt.Sprintf("    %-8s ", label)
		r.write(label+text, muted.Render(label)+text)
	}
}

func failureReason(value usageRecord) string {
	if value.Failure == nil {
		return "reason not recorded"
	}
	return causeText(string(value.Failure.Cause)) + when(value.Failure.Status > 0, fmt.Sprintf(" (HTTP %d)", value.Failure.Status))
}

func tokensText(value usageRecord) string {
	count := func(tokens *int64, name string) string {
		if tokens == nil {
			return ""
		}
		return countText(*tokens) + " " + name
	}
	input, output := count(value.InputTokens, "in"), count(value.OutputTokens, "out")
	if cached := value.CachedReadTokens; cached != nil && *cached > 0 && input != "" {
		if total := *value.InputTokens; total >= *cached {
			input += fmt.Sprintf(" (%d%% from cache)", *cached*100/total)
		} else {
			input += " (" + countText(*cached) + " from cache)"
		}
	}
	if value.ReasoningTokens != nil && *value.ReasoningTokens > 0 && output != "" {
		output += " (" + countText(*value.ReasoningTokens) + " reasoning)"
	}
	return join(input, output)
}

// adaptation reports only what the request did not keep. Most requests keep
// everything, and then there is nothing to say.
func (r *report) adaptation(plan *control.CompatibilityPlanSummary, losses []control.LossRecord) {
	if plan == nil {
		return
	}
	converted, changed := false, []string{}
	for _, mapping := range plan.Mappings {
		switch mapping.Disposition {
		case "", "preserved":
		case "translated":
			converted = true
		default:
			changed = append(changed, join(strings.ReplaceAll(mapping.Facet, ".", " "), cmp.Or(mapping.Reason, string(mapping.Disposition))))
		}
	}
	if len(losses) > 0 {
		changed = nil // a loss states the values behind the changed facet
		for _, loss := range losses {
			changed = append(changed, lossText(loss))
		}
	}
	var steps []string
	for _, step := range plan.RequestTransformSteps {
		steps = append(steps, step.TransformRef.ID)
	}
	for _, step := range plan.ResponseTransformSteps {
		steps = append(steps, step.TransformRef.ID+" (answer)")
	}
	var artifacts []string
	for _, transfer := range plan.ArtifactTransfers {
		artifacts = append(artifacts, transfer.TypeRef.ID+" → "+transfer.TargetProvider.ID)
	}
	if !converted && len(changed)+len(steps)+len(artifacts)+len(plan.TransformFailures) == 0 {
		return
	}
	if len(changed) > 0 {
		r.section("The provider did not get exactly what was asked")
		for _, text := range changed {
			r.bad("! " + text)
		}
	} else {
		r.section("Converted to the provider's format, nothing lost")
	}
	r.row("Transforms", strings.Join(steps, ", "))
	r.row("Files", strings.Join(artifacts, ", "))
	for _, failure := range plan.TransformFailures {
		r.bad("! transform " + join(failure.BindingID, strings.ReplaceAll(string(failure.Reason), "_", " "), "skipped"))
	}
}

// lossText says a loss such as "codex.output-limit-unavailable" in words.
func lossText(loss control.LossRecord) string {
	name := loss.ID
	if _, rest, ok := strings.Cut(name, "."); ok {
		name = rest
	}
	asked, got := lossValue(loss.Requested), lossValue(loss.Effective)
	return join(strings.ReplaceAll(name, "-", " "), when(asked != "", "asked "+asked), when(got != "", "got "+got))
}

func lossValue(value any) string {
	switch value := value.(type) {
	case nil:
		return ""
	case float64:
		if value != float64(int64(value)) {
			return fmt.Sprint(value)
		}
		return countText(int64(value))
	case map[string]any: // the same value under each of its wire names
		var texts []string
		for _, item := range value {
			if text := lossValue(item); text != "" && !slices.Contains(texts, text) {
				texts = append(texts, text)
			}
		}
		slices.Sort(texts)
		return strings.Join(texts, ", ")
	}
	text, _ := scalar(value)
	return text
}

func logEntries(values []logRecord) []entry {
	entries := make([]entry, 0, len(values))
	for index, value := range values {
		item := logEntry(value)
		item.key = fmt.Sprintf("%d", index)
		entries = append(entries, item)
	}
	return entries
}

func logEntry(value logRecord) entry {
	clock := ""
	if !value.At.IsZero() {
		clock = shortTime(value.At)
	}
	item := entry{payload: value}
	var r *report
	switch {
	case value.Route != "":
		reason := causeText(value.Cause)
		item.title, item.summary = "✗ "+value.Route, join(clock, reason, value.Error)
		r = newReport("✗ " + value.Route + " failed" + when(reason != "", " · "+reason))
		if value.Error != "" {
			r.line(value.Error)
		}
		r.line("")
		r.row("Asked for", value.Model)
		if value.UpstreamStatus > 0 {
			r.row("Provider", fmt.Sprintf("answered HTTP %d", value.UpstreamStatus))
		}
		switch value.Next {
		case "fallback":
			r.row("Then", "the next route was tried")
		case "stop":
			r.row("Then", "the request ended here")
		}
		if value.Effect == "accepted" || value.Effect == "unknown" {
			r.row("Warning", "the provider may already have done the work")
		}
	case value.RequestID != "":
		mark, outcome := "✓", "answered"
		if value.Status >= 400 || value.Error != "" {
			mark, outcome = "✗", "failed"
		}
		name := value.Model
		if name == "" {
			name = strings.TrimSpace(value.Method + " " + value.Path)
		}
		item.title = mark + " " + name
		item.summary = join(clock, when(value.Status >= 400, fmt.Sprintf("HTTP %d", value.Status)), value.Error, when(value.Error == "", durationText(value.DurationMS)))
		r = newReport(mark + " Request " + outcome + fmt.Sprintf(" · HTTP %d", value.Status))
		if value.Error != "" {
			r.line(value.Error)
		}
		r.line("")
		r.row("Asked for", join(value.Model, when(value.Operation != "chat.generate", string(value.Operation))))
		r.row("Endpoint", strings.TrimSpace(value.Method+" "+value.Path))
		r.row("Sent back", when(value.Bytes > 0, bytesText(value.Bytes)))
	default:
		item.title, item.summary = value.Message, join(clock, when(value.Level != "info", value.Level), value.Error)
		r = newReport(value.Message)
		if value.Error != "" {
			r.bad(value.Error)
		}
		r.line("")
		r.row("Level", value.Level)
	}
	r.row("When", fullTime(value.At))
	if value.RequestID != "" {
		r.row("Took", durationText(value.DurationMS))
	}
	r.ids("Request", value.RequestID, "Connection", value.Connection)
	item.show(r)
	return item
}

// requestClassLabel condenses the routing class of a request to what sets it
// apart. Plain chat is the normal case and is not mentioned.
func requestClassLabel(raw string) string {
	var class struct {
		Operation struct {
			ID string `json:"id"`
		} `json:"operation"`
		Format                                                       string `json:"format"`
		Stream, Vision, Audio, Video, PDF, Tools, RequireExactEffort bool
		Thinking, Context                                            string
		MinimumContextTokens                                         int64
	}
	if raw == "" || json.Unmarshal([]byte(raw), &class) != nil {
		return raw
	}
	return join(
		when(class.Operation.ID != "chat.generate", class.Operation.ID),
		when(class.Format != "", class.Format+" client"),
		when(class.Stream, "streaming"),
		when(class.Tools, "tools"),
		when(class.Vision, "images"), when(class.Audio, "audio"), when(class.Video, "video"), when(class.PDF, "PDF"),
		when(class.Thinking != "", "thinking "+class.Thinking+when(class.RequireExactEffort, " (exact)")),
		when(class.Context == "large", "large context"),
		when(class.MinimumContextTokens > 0, "at least "+sizeText(class.MinimumContextTokens)+" context"),
	)
}

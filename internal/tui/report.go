package tui

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/fm39hz/gobroom/internal/control"
)

// report builds the text of a detail screen. It opens with a verdict, then the
// facts behind it, then identifiers. Unknown values are left out: a screen
// answers a question, it does not list the fields of a record.
type report struct{ plain, styled strings.Builder }

const reportLabelWidth = 10

func newReport(verdict string) *report {
	r := &report{}
	r.write(verdict, boldStyle.Render(verdict))
	return r
}

func (r *report) write(plain, styled string) {
	if r.plain.Len() > 0 {
		r.plain.WriteByte('\n')
		r.styled.WriteByte('\n')
	}
	r.plain.WriteString(plain)
	r.styled.WriteString(styled)
}

func (r *report) section(title string) {
	r.write("", "")
	r.write(title, boldStyle.Render(title))
}

func (r *report) line(text string) { r.write(text, text) }

func (r *report) quiet(text string) { r.write(text, muted.Render(text)) }

func (r *report) bad(text string) { r.write(text, errorStyle.Render(text)) }

// row adds a fact. A fact without a value adds nothing.
func (r *report) row(label, text string) {
	if text != "" {
		r.write(reportRow(label, text))
	}
}

func reportRow(label, text string) (string, string) {
	label = fmt.Sprintf("%-*s ", reportLabelWidth, label)
	return label + text, muted.Render(label) + text
}

// ids ends a report with the identifiers the CLI and the log work with.
func (r *report) ids(pairs ...string) {
	var lines []string
	for index := 0; index+1 < len(pairs); index += 2 {
		if pairs[index+1] != "" {
			line, _ := reportRow(pairs[index], pairs[index+1])
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		return
	}
	r.write("", "")
	for _, line := range lines {
		r.quiet(line)
	}
}

func (e *entry) show(r *report) { e.detail, e.styled = r.plain.String(), r.styled.String() }

// note adds a fact that is known only after the entry was built.
func (e *entry) note(label, text string) {
	plain, styled := reportRow(label, text)
	e.styled = cmp.Or(e.styled, e.detail) + "\n" + styled
	e.detail += "\n" + plain
}

// join puts facts on one line and skips the missing ones.
func join(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(part string) bool { return part == "" }), " · ")
}

func when(condition bool, text string) string {
	if condition {
		return text
	}
	return ""
}

func plural(count int, noun string) string {
	if count == 1 {
		return "1 " + noun
	}
	return strconv.Itoa(count) + " " + noun + "s"
}

func durationText(milliseconds int64) string {
	switch {
	case milliseconds < 1000:
		return fmt.Sprintf("%d ms", milliseconds)
	case milliseconds < 60_000:
		return fmt.Sprintf("%.1f s", float64(milliseconds)/1000)
	}
	return (time.Duration(milliseconds) * time.Millisecond).Round(time.Second).String()
}

// countText groups thousands, so that large token counts can be compared.
func countText(value int64) string {
	text := strconv.FormatInt(value, 10)
	for index := len(text) - 3; index > 0 && text[index-1] != '-'; index -= 3 {
		text = text[:index] + "," + text[index:]
	}
	return text
}

// sizeText shortens a model limit: limits are compared by magnitude.
func sizeText(tokens int64) string {
	switch {
	case tokens <= 0:
		return ""
	case tokens >= 1_000_000:
		return strconv.FormatFloat(float64(tokens/10_000)/100, 'f', -1, 64) + "M"
	case tokens >= 1000:
		return strconv.FormatInt(tokens/1000, 10) + "K"
	}
	return strconv.FormatInt(tokens, 10)
}

func bytesText(value int64) string {
	switch {
	case value >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(value)/(1<<20))
	case value >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(value)/(1<<10))
	}
	return fmt.Sprintf("%d B", value)
}

// causeText says a normalized outcome cause in words.
func causeText(cause string) string {
	switch cause {
	case "request_invalid":
		return "request refused as invalid"
	case "continuity_invalid":
		return "conversation state refused"
	case "capability_mismatch":
		return "request does not fit the model"
	case "model_not_found":
		return "model not found"
	case "auth":
		return "sign-in refused"
	case "permission":
		return "account not permitted"
	case "quota_exhausted":
		return "quota exhausted"
	case "rate_limited":
		return "rate limited"
	case "capacity":
		return "no capacity"
	case "timeout":
		return "timed out"
	case "network":
		return "network failure"
	case "protocol":
		return "unreadable answer"
	case "stream_failure":
		return "answer broke off"
	case "unknown":
		return "unclassified error"
	}
	return strings.ReplaceAll(cause, "_", " ") // "overloaded", "success", new causes
}

func capabilityLabel(name string) string {
	switch name {
	case "input.image":
		return "images"
	case "input.audio":
		return "audio"
	case "input.video":
		return "video"
	case "input.pdf":
		return "PDF"
	case "tools.function":
		return "tools"
	}
	return name
}

// capabilityWords splits a profile into what works and what is refused. A
// capability nobody declared is in neither.
func capabilityWords(profile map[string]capability) (supported, refused []string) {
	for name, item := range profile {
		label := capabilityLabel(name)
		switch item.State {
		case "", "unknown":
		case "unsupported":
			refused = append(refused, label)
		case "native":
			supported = append(supported, label)
		default:
			supported = append(supported, label+" ("+string(item.State)+")")
		}
	}
	slices.Sort(supported)
	slices.Sort(refused)
	return supported, refused
}

func (r *report) capabilities(profile map[string]capability) {
	supported, refused := capabilityWords(profile)
	r.row("Supports", strings.Join(supported, ", "))
	r.row("Lacks", strings.Join(refused, ", "))
	r.row("Efforts", effortSummary(profile))
}

func contextText(limits control.TokenLimits) string {
	if size := sizeText(limits.MaxTotalTokens); size != "" {
		return size + " context"
	}
	if size := sizeText(limits.MaxInputTokens); size != "" {
		return size + " input"
	}
	return ""
}

func limitsText(limits control.TokenLimits) string {
	part := func(tokens int64, name string) string { return when(tokens > 0, sizeText(tokens)+" "+name) }
	return join(part(limits.MaxTotalTokens, "context"), part(limits.MaxInputTokens, "input"), part(limits.MaxOutputTokens, "output"))
}

// strategyMeaning says in which order a model tries its routes or members.
func strategyMeaning(id string) string {
	switch id {
	case "priority-fallback":
		return "account priority, lowest first"
	case "ordered-fallback":
		return "listed order"
	case "weighted-fallback":
		return "shared by weight"
	case "round-robin-fallback", "round-robin":
		return "takes turns"
	}
	return id
}

func exposureText(exposed bool) string {
	if exposed {
		return "exposed to clients"
	}
	return "internal, not listed to clients"
}

func reasoningOverride(raw any) string {
	var value struct {
		Mode, Effort string
		BudgetTokens int64
	}
	if data, err := json.Marshal(raw); err != nil || json.Unmarshal(data, &value) != nil {
		return ""
	}
	return join(value.Mode, value.Effort, when(value.BudgetTokens > 0, countText(value.BudgetTokens)+" tokens"))
}

package tui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/fm39hz/gobroom/internal/control"
)

// pretty renders a daemon value as an indented outline for reading. The exact
// JSON stays available from the gobroom CLI.
func pretty(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprint(value)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var decoded any
	if decoder.Decode(&decoded) != nil {
		return string(data)
	}
	if lines := outline(decoded, ""); len(lines) > 0 {
		return strings.Join(lines, "\n")
	}
	return "none"
}

func outline(value any, indent string) []string {
	switch value := value.(type) {
	case map[string]any:
		keys := make([]string, 0, len(value))
		width := 0
		for key, item := range value {
			if isBlank(item) {
				continue
			}
			keys = append(keys, key)
			if _, ok := scalar(item); ok {
				width = max(width, len(spacedWords(key)))
			}
		}
		slices.Sort(keys)
		var lines []string
		for _, key := range keys {
			if text, ok := scalar(value[key]); ok {
				lines = append(lines, fmt.Sprintf("%s%-*s  %s", indent, width, spacedWords(key), text))
				continue
			}
			lines = append(lines, indent+spacedWords(key))
			lines = append(lines, outline(value[key], indent+"  ")...)
		}
		return lines
	case []any:
		var lines []string
		for _, item := range value {
			if text, ok := scalar(item); ok {
				lines = append(lines, indent+"- "+text)
				continue
			}
			nested := outline(item, indent+"  ")
			if len(nested) > 0 {
				nested[0] = indent + "- " + strings.TrimPrefix(nested[0], indent+"  ")
			}
			lines = append(lines, nested...)
		}
		return lines
	}
	if text, ok := scalar(value); ok && !isBlank(value) {
		return []string{indent + text}
	}
	return nil
}

func scalar(value any) (string, bool) {
	switch value := value.(type) {
	case nil:
		return "none", true
	case string:
		return value, true
	case json.Number:
		return value.String(), true
	case bool:
		if value {
			return "yes", true
		}
		return "no", true
	}
	return "", false
}

func isBlank(value any) bool {
	switch value := value.(type) {
	case nil:
		return true
	case string:
		return value == ""
	case []any:
		return len(value) == 0
	case map[string]any:
		for _, item := range value {
			if !isBlank(item) {
				return false
			}
		}
		return true
	}
	return false
}

// spacedWords turns a field name such as "modelsFound" into "models found".
// Dotted and dashed identifiers are data, so they stay as they are.
func spacedWords(name string) string {
	if strings.ContainsAny(name, ".-/: ") {
		return name
	}
	runes := []rune(name)
	var out strings.Builder
	for index, char := range runes {
		if unicode.IsUpper(char) && index > 0 && unicode.IsLower(runes[index-1]) {
			out.WriteByte(' ')
		}
		out.WriteRune(unicode.ToLower(char))
	}
	return out.String()
}

type daemonStatus = control.Status

type lossCount struct {
	count uint64
	label string
}

func savedSummary(persisted, received uint64, problems ...lossCount) string {
	text := fmt.Sprintf("%d of %d saved", persisted, received)
	if received == 0 {
		text = "nothing to save yet"
	}
	for _, problem := range problems {
		if problem.count > 0 {
			text += fmt.Sprintf(" · %d %s", problem.count, problem.label)
		}
	}
	return text
}

func daemonStatusReport(value daemonStatus) *report {
	const mib = 1 << 20
	reload := "applied"
	if value.LastReload != nil && value.LastReload.FailureStage != "" {
		reload = "failed at " + value.LastReload.FailureStage
	}
	usage, sessions := "not recorded", "not recorded"
	if status := value.UsagePersistence; status != nil {
		usage = savedSummary(status.Persisted, status.Received, lossCount{status.Failed, "failed"}, lossCount{status.QueueDropped, "dropped"}, lossCount{status.Abandoned, "abandoned"})
	}
	if status := value.SessionPersistence; status != nil {
		sessions = savedSummary(status.Persisted, status.Received, lossCount{status.Failed, "failed"}, lossCount{status.QueueDropped, "dropped"}, lossCount{status.Discarded, "discarded"}, lossCount{status.SaveErrors, "save errors"})
	}
	verdict := "Running"
	if value.Status != "ok" {
		verdict = "Running with problems · " + value.Status
	}
	r := newReport(verdict)
	r.row("Config", "version "+strconv.FormatUint(value.ServingSnapshotVersion, 10)+" · last reload "+reload)
	r.row("Memory", fmt.Sprintf("%.1f MiB", float64(value.Runtime.MemoryTotalBytes)/mib))
	r.section("Since the daemon started")
	r.row("Usage", usage)
	r.row("Sessions", sessions)
	r.ids("All counters", "gobroom status")
	return r
}

func providerLabel(id string, providers []providerNode) string {
	for _, provider := range providers {
		if provider.ID == id && provider.Name != "" {
			return provider.Name
		}
	}
	return id
}

func localTime(timestamp string) string {
	parsed, err := time.Parse(time.RFC3339Nano, timestamp)
	if err != nil {
		return timestamp
	}
	return parsed.Local().Format("2006-01-02 15:04:05")
}

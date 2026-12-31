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

type daemonStatus struct {
	Status     string `json:"status"`
	LastReload struct {
		FailureStage   string      `json:"failureStage"`
		ServingVersion json.Number `json:"servingVersion"`
	} `json:"lastReload"`
	ServingSnapshotVersion json.Number `json:"servingSnapshotVersion"`
	Runtime                struct {
		Goroutines       int   `json:"goroutines"`
		HeapObjectsBytes int64 `json:"heapObjectsBytes"`
		MemoryTotalBytes int64 `json:"memoryTotalBytes"`
	} `json:"runtime"`
	Usage    persistenceStatus `json:"usagePersistence"`
	Sessions persistenceStatus `json:"sessionPersistence"`
}

type persistenceStatus struct {
	Received     int64 `json:"received"`
	Persisted    int64 `json:"persisted"`
	Failed       int64 `json:"failed"`
	QueueDropped int64 `json:"queueDropped"`
	Discarded    int64 `json:"discarded"`
	Abandoned    int64 `json:"abandoned"`
	SaveErrors   int64 `json:"saveErrors"`
}

func (p persistenceStatus) String() string {
	text := fmt.Sprintf("%d of %d saved", p.Persisted, p.Received)
	for _, problem := range []struct {
		count int64
		label string
	}{{p.Failed, "failed"}, {p.QueueDropped, "dropped"}, {p.Discarded, "discarded"}, {p.Abandoned, "abandoned"}, {p.SaveErrors, "save errors"}} {
		if problem.count > 0 {
			text += fmt.Sprintf(" · %d %s", problem.count, problem.label)
		}
	}
	return text
}

func daemonStatusDetail(value daemonStatus) string {
	const mib = 1 << 20
	reload := "applied"
	if value.LastReload.FailureStage != "" {
		reload = "failed at " + value.LastReload.FailureStage
	}
	row := func(label, text string) string { return fmt.Sprintf("%-14s%s", label, text) }
	return strings.Join([]string{
		row("State", value.Status),
		row("Config", "version "+value.ServingSnapshotVersion.String()+" · last reload "+reload),
		row("Memory", fmt.Sprintf("%.1f MiB · %.1f MiB in use", float64(value.Runtime.MemoryTotalBytes)/mib, float64(value.Runtime.HeapObjectsBytes)/mib)),
		row("Goroutines", strconv.Itoa(value.Runtime.Goroutines)),
		"",
		"Since the daemon started",
		row("Usage", value.Usage.String()),
		row("Sessions", value.Sessions.String()),
		"",
		"Run `gobroom status` for every counter as JSON.",
	}, "\n")
}

// requestClassLabel condenses the recorded routing class of a request.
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
	if json.Unmarshal([]byte(raw), &class) != nil {
		return raw
	}
	var parts []string
	for _, part := range []string{class.Operation.ID, class.Format} {
		if part != "" {
			parts = append(parts, part)
		}
	}
	if class.Context != "" {
		parts = append(parts, class.Context+" context")
	}
	if class.MinimumContextTokens > 0 {
		parts = append(parts, fmt.Sprintf("at least %d tokens", class.MinimumContextTokens))
	}
	if class.Thinking != "" {
		effort := "thinking " + class.Thinking
		if class.RequireExactEffort {
			effort += " (exact)"
		}
		parts = append(parts, effort)
	}
	for _, flag := range []struct {
		on    bool
		label string
	}{{class.Stream, "stream"}, {class.Tools, "tools"}, {class.Vision, "vision"}, {class.Audio, "audio"}, {class.Video, "video"}, {class.PDF, "PDF"}} {
		if flag.on {
			parts = append(parts, flag.label)
		}
	}
	if len(parts) == 0 {
		return raw
	}
	return strings.Join(parts, " · ")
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

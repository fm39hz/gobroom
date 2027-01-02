package ranking

import (
	"regexp"
	"slices"
	"strings"
)

var (
	nameParts   = regexp.MustCompile(`[a-z]+|[0-9]+`)
	releaseDate = regexp.MustCompile(`^20\d{2}(0[1-9]|1[0-2])(0[1-9]|[12]\d|3[01])$`)
	parentheses = regexp.MustCompile(`\(([^()]*)\)`)
	isoDate     = regexp.MustCompile(`(20\d{2})-(\d{2})-(\d{2})`)
	numeric     = regexp.MustCompile(`^[\d-]+$`)
	budget      = regexp.MustCompile(`^\d+k$`)
)

// modelKey makes spellings of one model comparable: "Claude Opus 5.6",
// "claude-opus-5-6" and "claude-opus-5.6" share a key, "glm-4.5" and "glm-45"
// do not. A full release date at the end is set apart with "@".
func modelKey(name string) string {
	name = isoDate.ReplaceAllString(strings.ToLower(name), "$1$2$3")
	parts := nameParts.FindAllString(name, -1)
	if last := len(parts) - 1; last > 0 && releaseDate.MatchString(parts[last]) {
		return strings.Join(parts[:last], "-") + "@" + parts[last]
	}
	return strings.Join(parts, "-")
}

// efforts are settings of one model, not other models.
var efforts = []string{"max", "xhigh", "high", "medium", "low", "minimal", "thinking", "non-thinking", "reasoning", "non-reasoning", "instant"}

// displayKey reads a leaderboard's display name such as "Claude Opus 5.6 (Max)".
// Notes it does not understand, such as another harness or precision, describe
// a different setup, so those entries are refused.
func displayKey(name string) (string, bool) {
	var dates []string
	for _, match := range parentheses.FindAllStringSubmatch(name, -1) {
		for _, note := range strings.Split(strings.ToLower(match[1]), ",") {
			note = strings.TrimSpace(note)
			words := strings.Fields(note)
			if len(words) == 2 && budget.MatchString(words[1]) { // "Thinking 32K"
				note = words[0]
			}
			switch {
			case slices.Contains(efforts, note), budget.MatchString(note):
			case numeric.MatchString(note):
				dates = append(dates, note)
			default:
				return "", false
			}
		}
	}
	base := strings.TrimSpace(parentheses.ReplaceAllString(name, ""))
	if _, model, ok := strings.Cut(base, "/"); ok {
		base = model
	}
	key := modelKey(strings.Join(append([]string{base}, dates...), "-"))
	return key, key != ""
}

var mediaWords = []string{"image", "images", "imagen", "tts", "stt", "audio", "whisper", "transcribe", "transcription", "speech", "voice", "realtime", "embed", "embedding", "embeddings", "rerank", "reranker", "moderation", "video", "sora", "veo", "kling", "lyria", "dall", "flux", "music"}

// mediaName is the fallback for models no source describes.
func mediaName(name string) bool {
	return slices.ContainsFunc(nameParts.FindAllString(strings.ToLower(name), -1), func(part string) bool {
		return slices.Contains(mediaWords, part)
	})
}

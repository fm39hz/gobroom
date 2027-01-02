package access

import (
	"encoding/json"
	"math"
	"strconv"
)

// PublishedPrice reads the price a provider attaches to a model in its own
// model list. It understands two shapes: USD per token under "prompt" and
// "completion" (OpenRouter and its followers), and "input" and "output" with
// the unit "per_1m_tokens". Anything else has no known price, and neither has
// a router whose price depends on the model it picks.
func PublishedPrice(pricing, billing string) *Price {
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(pricing), &fields) != nil || len(fields) == 0 {
		return nil
	}
	if billing == "plan" {
		return nil // zero here means "included", not free for everyone
	}
	input, output, scale := "prompt", "completion", 1e6
	if _, ok := fields[input]; !ok {
		input, output, scale = "input", "output", 1
		if text(fields["unit"]) != "per_1m_tokens" {
			return nil
		}
		if currency := text(fields["currency"]); currency != "" && currency != "USD" {
			return nil
		}
	}
	in, inOK := number(fields[input])
	out, outOK := number(fields[output])
	if !inOK || !outOK {
		return nil
	}
	price := &Price{Input: round(in * scale), Output: round(out * scale)}
	for _, name := range []string{"request", "image", "image_output", "image_token", "audio", "audio_output"} {
		if extra, ok := number(fields[name]); ok && extra > 0 {
			price.Extra = true
		}
	}
	return price
}

// number accepts JSON numbers and numbers written as strings. Providers use -1
// for "varies".
func number(raw json.RawMessage) (float64, bool) {
	value, err := strconv.ParseFloat(text(raw), 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
		return 0, false
	}
	return value, true
}

func text(raw json.RawMessage) string {
	var value string
	if json.Unmarshal(raw, &value) == nil {
		return value
	}
	return string(raw)
}

func round(value float64) float64 { return math.Round(value*1e6) / 1e6 }

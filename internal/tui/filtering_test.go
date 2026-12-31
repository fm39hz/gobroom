package tui

import "testing"

func TestContextFilterRanksExactNameFirst(t *testing.T) {
	targets := []string{"vendor/glm-5.3:free hidden", "vendor/glm-5.3 hidden", "glm-5.3 hidden", "z/vendor/glm-5.3 hidden"}
	for query, want := range map[string]int{"glm-5.3": 2, "GLM-5.3": 2, "vendor/glm-5.3": 1} {
		ranks := contextFilter(query, targets)
		if len(ranks) < 3 || ranks[0].Index != want {
			t.Errorf("query %q ranks=%+v want first index %d", query, ranks, want)
		}
	}
}

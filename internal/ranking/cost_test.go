package ranking

import (
	"testing"

	"github.com/fm39hz/gobroom/internal/access"
)

func TestAbilityAndCostAreIndependentOrders(t *testing.T) {
	metered := func(price float64) access.Summary {
		return access.Summary{Class: access.Metered, Price: &access.Price{Input: price, Output: price}}
	}
	boards := []Snapshot{{Boards: []Scores{scoresOf(boardArenaWebDev, map[string]float64{"best": 1900, "close": 1880, "weak": 1300})}}}
	rank := func(costs ...access.Summary) View {
		models := []Model{{ID: "a", Name: "best"}, {ID: "b", Name: "close"}, {ID: "c", Name: "weak"}, {ID: "d", Name: "new"}}
		for index := range models {
			models[index].Access = costs[index]
		}
		return Rank(models, nil, boards)
	}
	free := access.Summary{Class: access.Free}
	dear := rank(metered(9), metered(2), free, free)
	cheap := rank(free, metered(2), metered(9), metered(9))
	if first, second := order(dear, NeedCode), order(cheap, NeedCode); first != second || first[:5] != "best=" {
		t.Errorf("cost moved a model in the ability order:\n%s\n%s", first, second)
	}
	for index, want := range []int{3, 2, 1, 1} { // equal costs share a place
		if got := dear.Models[index].CostPosition; got != want {
			t.Errorf("%s costs place %d, want %d", dear.Models[index].Name, got, want)
		}
	}
}

func TestEveryTaskIsMeasuredByKnownBoards(t *testing.T) {
	known, used := map[string]bool{}, map[string]bool{}
	for _, board := range boardDefinitions {
		known[board.id] = true
	}
	for _, need := range Needs {
		if len(need.Boards) == 0 {
			t.Errorf("%s has no leaderboard", need.ID)
		}
		for _, board := range need.Boards {
			used[board] = true
			if !known[board] {
				t.Errorf("%s is measured by the undefined board %q", need.ID, board)
			}
		}
	}
	for board := range known {
		if !used[board] {
			t.Errorf("%s is downloaded and never used", board)
		}
	}
}

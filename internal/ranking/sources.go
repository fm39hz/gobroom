package ranking

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/fm39hz/gobroom/internal/modelgraph"
)

// Source downloads complete public boards. It is never told which models the
// user has.
type Source interface {
	ID() string
	Fetch(ctx context.Context, client *http.Client) (Snapshot, error)
}

func Sources() []Source {
	return []Source{
		OpenRouter{URL: "https://openrouter.ai/api/v1/models"},
		Arena{URL: "https://datasets-server.huggingface.co/filter"},
	}
}

const maxDocumentBytes = 8 << 20

// Public endpoints answer in about half a second but now and then leave one
// request hanging, so a try is cut short and repeated instead of waited for.
const fetchTries = 3

// errFinal marks an answer that another try would not change.
var errFinal = errors.New("not available")

func getJSON(ctx context.Context, client *http.Client, address string, patience time.Duration, target any) error {
	for try := 1; ; try++ {
		attempt, cancel := context.WithTimeout(ctx, patience)
		err := getJSONOnce(attempt, client, address, target)
		cancel()
		if err == nil || try == fetchTries || ctx.Err() != nil || errors.Is(err, errFinal) {
			return err
		}
	}
}

func getJSONOnce(ctx context.Context, client *http.Client, address string, target any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	request.Header.Set("Accept", "application/json")
	response, err := client.Do(request)
	if err != nil {
		var failure *url.Error
		if errors.As(err, &failure) {
			err = failure.Err // the query adds nothing for a reader
		}
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		if response.StatusCode < 500 && response.StatusCode != http.StatusTooManyRequests {
			return fmt.Errorf("HTTP %d: %w", response.StatusCode, errFinal)
		}
		return fmt.Errorf("HTTP %d", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxDocumentBytes+1))
	if err != nil {
		return err
	}
	if len(body) > maxDocumentBytes {
		return fmt.Errorf("response is too large: %w", errFinal)
	}
	if err := json.Unmarshal(body, target); err != nil {
		return fmt.Errorf("unreadable response: %w", errFinal)
	}
	return nil
}

// keepBest records a score unless the model already has a better one: boards
// list a model once per effort setting.
func (s *Scores) keepBest(key string, score Score) {
	if key == "" || math.IsNaN(score.Value) || math.IsInf(score.Value, 0) {
		return
	}
	if previous, ok := s.Models[key]; !ok || score.Value > previous.Value {
		s.Models[key] = score
	}
}

// OpenRouter republishes Artificial Analysis and Design Arena scores in its
// public model list.
type OpenRouter struct{ URL string }

func (OpenRouter) ID() string { return "openrouter" }

func (s OpenRouter) Fetch(ctx context.Context, client *http.Client) (Snapshot, error) {
	var document struct {
		Data []struct {
			ID    string `json:"id"`
			Alias *struct {
				Slug string `json:"slug"`
			} `json:"alias_target"`
			Architecture struct {
				Input  []string `json:"input_modalities"`
				Output []string `json:"output_modalities"`
			} `json:"architecture"`
			Benchmarks struct {
				Analysis struct {
					Intelligence *float64 `json:"intelligence_index"`
					CodingAgent  *float64 `json:"coding_agent_index"`
					Engineering  *float64 `json:"engineering_index"`
					Multilingual *float64 `json:"multilingual_index"`
					Finance      *float64 `json:"finance_and_accounting_index"`
					Legal        *float64 `json:"legal_index"`
					Health       *float64 `json:"healthcare_and_medical_index"`
				} `json:"artificial_analysis"`
				Design []struct {
					Arena    string   `json:"arena"`
					Category string   `json:"category"`
					Elo      *float64 `json:"elo"`
				} `json:"design_arena"`
			} `json:"benchmarks"`
		} `json:"data"`
	}
	if err := getJSON(ctx, client, s.URL, 15*time.Second, &document); err != nil {
		return Snapshot{}, err
	}
	snapshot := Snapshot{Source: s.ID(), FetchedAt: time.Now().UTC(), Catalog: map[string]CatalogModel{}, Aliases: map[string]string{}}
	boards := map[string]*Scores{}
	designs := map[string]string{"codecategories": boardDesignCode, "website": boardDesignWebsite, "uicomponent": boardDesignUI}
	published := []string{boardAAIntellect, boardAACoding, boardAAEngineering, boardAAMultilingual, boardAAFinance, boardAALegal, boardAAHealth, boardDesignCode, boardDesignWebsite, boardDesignUI}
	for _, id := range published {
		boards[id] = &Scores{Board: id, Models: map[string]Score{}}
	}
	for _, row := range document.Data {
		name, ok := modelgraph.ParseUpstreamName(modelgraph.UpstreamModelID(row.ID))
		if !ok || name.Vendor == "" {
			continue
		}
		if row.Alias != nil {
			if row.Alias.Slug != "" {
				snapshot.Aliases[name.Vendor+"/"+name.Model] = row.Alias.Slug
			}
			continue
		}
		if name.Dynamic || name.Router() {
			continue
		}
		key := modelKey(name.Model)
		fact := snapshot.Catalog[key]
		if !slices.Contains(fact.Vendors, name.Vendor) {
			fact.Vendors = append(fact.Vendors, name.Vendor)
		}
		output, input := row.Architecture.Output, row.Architecture.Input
		fact.Media = fact.Media || len(output) > 0 && !slices.Equal(output, []string{"text"}) || len(input) > 0 && !slices.Contains(input, "text")
		snapshot.Catalog[key] = fact
		keep := func(board string, value *float64) {
			if value != nil {
				boards[board].keepBest(key, Score{Name: name.Vendor + "/" + name.Model, Value: *value})
			}
		}
		keep(boardAAIntellect, row.Benchmarks.Analysis.Intelligence)
		keep(boardAACoding, row.Benchmarks.Analysis.CodingAgent)
		keep(boardAAEngineering, row.Benchmarks.Analysis.Engineering)
		keep(boardAAMultilingual, row.Benchmarks.Analysis.Multilingual)
		keep(boardAAFinance, row.Benchmarks.Analysis.Finance)
		keep(boardAALegal, row.Benchmarks.Analysis.Legal)
		keep(boardAAHealth, row.Benchmarks.Analysis.Health)
		for _, entry := range row.Benchmarks.Design {
			if board := designs[entry.Category]; entry.Arena == "models" && board != "" {
				keep(board, entry.Elo)
			}
		}
	}
	for _, id := range published {
		if len(boards[id].Models) > 0 {
			snapshot.Boards = append(snapshot.Boards, *boards[id])
		}
	}
	if len(snapshot.Boards) == 0 {
		return Snapshot{}, errors.New("the model list carries no scores")
	}
	return snapshot, nil
}

// Arena reads the Arena leaderboards from their public dataset.
type Arena struct{ URL string }

func (Arena) ID() string { return "arena" }

const (
	arenaPage     = 100 // the dataset server's limit
	arenaMaxPages = 20
	arenaParallel = 6 // boards read at the same time
)

func (s Arena) Fetch(ctx context.Context, client *http.Client) (Snapshot, error) {
	configs := []struct{ name, category, board string }{
		{"text", "overall", boardArenaText}, {"webdev", "overall", boardArenaWebDev},
		{"agent", "overall", boardArenaAgent}, {"vision", "overall", boardArenaVision},
		{"text", "coding", boardArenaCoding}, {"text", "creative_writing", boardArenaCreative},
		{"text", "industry_writing_and_literature_and_language", boardArenaLiterature},
		{"text", "math", boardArenaMath}, {"text", "hard_prompts", boardArenaHard},
		{"text", "non_english", boardArenaNonEnglish},
		{"text", "industry_business_and_management_and_financial_operations", boardArenaBusiness},
		{"text", "industry_legal_and_government", boardArenaLegal},
		{"text", "industry_medicine_and_healthcare", boardArenaMedicine},
	}
	snapshot := Snapshot{Source: s.ID(), FetchedAt: time.Now().UTC(), Boards: make([]Scores, len(configs))}
	group, ctx := errgroup.WithContext(ctx)
	group.SetLimit(arenaParallel)
	for index, config := range configs {
		group.Go(func() error {
			scores, err := s.board(ctx, client, config.name, config.category, config.board)
			if err != nil {
				return fmt.Errorf("%s/%s board: %w", config.name, config.category, err)
			}
			snapshot.Boards[index] = scores
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		return Snapshot{}, err
	}
	return snapshot, nil
}

func (s Arena) board(ctx context.Context, client *http.Client, config, category, id string) (Scores, error) {
	scores := Scores{Board: id, Models: map[string]Score{}}
	organizations := map[string]string{}
	shared := map[string]bool{}
	seen := 0
	for range arenaMaxPages {
		query := url.Values{
			"dataset": {"lmarena-ai/leaderboard-dataset"}, "config": {config}, "split": {"latest"},
			"where": {`"category"='` + category + `'`}, "offset": {fmt.Sprint(seen)}, "length": {fmt.Sprint(arenaPage)},
		}
		var page struct {
			Total int `json:"num_rows_total"`
			Rows  []struct {
				Row struct {
					Name         string   `json:"model_name"`
					Organization string   `json:"organization"`
					Rating       *float64 `json:"rating"`
					Score        *float64 `json:"score"`
					Published    string   `json:"leaderboard_publish_date"`
				} `json:"row"`
			} `json:"rows"`
		}
		if err := getJSON(ctx, client, s.URL+"?"+query.Encode(), 5*time.Second, &page); err != nil {
			return Scores{}, err
		}
		for _, item := range page.Rows {
			value := item.Row.Rating
			if value == nil {
				value = item.Row.Score
			}
			key, ok := displayKey(item.Row.Name)
			if value == nil || !ok {
				continue
			}
			scores.PublishedAt = max(scores.PublishedAt, item.Row.Published)
			if owner, ok := organizations[key]; ok && owner != item.Row.Organization {
				shared[key] = true
			}
			organizations[key] = item.Row.Organization
			scores.keepBest(key, Score{Name: strings.TrimSpace(item.Row.Name), Value: *value})
		}
		seen += len(page.Rows)
		if seen >= page.Total || len(page.Rows) == 0 {
			if seen < page.Total || len(scores.Models) == 0 {
				return Scores{}, errors.New("incomplete leaderboard")
			}
			for key := range shared {
				delete(scores.Models, key) // two organizations use this name
			}
			return scores, nil
		}
	}
	return Scores{}, errors.New("leaderboard is longer than expected")
}

package main

import (
	"github.com/spf13/cobra"

	"github.com/fm39hz/gobroom/internal/control"
)

func physicalRankingCommands() []*cobra.Command {
	var id string
	pin := func(use, short string, pinned bool) *cobra.Command {
		command := &cobra.Command{Use: use, Short: short, Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
			return run(control.PhysicalModelsPin, control.PinParams{ID: id, Pinned: pinned})
		}}
		command.Flags().StringVar(&id, "id", "", "Physical model ID or name")
		_ = command.MarkFlagRequired("id")
		return command
	}
	return []*cobra.Command{
		listCommand("standings", control.PhysicalModelsStandings),
		{Use: "refresh-standings", Short: "download public leaderboards from OpenRouter and Arena", Long: "Download the public leaderboards that order Physical models in lists. Whole boards are fetched; your model list is never sent. The daemon then renews them daily. Routing and Combo order do not change.", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
			return run(control.PhysicalModelsRefreshStandings, control.None{})
		}},
		pin("pin", "keep a physical model at the top of lists", true),
		pin("unpin", "let a physical model take its ranked place", false),
	}
}

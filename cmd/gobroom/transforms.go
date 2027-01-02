package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/fm39hz/gobroom/internal/control"
	"github.com/spf13/cobra"
)

const maxTransformInputBytes = 1024 * 1024

func transformCommands() *cobra.Command {
	command := &cobra.Command{Use: "transforms", Short: "manage transform bindings"}
	command.AddCommand(listCommand("list", control.TransformBindingsList))

	var inputFile string
	upsert := &cobra.Command{
		Use:   "upsert",
		Short: "create or update a transform binding from typed JSON",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			binding, err := readTransformBinding(cmd.InOrStdin(), inputFile)
			if err != nil {
				return err
			}
			return run(control.TransformBindingsUpsert, binding)
		},
	}
	upsert.Flags().StringVarP(&inputFile, "file", "f", "", "transform binding JSON file or - for stdin")
	_ = upsert.MarkFlagRequired("file")
	command.AddCommand(upsert)

	var id string
	remove := &cobra.Command{Use: "delete", Short: "delete a transform binding", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
		if strings.TrimSpace(id) == "" {
			return errors.New("transform binding ID is required")
		}
		return run(control.TransformBindingsDelete, control.IDParams{ID: id})
	}}
	remove.Flags().StringVar(&id, "id", "", "transform binding ID")
	_ = remove.MarkFlagRequired("id")
	command.AddCommand(remove)
	return command
}

func readTransformBinding(stdin io.Reader, path string) (control.TransformBinding, error) {
	var binding control.TransformBinding
	reader := stdin
	var file *os.File
	if path != "-" {
		var err error
		file, err = os.Open(path)
		if err != nil {
			return binding, errors.New("cannot read transform binding file")
		}
		defer file.Close()
		reader = file
	}
	data, err := io.ReadAll(io.LimitReader(reader, maxTransformInputBytes+1))
	if err != nil {
		return binding, errors.New("cannot read transform binding input")
	}
	if len(data) > maxTransformInputBytes {
		return binding, fmt.Errorf("transform binding input exceeds %d MiB", maxTransformInputBytes/(1024*1024))
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&binding); err != nil {
		return binding, errors.New("transform binding must be a valid typed JSON object")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return binding, errors.New("transform binding input must contain exactly one JSON value")
	}
	if strings.TrimSpace(binding.ID) == "" {
		return binding, errors.New("transform binding ID is required")
	}
	if err := binding.TransformRef.Validate(); err != nil {
		return binding, errors.New("transform binding requires a valid exact transform reference")
	}
	if binding.TransformRef.Kind != control.RequestTransformKind && binding.TransformRef.Kind != control.ResponseTransformKind {
		return binding, errors.New("transform binding reference kind must be request_transform or response_transform")
	}
	return binding, nil
}

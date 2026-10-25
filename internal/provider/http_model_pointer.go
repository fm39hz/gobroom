package provider

import (
	"fmt"
	"strconv"

	"github.com/go-openapi/jsonpointer"
)

// The library owns pointer parsing, escaping and traversal. Its array lookup
// accepts Atoi spellings such as +0/00; this narrow JSONPointable adapter only
// admits canonical array tokens. Object keys retain their ordinary semantics.
// Original document values are never transformed or copied into wrapper trees.
type modelJSONNode struct{ value any }

func (node modelJSONNode) JSONLookup(token string) (any, error) {
	if _, array := node.value.([]any); array {
		index, err := strconv.Atoi(token)
		if err != nil || index < 0 || strconv.Itoa(index) != token {
			return nil, fmt.Errorf("noncanonical model array reference")
		}
	}
	value, _, err := jsonpointer.GetForToken(node.value, token)
	if err != nil {
		return nil, err
	}
	return modelJSONNode{value: value}, nil
}

func lookupModelJSON(pointer jsonpointer.Pointer, document any) (any, error) {
	value, _, err := pointer.Get(modelJSONNode{value: document})
	if err != nil {
		return nil, err
	}
	node, ok := value.(modelJSONNode)
	if !ok {
		return nil, fmt.Errorf("invalid model pointer result")
	}
	return node.value, nil
}

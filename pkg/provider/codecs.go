package provider

import "github.com/fm39hz/gobroom/internal/adapter/openai"

// NewChatCodecs exposes the host's Chat wire contract for composition by
// provider modules. It does not create a separate protocol implementation.
func NewChatCodecs() (RequestCodec, ResponseDecoder) {
	return openai.NewChatCodecs()
}

// NewResponsesCodecs exposes the host's Responses wire contract for composition
// by provider modules, preserving the same IR and decoding semantics.
func NewResponsesCodecs() (RequestCodec, ResponseDecoder) {
	return openai.NewResponsesCodecs()
}

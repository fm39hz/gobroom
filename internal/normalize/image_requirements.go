package normalize

import (
	"encoding/json"
	"fmt"
	"mime"
	"net/url"
	"strings"

	"github.com/fm39hz/gobroom/internal/extensions"
)

const (
	maxImageMediaTypeLength  = 256
	maxImageDataHeaderLength = 1024
	maxImageMediaTypes       = 64
)

// ImageInputConstraints describes the image MIME evidence present in a request.
type ImageInputConstraints struct {
	MediaTypes []string `json:"mediaTypes,omitempty"`
	Unknown    bool     `json:"unknown,omitempty"`
}

// ImageInputFeatureRef identifies the versioned image-input requirement.
func ImageInputFeatureRef() extensions.Ref {
	return extensions.Ref{Kind: "feature-evaluator", ID: "input.image", ContractVersion: 1}
}

// CompileImageInputRequirements derives MIME constraints from normalized image
// parts. It preserves uncertainty when image input is requested without a
// declared MIME type.
func CompileImageInputRequirements(req Request) ([]FeatureRequirement, error) {
	var constraints ImageInputConstraints
	seen := make(map[string]struct{})
	parts, err := requestImageParts(req)
	if err != nil {
		return nil, err
	}
	for _, part := range parts {
		mediaType := strings.TrimSpace(part.MediaType)
		if mediaType == "" && hasDataURLPrefix(part.URL) {
			var err error
			mediaType, err = dataURLMediaType(part.URL)
			if err != nil {
				return nil, err
			}
		}
		if mediaType == "" {
			constraints.Unknown = true
			continue
		}
		canonical, err := canonicalImageMediaType(mediaType)
		if err != nil {
			return nil, err
		}
		if _, ok := seen[canonical]; !ok {
			if len(constraints.MediaTypes) >= maxImageMediaTypes {
				return nil, fmt.Errorf("image input has more than %d distinct media types", maxImageMediaTypes)
			}
			seen[canonical] = struct{}{}
			constraints.MediaTypes = append(constraints.MediaTypes, canonical)
		}
	}
	if len(constraints.MediaTypes) == 0 && !constraints.Unknown {
		if !req.Modalities.Vision {
			return nil, nil
		}
		constraints.Unknown = true
	}
	encoded, err := json.Marshal(constraints)
	if err != nil {
		return nil, fmt.Errorf("encode image input constraints: %w", err)
	}
	return []FeatureRequirement{{Ref: ImageInputFeatureRef(), Constraints: encoded}}, nil
}

func requestImageParts(req Request) ([]ContentPart, error) {
	var result []ContentPart
	for _, message := range req.Messages {
		parts, err := imageParts(message.Content)
		if err != nil {
			return nil, err
		}
		result = append(result, parts...)
	}
	for _, layer := range req.Prompt.Layers {
		parts, err := imageParts(layer.Parts)
		if err != nil {
			return nil, err
		}
		result = append(result, parts...)
	}
	return result, nil
}

func imageParts(content any) ([]ContentPart, error) {
	switch value := content.(type) {
	case ContentPart:
		if value.Type == "image" {
			return []ContentPart{value}, nil
		}
	case []ContentPart:
		var result []ContentPart
		for _, part := range value {
			if part.Type == "image" {
				result = append(result, part)
			}
		}
		return result, nil
	case []any:
		// Bind the existing OpenAI Chat content shape into a typed wire model;
		// do not inspect arbitrary raw map keys or search serialized text.
		encoded, err := json.Marshal(value)
		if err != nil {
			return nil, fmt.Errorf("encode image content: %w", err)
		}
		var wire []struct {
			Type       string          `json:"type"`
			ImageURL   json.RawMessage `json:"image_url"`
			InlineData struct {
				MIMEType string `json:"mimeType"`
			} `json:"inlineData"`
			InlineDataSnake struct {
				MIMEType string `json:"mime_type"`
			} `json:"inline_data"`
		}
		if err := json.Unmarshal(encoded, &wire); err != nil {
			return nil, fmt.Errorf("decode image content: %w", err)
		}
		var result []ContentPart
		for _, part := range wire {
			inlineMediaType := part.InlineData.MIMEType
			if inlineMediaType == "" {
				inlineMediaType = part.InlineDataSnake.MIMEType
			}
			if inlineMediaType != "" {
				trimmedMediaType := strings.TrimSpace(inlineMediaType)
				if hasImageMediaTypePrefix(trimmedMediaType) {
					result = append(result, ContentPart{Type: "image", MediaType: inlineMediaType})
				}
				continue
			}
			if part.Type == "image_url" || part.Type == "input_image" || part.Type == "image" {
				var imageURL string
				if len(part.ImageURL) > 0 && part.ImageURL[0] == '"' {
					if err := json.Unmarshal(part.ImageURL, &imageURL); err != nil {
						return nil, fmt.Errorf("decode image URL: %w", err)
					}
				} else if len(part.ImageURL) > 0 {
					var nested struct {
						URL string `json:"url"`
					}
					if err := json.Unmarshal(part.ImageURL, &nested); err != nil {
						return nil, fmt.Errorf("decode image URL: %w", err)
					}
					imageURL = nested.URL
				}
				result = append(result, ContentPart{Type: "image", URL: imageURL})
			}
		}
		return result, nil
	}
	return nil, nil
}

func dataURLMediaType(raw string) (string, error) {
	parsed, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(parsed.Scheme, "data") {
		return "", fmt.Errorf("invalid image data URL")
	}
	header := parsed.Opaque
	if header == "" {
		header = strings.TrimPrefix(parsed.Path, "//")
	}
	comma := strings.IndexByte(header, ',')
	if comma < 0 {
		return "", fmt.Errorf("invalid image data URL: missing comma")
	}
	if comma > maxImageDataHeaderLength {
		return "", fmt.Errorf("image data URL header exceeds %d bytes", maxImageDataHeaderLength)
	}
	metadata := strings.TrimSpace(header[:comma])
	if metadata == "" {
		return "", fmt.Errorf("invalid image data URL: missing media type")
	}
	if strings.HasSuffix(strings.ToLower(metadata), ";base64") {
		metadata = strings.TrimSpace(metadata[:len(metadata)-len(";base64")])
	}
	return canonicalImageMediaType(metadata)
}

func canonicalImageMediaType(raw string) (string, error) {
	if len(raw) > maxImageMediaTypeLength {
		return "", fmt.Errorf("image media type exceeds %d bytes", maxImageMediaTypeLength)
	}
	mediaType, _, err := mime.ParseMediaType(raw)
	mediaType = strings.ToLower(mediaType)
	if err != nil || !strings.HasPrefix(mediaType, "image/") || strings.Contains(mediaType, "*") {
		return "", fmt.Errorf("invalid image media type")
	}
	return mediaType, nil
}

func hasDataURLPrefix(value string) bool {
	return len(value) >= len("data:") && strings.EqualFold(value[:len("data:")], "data:")
}

func hasImageMediaTypePrefix(value string) bool {
	return len(value) >= len("image/") && strings.EqualFold(value[:len("image/")], "image/")
}

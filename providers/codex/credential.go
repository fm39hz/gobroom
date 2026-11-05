package codex

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/fm39hz/gobroom/pkg/provider"
)

const credentialEnvelopeVersion = 1

// credentialEnvelope is provider-owned serialized state passed through the
// host's protected secret-storage boundary. JSON encoding itself is not
// encryption.
type credentialEnvelope struct {
	Version      int       `json:"version"`
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	IDToken      string    `json:"id_token,omitempty"`
	AccountID    string    `json:"account_id"`
	ExpiresAt    time.Time `json:"expires_at"`
}

func encodeCredential(envelope credentialEnvelope) (provider.CredentialState, error) {
	if err := validateEnvelope(envelope); err != nil {
		return provider.CredentialState{}, err
	}
	encoded, err := json.Marshal(envelope)
	if err != nil {
		return provider.CredentialState{}, fmt.Errorf("encode Codex credential")
	}
	state, err := provider.NewCredentialState(string(encoded))
	if err != nil {
		return provider.CredentialState{}, fmt.Errorf("encode Codex credential")
	}
	return state, nil
}

func decodeCredential(encoded string) (credentialEnvelope, error) {
	if strings.TrimSpace(encoded) == "" || len(encoded) > provider.MaxCredentialStateBytes {
		return credentialEnvelope{}, fmt.Errorf("Codex credential is invalid")
	}
	var envelope credentialEnvelope
	decoder := json.NewDecoder(bytes.NewBufferString(encoded))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&envelope); err != nil {
		return credentialEnvelope{}, fmt.Errorf("Codex credential is invalid")
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return credentialEnvelope{}, fmt.Errorf("Codex credential is invalid")
	}
	if err := validateEnvelope(envelope); err != nil {
		return credentialEnvelope{}, fmt.Errorf("Codex credential is invalid")
	}
	return envelope, nil
}

func validateEnvelope(envelope credentialEnvelope) error {
	if envelope.Version != credentialEnvelopeVersion || strings.TrimSpace(envelope.AccessToken) == "" ||
		strings.TrimSpace(envelope.RefreshToken) == "" || !validAccountID(envelope.AccountID) || envelope.ExpiresAt.IsZero() {
		return fmt.Errorf("Codex credential is incomplete")
	}
	return nil
}

func validAccountID(accountID string) bool {
	return accountID != "" && accountID == strings.TrimSpace(accountID) && len(accountID) <= 512 && !strings.ContainsAny(accountID, "\r\n\x00")
}

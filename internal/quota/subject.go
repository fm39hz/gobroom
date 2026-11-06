package quota

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"unicode/utf8"
)

type SubjectKind string

const (
	SubjectRoute      SubjectKind = "route"
	SubjectCredential SubjectKind = "credential"
	SubjectWorkspace  SubjectKind = "workspace"
	SubjectNetwork    SubjectKind = "network"
)

// SubjectRef is an opaque host-local identity, not provider-supplied proof of
// membership. The host must admit its bindings separately. Never use raw IPs,
// proxy URLs or credentials as IDs. Generation denotes budget ownership, not
// an individual credential's refresh revision.
type SubjectRef struct {
	Kind       SubjectKind `json:"kind"`
	ID         string      `json:"id"`
	Generation string      `json:"generation"`
}

// NewSubject derives a stable opaque identity from host-owned material. The
// owner must include a host-local namespace; this helper does not grant access.
func NewSubject(kind SubjectKind, owner, generation string) (SubjectRef, error) {
	if owner == "" || len(owner) > 4096 || !utf8.ValidString(owner) || strings.ContainsRune(owner, 0) {
		return SubjectRef{}, errors.New("quota subject requires bounded local ownership")
	}
	digest := sha256.Sum256([]byte(string(kind) + "\x00" + owner))
	subject := SubjectRef{Kind: kind, ID: "qs_" + hex.EncodeToString(digest[:]), Generation: generation}
	if err := subject.Validate(); err != nil {
		return SubjectRef{}, err
	}
	return subject, nil
}

func (s SubjectRef) Validate() error {
	switch s.Kind {
	case SubjectRoute, SubjectCredential, SubjectWorkspace, SubjectNetwork:
	default:
		return errors.New("quota subject kind is invalid")
	}
	if len(s.ID) != 67 || !strings.HasPrefix(s.ID, "qs_") {
		return errors.New("quota subject requires an opaque local ID")
	}
	for _, c := range s.ID[3:] {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return errors.New("quota subject requires an opaque local ID")
		}
	}
	if !validLabel(s.Generation) {
		return errors.New("quota subject requires a bounded generation")
	}
	return nil
}

func validLabel(s string) bool {
	if len(s) == 0 || len(s) > 128 {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

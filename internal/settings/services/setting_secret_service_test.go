package services

import (
	"errors"
	"testing"

	"github.com/sutantodadang/luncur/internal/secret"
)

type testSecretRepository map[string][]byte

var errMissingSecret = errors.New("missing secret")

func (r testSecretRepository) ReadSealedSecret(key string) ([]byte, error) {
	if value, ok := r[key]; ok {
		return value, nil
	}
	return nil, errMissingSecret
}

func TestSettingSecretServiceReadSecret(t *testing.T) {
	sealer, err := secret.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := sealer.Seal([]byte("saved value"))
	if err != nil {
		t.Fatal(err)
	}
	repository := testSecretRepository{"smtp_pass": sealed}
	service := NewSettingSecretService(repository, sealer)
	if value, err := service.ReadSecret("smtp_pass"); err != nil || value != "saved value" {
		t.Fatalf("ReadSecret failed to unseal the repository value: %v", err)
	}
	if _, err := service.ReadSecret("missing"); !errors.Is(err, errMissingSecret) {
		t.Errorf("ReadSecret error = %v, want repository error", err)
	}
	if _, err := NewSettingSecretService(repository, nil).ReadSecret("smtp_pass"); !errors.Is(err, secret.ErrSealerUnavailable) {
		t.Errorf("ReadSecret error = %v, want sealer unavailable", err)
	}
}

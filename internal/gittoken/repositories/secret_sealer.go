package repositories

import "github.com/sutantodadang/luncur/internal/secret"

// SecretSealer adapts the installation's secret sealer to the Sealer contract.
type SecretSealer struct {
	sealer *secret.Sealer
}

func NewSecretSealer(sealer *secret.Sealer) *SecretSealer {
	return &SecretSealer{sealer: sealer}
}

func (s *SecretSealer) Seal(plain []byte) ([]byte, error) {
	if s == nil || s.sealer == nil {
		return nil, secret.ErrSealerUnavailable
	}
	return s.sealer.Seal(plain)
}

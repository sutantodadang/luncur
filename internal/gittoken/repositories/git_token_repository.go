// Package repositories defines git-token persistence and sealing contracts.
package repositories

import "context"

// GitTokenRepository stores already-sealed private-repo clone tokens. A nil or
// empty sealed value clears the token.
type GitTokenRepository interface {
	SetGitToken(ctx context.Context, appID int64, sealed []byte) error
}

// Sealer encrypts a git token before it is persisted.
type Sealer interface {
	Seal(plain []byte) ([]byte, error)
}

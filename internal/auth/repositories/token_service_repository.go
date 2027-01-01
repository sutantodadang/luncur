package repositories

import (
	"context"
	"errors"

	tokensservices "github.com/sutantodadang/luncur/internal/tokens/services"
)

type TokenServiceRepository struct {
	tokens tokensservices.TokenService
}

func NewTokenServiceRepository(tokens tokensservices.TokenService) *TokenServiceRepository {
	return &TokenServiceRepository{tokens: tokens}
}

func (r *TokenServiceRepository) IssueAPI(ctx context.Context, userID int64, name string) (string, error) {
	return r.tokens.CreateAPI(ctx, userID, name)
}

func (r *TokenServiceRepository) Validate(ctx context.Context, plaintext string) (User, error) {
	tu, err := r.tokens.Authenticate(ctx, plaintext)
	if errors.Is(err, tokensservices.ErrAuthFailed) {
		return User{}, ErrInvalidToken
	}
	if err != nil {
		return User{}, err
	}
	return User{ID: tu.ID, Email: tu.Email, Role: tu.Role}, nil
}

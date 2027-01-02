// Package services defines history and artifact service contracts.
package services

import (
	"context"
	"errors"
	"io"

	"github.com/sutantodadang/luncur/internal/history/repositories"
	"github.com/sutantodadang/luncur/internal/native"
)

type Query = repositories.Query
type Page = repositories.Page

var (
	ErrDisabled    = errors.New("history provider disabled")
	ErrUnavailable = errors.New("history provider unavailable")
	ErrInvalid     = errors.New("invalid history request")
	ErrForbidden   = errors.New("forbidden")
)

type HistoryService interface {
	List(ctx context.Context, q Query) (Page, error)
	Stream(ctx context.Context, ref native.ReleaseRef, uri string, dst io.Writer) error
}

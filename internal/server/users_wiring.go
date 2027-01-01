package server

import (
	"context"

	"github.com/sutantodadang/luncur/internal/store"
	usersrepositories "github.com/sutantodadang/luncur/internal/users/repositories"
	usersrouters "github.com/sutantodadang/luncur/internal/users/routers"
	usersservices "github.com/sutantodadang/luncur/internal/users/services"
)

func (s *server) newUsersService(st *store.Store) usersservices.Service {
	return usersservices.NewService(usersrepositories.NewStoreUserRepository(st))
}

func (s *server) listInviteRows(ctx context.Context) ([]usersrouters.InviteRow, error) {
	list, err := s.invites.List(ctx)
	if err != nil {
		return nil, err
	}
	rows := make([]usersrouters.InviteRow, 0, len(list))
	for _, i := range list {
		rows = append(rows, usersrouters.InviteRow{Token: i.Token, Role: i.Role, ExpiresAt: i.ExpiresAt, Used: i.UsedBy != 0})
	}
	return rows, nil
}

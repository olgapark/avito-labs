//go:generate go tool mockgen -source contract.go -destination mocks_test.go -package cache_test

package cache

import (
	"context"

	"github.com/google/uuid"

	"github.com/olgapark/avito-labs/internal/model"
)

type repository interface {
	Fetch(ctx context.Context, id uuid.UUID) (model.Trip, error)
}

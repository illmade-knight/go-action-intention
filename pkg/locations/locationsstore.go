// REFACTOR: This file is updated to use the canonical urn.URN type for the
// ListByUserID method, aligning it with the updated domain models.

// FILE: locations/store.go

package locations

import (
	"context"

	"github.com/google/uuid"
	"github.com/illmade-knight/go-secure-messaging/pkg/urn"
)

// Store is the interface for storing and retrieving locations.
type Store interface {
	Add(ctx context.Context, loc Location) error
	GetByID(ctx context.Context, id uuid.UUID) (Location, error)
	ListByUserID(ctx context.Context, userID urn.URN) ([]Location, error) // REFACTOR: Changed from string
	ListShared(ctx context.Context) ([]Location, error)
	FindByGlobalID(ctx context.Context, globalID string) (Location, error)
	ListAllForMatching(ctx context.Context) ([]Location, error)
}

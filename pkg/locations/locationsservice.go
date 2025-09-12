// REFACTOR: This file is updated to align with the URN-based domain models.
// The AddUserLocation method now accepts the canonical urn.URN type.

// FILE: locations/service.go

package locations

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/illmade-knight/go-secure-messaging/pkg/urn"
)

// Service provides the business logic for managing locations.
type Service struct {
	store Store
}

func NewService(store Store) *Service {
	return &Service{store: store}
}

// AddUserLocation creates a new location private to a specific user.
// REFACTOR: The 'userID' parameter is now a urn.URN.
func (s *Service) AddUserLocation(ctx context.Context, userID urn.URN, name, category string) (Location, error) {
	loc := Location{
		ID:        uuid.New(),
		Name:      name,
		Category:  category,
		Matcher:   LocationMatcher{Name: name, Category: category},
		Type:      LocationTypeUser,
		UserID:    &userID,
		CreatedAt: time.Now(),
	}
	err := s.store.Add(ctx, loc)
	return loc, err
}

// AddSharedLocation creates a new public location available to everyone.
func (s *Service) AddSharedLocation(ctx context.Context, name, category string) (Location, error) {
	loc := Location{
		ID:        uuid.New(),
		Name:      name,
		Category:  category,
		Matcher:   LocationMatcher{Name: name, Category: category},
		Type:      LocationTypeShared,
		UserID:    nil, // No specific owner
		CreatedAt: time.Now(),
	}
	err := s.store.Add(ctx, loc)
	return loc, err
}

func (s *Service) GetStore() Store {
	return s.store
}

// GetLocation fetches a single location by its ID.
func (s *Service) GetLocation(ctx context.Context, id uuid.UUID) (Location, error) {
	return s.store.GetByID(ctx, id)
}

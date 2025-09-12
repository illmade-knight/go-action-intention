// REFACTOR: This file is updated to align with the new URN-based Store interface.

// FILE: pkg/locations/inmem_store.go

package inmemory

import (
	"context"
	"fmt"
	"sync"

	"github.com/google/uuid"
	locations2 "github.com/illmade-knight/go-action-intention/pkg/locations"
	"github.com/illmade-knight/go-secure-messaging/pkg/urn"
)

// InMemoryLocationStore is a thread-safe, in-memory implementation of the Store interface.
type InMemoryLocationStore struct {
	sync.RWMutex
	locations map[uuid.UUID]locations2.Location
}

// NewInMemoryStore creates a new in-memory store.
func NewInMemoryLocationStore() *InMemoryLocationStore {
	return &InMemoryLocationStore{
		locations: make(map[uuid.UUID]locations2.Location),
	}
}

// Add saves a new location to the store.
func (s *InMemoryLocationStore) Add(ctx context.Context, loc locations2.Location) error {
	s.Lock()
	defer s.Unlock()
	s.locations[loc.ID] = loc
	return nil
}

// GetByID retrieves a location by its local UUID.
func (s *InMemoryLocationStore) GetByID(ctx context.Context, id uuid.UUID) (locations2.Location, error) {
	s.RLock()
	defer s.RUnlock()
	loc, ok := s.locations[id]
	if !ok {
		return locations2.Location{}, fmt.Errorf("location with ID %s not found", id)
	}
	return loc, nil
}

// FindByGlobalID retrieves a location by its public, shared identifier.
func (s *InMemoryLocationStore) FindByGlobalID(ctx context.Context, globalID string) (locations2.Location, error) {
	s.RLock()
	defer s.RUnlock()
	for _, loc := range s.locations {
		if loc.GlobalID != nil && *loc.GlobalID == globalID {
			return loc, nil
		}
	}
	return locations2.Location{}, fmt.Errorf("location with global ID %s not found", globalID)
}

// ListAllForMatching returns all locations for the purpose of running matcher logic.
func (s *InMemoryLocationStore) ListAllForMatching(ctx context.Context) ([]locations2.Location, error) {
	s.RLock()
	defer s.RUnlock()

	allLocations := make([]locations2.Location, 0, len(s.locations))
	for _, loc := range s.locations {
		allLocations = append(allLocations, loc)
	}
	return allLocations, nil
}

// ListByUserID retrieves all locations for a specific user.
// REFACTOR: Method signature updated to accept urn.URN.
func (s *InMemoryLocationStore) ListByUserID(ctx context.Context, userID urn.URN) ([]locations2.Location, error) {
	s.RLock()
	defer s.RUnlock()
	var userLocations []locations2.Location
	for _, loc := range s.locations {
		if loc.UserID != nil && *loc.UserID == userID {
			userLocations = append(userLocations, loc)
		}
	}
	return userLocations, nil
}
func (s *InMemoryLocationStore) ListShared(ctx context.Context) ([]locations2.Location, error) {
	return nil, nil
}

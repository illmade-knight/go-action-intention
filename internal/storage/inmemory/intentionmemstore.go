// REFACTOR: This file is updated to align with the new URN-based QuerySpec.
// The query logic now correctly compares the URN struct.

// FILE: intentions/inmem_store.go

package inmemory

import (
	"context"
	"sync"

	"github.com/google/uuid"
	"github.com/illmade-knight/go-action-intention/pkg/intentions"
)

// InMemoryIntentionStore is a thread-safe, in-memory implementation of the Store interface.
type InMemoryIntentionStore struct {
	sync.RWMutex
	intentions map[uuid.UUID]intentions.Intention
}

// NewInMemoryStore creates a new in-memory store.
func NewInMemoryIntentionStore() intentions.Store {
	return &InMemoryIntentionStore{
		intentions: make(map[uuid.UUID]intentions.Intention),
	}
}

// Add saves a new intention to the store.
func (s *InMemoryIntentionStore) Add(ctx context.Context, intent intentions.Intention) error {
	s.Lock()
	defer s.Unlock()

	// In a real DB, this might check for duplicate IDs, but UUIDs make that rare.
	s.intentions[intent.ID] = intent
	return nil
}

// Query retrieves intentions based on the provided specification.
func (s *InMemoryIntentionStore) Query(ctx context.Context, spec intentions.QuerySpec) ([]intentions.Intention, error) {
	s.RLock()
	defer s.RUnlock()

	var results []intentions.Intention

	for _, intent := range s.intentions {
		// If a user filter is specified, and it doesn't match, skip.
		// REFACTOR: The comparison is now a direct struct comparison on the URN.
		if spec.User != nil && intent.User != *spec.User {
			continue
		}

		// If an active-at filter is specified, and the intention is not active at that time, skip.
		if spec.ActiveAt != nil {
			t := *spec.ActiveAt
			if t.Before(intent.StartTime) || t.After(intent.EndTime) {
				continue
			}
		}

		results = append(results, intent)
	}

	return results, nil
}

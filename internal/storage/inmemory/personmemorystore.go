// FILE: pkg/people/inmem_store.go

package inmemory

import (
	"context"
	"fmt"
	"sync"

	"github.com/google/uuid"
	"github.com/illmade-knight/go-action-intention/pkg/people"
)

type InMemoryPeopleStore struct {
	sync.RWMutex
	people map[uuid.UUID]people.Person
	groups map[uuid.UUID]people.Group
}

func NewInMemoryPeopleStore() people.Store {
	return &InMemoryPeopleStore{
		people: make(map[uuid.UUID]people.Person),
		groups: make(map[uuid.UUID]people.Group),
	}
}

// --- Person Methods ---

func (s *InMemoryPeopleStore) AddPerson(ctx context.Context, p people.Person) error {
	s.Lock()
	defer s.Unlock()
	s.people[p.ID] = p
	return nil
}

func (s *InMemoryPeopleStore) GetPerson(ctx context.Context, id uuid.UUID) (people.Person, error) {
	s.RLock()
	defer s.RUnlock()
	p, ok := s.people[id]
	if !ok {
		return people.Person{}, fmt.Errorf("person %s not found", id)
	}
	return p, nil
}

func (s *InMemoryPeopleStore) FindByGlobalID(ctx context.Context, globalID string) (people.Person, error) {
	s.RLock()
	defer s.RUnlock()
	for _, p := range s.people {
		if p.GlobalID != nil && *p.GlobalID == globalID {
			return p, nil
		}
	}
	return people.Person{}, fmt.Errorf("person with global ID %s not found", globalID)
}

func (s *InMemoryPeopleStore) ListAllForMatching(ctx context.Context) ([]people.Person, error) {
	s.RLock()
	defer s.RUnlock()
	allPeople := make([]people.Person, 0, len(s.people))
	for _, p := range s.people {
		allPeople = append(allPeople, p)
	}
	return allPeople, nil
}

// --- Group Methods ---

func (s *InMemoryPeopleStore) AddGroup(ctx context.Context, g people.Group) error {
	s.Lock()
	defer s.Unlock()
	s.groups[g.ID] = g
	return nil
}

func (s *InMemoryPeopleStore) GetGroup(ctx context.Context, id uuid.UUID) (people.Group, error) {
	s.RLock()
	defer s.RUnlock()
	g, ok := s.groups[id]
	if !ok {
		return people.Group{}, fmt.Errorf("group with ID %s not found", id)
	}
	return g, nil
}

func (s *InMemoryPeopleStore) AddMemberToGroup(_ context.Context, groupID, personID uuid.UUID) error {
	s.Lock()
	defer s.Unlock()
	g, ok := s.groups[groupID]
	if !ok {
		return fmt.Errorf("group with ID %s not found", groupID)
	}
	for _, memberID := range g.MemberIDs {
		if memberID == personID {
			return nil
		}
	}
	g.MemberIDs = append(g.MemberIDs, personID)
	s.groups[groupID] = g
	return nil
}

// REFACTOR: This new file provides the implementation for the PayloadBuilder
// and Sender components, written to be fully URN-aware from the start.

// FILE: pkg/sharing/sharing.go

package sharing

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/illmade-knight/go-action-intention/internal/clients"
	"github.com/illmade-knight/go-action-intention/pkg/crypto"
	"github.com/illmade-knight/go-action-intention/pkg/intentions"
	"github.com/illmade-knight/go-action-intention/pkg/locations"
	"github.com/illmade-knight/go-action-intention/pkg/people"
	"github.com/illmade-knight/go-secure-messaging/pkg/transport"
	"github.com/illmade-knight/go-secure-messaging/pkg/urn"
	"github.com/rs/zerolog"
)

// --- PayloadBuilder ---

// PayloadBuilder is responsible for assembling the complete data graph for a given intention.
type PayloadBuilder struct {
	intentionStore intentions.Store
	locationStore  locations.Store
	personStore    people.Store
}

// NewPayloadBuilder creates a new payload builder.
func NewPayloadBuilder(iStore intentions.Store, lStore locations.Store, pStore people.Store) *PayloadBuilder {
	return &PayloadBuilder{
		intentionStore: iStore,
		locationStore:  lStore,
		personStore:    pStore,
	}
}

// BuildForIntention traverses the data graph starting from a single intention
// and collects all related entities into a self-contained payload.
func (b *PayloadBuilder) BuildForIntention(ctx context.Context, id uuid.UUID) (*SharedPayload, error) {
	// 1. Fetch the root intention.
	// We need to create a temporary query spec to get a single intention by ID.
	// In a real system, the store might have a GetByID method.
	allIntentions, err := b.intentionStore.Query(ctx, intentions.QuerySpec{})
	if err != nil {
		return nil, fmt.Errorf("failed to query for root intention: %w", err)
	}
	var rootIntention *intentions.Intention
	for _, intent := range allIntentions {
		if intent.ID == id {
			i := intent // Create a new variable to take its address
			rootIntention = &i
			break
		}
	}
	if rootIntention == nil {
		return nil, fmt.Errorf("intention with ID %s not found", id)
	}

	payload := &SharedPayload{
		Intention: *rootIntention,
		Locations: make(map[string]locations.Location),
		People:    make(map[string]people.Person),
		Groups:    make(map[string]people.Group),
	}

	// 2. Traverse the intention's targets and fetch all related data.
	for _, target := range rootIntention.Targets {
		switch t := target.(type) {
		case intentions.LocationTarget:
			loc, err := b.locationStore.GetByID(ctx, t.LocationID)
			if err != nil {
				return nil, fmt.Errorf("failed to get location %s: %w", t.LocationID, err)
			}
			payload.Locations[loc.ID.String()] = loc
		case intentions.ProximityTarget:
			for _, personID := range t.PersonIDs {
				p, err := b.personStore.GetPerson(ctx, personID)
				if err != nil {
					return nil, fmt.Errorf("failed to get person %s: %w", personID, err)
				}
				payload.People[p.ID.String()] = p
			}
			for _, groupID := range t.GroupIDs {
				g, err := b.personStore.GetGroup(ctx, groupID)
				if err != nil {
					return nil, fmt.Errorf("failed to get group %s: %w", groupID, err)
				}
				payload.Groups[g.ID.String()] = g
			}
		}
	}

	return payload, nil
}

// --- Sender ---

// Sender handles the cryptographic and networking logic for sharing a payload.
type Sender struct {
	keyClient     *clients.KeyServiceClient
	routingClient *clients.RoutingServiceClient
	logger        zerolog.Logger
}

// NewSender creates a new sender.
func NewSender(keyClient *clients.KeyServiceClient, routingClient *clients.RoutingServiceClient, logger zerolog.Logger) *Sender {
	return &Sender{
		keyClient:     keyClient,
		routingClient: routingClient,
		logger:        logger,
	}
}

// Send encrypts a payload and dispatches it to the recipient via the routing service.
func (s *Sender) Send(ctx context.Context, from, to urn.URN, senderPrivKey []byte, payload SharedPayload) error {
	s.logger.Info().
		Str("from", from.String()).
		Str("to", to.String()).
		Msg("Preparing to send shared payload")

	// 1. Fetch the recipient's public key.
	recipientPubKey, err := s.keyClient.GetKey(ctx, to)
	if err != nil {
		return fmt.Errorf("could not get recipient's public key: %w", err)
	}

	// 2. Marshal the payload to JSON.
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("could not marshal shared payload: %w", err)
	}

	// 3. Perform hybrid encryption.
	encryptedKey, encryptedData, err := crypto.Encrypt(payloadBytes, nil, recipientPubKey)
	if err != nil {
		return fmt.Errorf("could not encrypt payload: %w", err)
	}

	// 4. Sign the encrypted data.
	signature, err := crypto.Sign(encryptedData, senderPrivKey)
	if err != nil {
		return fmt.Errorf("could not sign payload: %w", err)
	}

	// 5. Create and send the secure envelope.
	envelope := &transport.SecureEnvelope{
		SenderID:              from,
		RecipientID:           to,
		MessageID:             uuid.NewString(),
		EncryptedData:         encryptedData,
		EncryptedSymmetricKey: encryptedKey,
		Signature:             signature,
	}

	return s.routingClient.Send(ctx, envelope)
}

// SharedPayload is a self-contained, portable representation of an intention
// and all its related data (the "sub-graph").
type SharedPayload struct {
	Intention intentions.Intention          `json:"intention"`
	Locations map[string]locations.Location `json:"locations"`
	People    map[string]people.Person      `json:"people"`
	Groups    map[string]people.Group       `json:"groups"`
}

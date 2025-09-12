// REFACTOR: This file is updated to use the canonical urn.URN type for all
// user-related identifiers, replacing the primitive string type.

// FILE: intentions/models.go

package intentions

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/illmade-knight/go-secure-messaging/pkg/urn"
)

// Target represents the object or destination of an intention.
// It's an interface to allow for different kinds of targets like
// physical locations, people, or even online activities.
type Target interface {
	// Type returns a string identifier for the kind of target (e.g., "Location").
	Type() string
	// Description provides a human-readable summary of the target.
	Description() string
}

// --- Concrete Target Implementations ---

// LocationTarget represents a physical place by referencing its unique ID.
// The full location details are managed by the locations package.
type LocationTarget struct {
	LocationID uuid.UUID
}

func (l LocationTarget) Type() string {
	return "Location"
}

// Description now only returns the ID. The service layer will be responsible
// for "hydrating" this with the full location name for display.
func (l LocationTarget) Description() string {
	return fmt.Sprintf("ID: %s", l.LocationID)
}

// ProximityTarget now represents being with specific people or groups by ID.
type ProximityTarget struct {
	PersonIDs []uuid.UUID
	GroupIDs  []uuid.UUID
}

func (p ProximityTarget) Type() string {
	return "Proximity"
}

func (p ProximityTarget) Description() string {
	return fmt.Sprintf("People: %d, Groups: %d", len(p.PersonIDs), len(p.GroupIDs))
}

// --- Main Intention Struct ---

// Intention holds the complete details of a user's plan.
type Intention struct {
	ID           uuid.UUID
	User         urn.URN
	Participants []urn.URN
	Action       string
	Targets      []Target
	StartTime    time.Time
	EndTime      time.Time
	CreatedAt    time.Time
}

// --- Custom JSON Marshaling for polymorphic Targets ---

// targetWrapper is a private struct used for custom JSON marshaling.
// It includes a 'Type' field to act as a discriminator.
type targetWrapper struct {
	Type   string      `json:"type"`
	Target interface{} `json:"target"`
}

// MarshalJSON provides a custom implementation to correctly serialize the
// Intention struct, specifically handling the polymorphic Target interface slice.
func (i Intention) MarshalJSON() ([]byte, error) {
	// Use a type alias to avoid an infinite recursion loop with json.Marshal.
	type Alias Intention
	// Create a temporary struct with a raw message slice for targets.
	aux := struct {
		Targets []json.RawMessage `json:"Targets"`
		*Alias
	}{
		Alias: (*Alias)(&i),
	}

	// Manually marshal each target with its type discriminator.
	for _, target := range i.Targets {
		wrappedTarget := targetWrapper{
			Type:   target.Type(),
			Target: target,
		}
		targetBytes, err := json.Marshal(wrappedTarget)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal target: %w", err)
		}
		aux.Targets = append(aux.Targets, targetBytes)
	}

	return json.Marshal(aux)
}

// UnmarshalJSON provides a custom implementation to correctly deserialize the
// Intention struct, handling the polymorphic Target interface slice.
func (i *Intention) UnmarshalJSON(data []byte) error {
	// Use a type alias to avoid an infinite recursion loop.
	type Alias Intention
	// Create a temporary struct to unmarshal into, capturing targets as raw messages.
	aux := struct {
		Targets []json.RawMessage `json:"Targets"`
		*Alias
	}{
		Alias: (*Alias)(i),
	}

	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}

	// Now, process the raw target messages.
	for _, rawTarget := range aux.Targets {
		var typeDetect struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(rawTarget, &typeDetect); err != nil {
			return fmt.Errorf("failed to detect target type: %w", err)
		}

		var targetData struct {
			Target json.RawMessage `json:"target"`
		}
		if err := json.Unmarshal(rawTarget, &targetData); err != nil {
			return fmt.Errorf("failed to extract nested target data: %w", err)
		}

		// Based on the detected type, unmarshal into the correct concrete struct.
		switch typeDetect.Type {
		case "Location":
			var locTarget LocationTarget
			if err := json.Unmarshal(targetData.Target, &locTarget); err != nil {
				return err
			}
			i.Targets = append(i.Targets, locTarget)
		case "Proximity":
			var proxTarget ProximityTarget
			if err := json.Unmarshal(targetData.Target, &proxTarget); err != nil {
				return err
			}
			i.Targets = append(i.Targets, proxTarget)
		default:
			return fmt.Errorf("unknown target type '%s' during unmarshal", typeDetect.Type)
		}
	}

	return nil
}

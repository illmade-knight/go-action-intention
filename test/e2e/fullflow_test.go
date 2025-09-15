//go:build integration

// REFACTOR: This is the definitive end-to-end test. It validates the entire
// ecosystem by running real, in-memory instances of the key-service and
// routing-service and using the fully URN-aware action-intention logic.

package e2e_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"cloud.google.com/go/firestore"
	"cloud.google.com/go/pubsub/v2"
	"github.com/illmade-knight/go-action-intention/internal/clients"
	"github.com/illmade-knight/go-action-intention/internal/storage/inmemory"
	"github.com/illmade-knight/go-action-intention/pkg/crypto"
	"github.com/illmade-knight/go-action-intention/pkg/intentions"
	"github.com/illmade-knight/go-action-intention/pkg/locations"
	"github.com/illmade-knight/go-action-intention/pkg/people"
	"github.com/illmade-knight/go-action-intention/pkg/sharing"
	"github.com/illmade-knight/go-dataflow/pkg/cache"
	keyservicetest "github.com/illmade-knight/go-key-service/test"
	"github.com/illmade-knight/go-routing-service/pkg/routing"
	routingservicetest "github.com/illmade-knight/go-routing-service/test"
	"github.com/illmade-knight/go-secure-messaging/pkg/transport"
	"github.com/illmade-knight/go-secure-messaging/pkg/urn"
	"github.com/illmade-knight/go-test/emulators"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mockFullPushNotifier struct {
	t               *testing.T
	payloadReceived chan sharing.SharedPayload
	keyStore        map[string][]byte // map[urn_string]pem
}

func (m *mockFullPushNotifier) Notify(_ context.Context, _ []routing.DeviceToken, envelope *transport.SecureEnvelope) error {
	// This simulates Bob's device receiving the push notification and then
	// fetching and decrypting the payload.
	bobPrivKey, ok := m.keyStore[envelope.RecipientID.String()]
	require.True(m.t, ok, "Bob's private key should be in the mock store")

	payloadBytes, err := crypto.Decrypt(envelope.EncryptedSymmetricKey, envelope.EncryptedData, nil, bobPrivKey)
	require.NoError(m.t, err)

	var receivedPayload sharing.SharedPayload
	err = json.Unmarshal(payloadBytes, &receivedPayload)
	require.NoError(m.t, err)

	m.payloadReceived <- receivedPayload
	return nil
}

func TestFullFlow(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	logger := zerolog.New(zerolog.NewTestWriter(t))

	// --- 1. Setup: Create URNs for our test users ---
	userAlice, err := urn.New(urn.SecureMessaging, "user", "alice")
	require.NoError(t, err)
	userBob, err := urn.New(urn.SecureMessaging, "user", "bob")
	require.NoError(t, err)

	// --- 2. Setup: Start real services using high-fidelity test helpers ---
	keyServiceServer := keyservicetest.NewTestServer()
	t.Cleanup(keyServiceServer.Close)

	// Create emulators and clients to pass to the routing service test server.
	const projectID = "test-project"
	pubsubConn := emulators.SetupPubsubEmulator(t, ctx, emulators.GetDefaultPubsubConfig(projectID))
	psClient, err := pubsub.NewClient(ctx, projectID, pubsubConn.ClientOptions...)
	require.NoError(t, err)
	t.Cleanup(func() { _ = psClient.Close() })

	firestoreConn := emulators.SetupFirestoreEmulator(t, ctx, emulators.GetDefaultFirestoreConfig(projectID))
	fsClient, err := firestore.NewClient(ctx, projectID, firestoreConn.ClientOptions...)
	require.NoError(t, err)
	t.Cleanup(func() { _ = fsClient.Close() })

	payloadReceived := make(chan sharing.SharedPayload, 1)
	sharedKeyStore := make(map[string][]byte)

	tokenFetcher, err := routingservicetest.NewTestFirestoreTokenFetcher(ctx, fsClient, projectID, logger)
	require.NoError(t, err)
	_, err = fsClient.Collection("device-tokens").Doc(userBob.String()).Set(ctx, map[string]interface{}{
		"Tokens": []routing.DeviceToken{{Token: "e2e-test-token-bob"}},
	})
	require.NoError(t, err)

	messageStore, err := routingservicetest.NewTestMessageStore(fsClient, logger)
	require.NoError(t, err)

	routingDeps := &routing.Dependencies{
		PresenceCache:      cache.NewInMemoryCache[urn.URN, routing.ConnectionInfo](nil),
		DeviceTokenFetcher: tokenFetcher,
		PushNotifier:       &mockFullPushNotifier{t: t, payloadReceived: payloadReceived, keyStore: sharedKeyStore},
		MessageStore:       messageStore,
	}

	// This now calls a corrected NewTestServer helper that accepts the dependencies.
	routingServiceServer := routingservicetest.NewTestServer(t, ctx, psClient, fsClient, routingDeps)
	t.Cleanup(routingServiceServer.Close)

	// --- 3. Setup: Create service clients pointing to our test servers ---
	keyServiceClient := clients.NewKeyServiceClient(keyServiceServer.URL, logger)
	routingServiceClient := clients.NewRoutingServiceClient(routingServiceServer.URL, logger)

	// --- 4. Setup: Create in-memory stores for Alice's local instance ---
	aliceIntentionStore := inmemory.NewInMemoryIntentionStore()
	aliceLocationStore := inmemory.NewInMemoryLocationStore()
	alicePeopleStore := inmemory.NewInMemoryPeopleStore()
	aliceIntentionSvc := intentions.NewIntentionService(aliceIntentionStore)
	aliceLocationService := locations.NewService(aliceLocationStore)
	alicePeopleService := people.NewService(alicePeopleStore)

	// --- 5. Alice's Flow: Generate keys and create data ---
	alicePrivateKey, alicePublicKey, err := crypto.GenerateKeys()
	require.NoError(t, err)
	err = keyServiceClient.StoreKey(ctx, userAlice, alicePublicKey)
	require.NoError(t, err)

	bobPrivateKey, bobPublicKey, err := crypto.GenerateKeys()
	require.NoError(t, err)
	err = keyServiceClient.StoreKey(ctx, userBob, bobPublicKey)
	require.NoError(t, err)
	sharedKeyStore[userBob.String()] = bobPrivateKey // Give the mock Bob's key

	// Alice creates a person and a location on her "device"
	alice, err := urn.New(urn.SecureMessaging, "user", "Alice")
	require.NoError(t, err)
	_, err = alicePeopleService.CreatePerson(ctx, alice.EntityID(), &alice)
	require.NoError(t, err)
	home, err := aliceLocationService.AddUserLocation(ctx, userAlice, "Alice's House", "Residence")
	require.NoError(t, err)

	// Alice creates an intention
	locTarget := intentions.LocationTarget{LocationID: home.ID}
	intention, err := aliceIntentionSvc.AddIntention(ctx, userAlice, "Work from Home", []intentions.Target{locTarget}, time.Now(), time.Now().Add(8*time.Hour))
	require.NoError(t, err)

	// --- 6. Alice's Flow: Create and send the shared payload ---
	payloadBuilder := sharing.NewPayloadBuilder(aliceIntentionStore, aliceLocationStore, alicePeopleStore)
	payload, err := payloadBuilder.BuildForIntention(ctx, intention.ID)
	require.NoError(t, err)

	sender := sharing.NewSender(keyServiceClient, routingServiceClient, logger)
	err = sender.Send(ctx, userAlice, userBob, alicePrivateKey, *payload)
	require.NoError(t, err)

	// --- 7. Bob's Flow: Verify the payload received via the mock push notifier ---
	select {
	case receivedPayload := <-payloadReceived:
		t.Log("✅ Payload successfully received and decrypted on Bob's side.")
		assert.Equal(t, intention.ID, receivedPayload.Intention.ID)
		assert.Equal(t, userAlice, receivedPayload.Intention.User)
		require.Contains(t, receivedPayload.Locations, home.ID.String())
		assert.Equal(t, "Alice's House", receivedPayload.Locations[home.ID.String()].Name)
	case <-time.After(10 * time.Second):
		t.Fatal("Test timed out waiting for payload to be received")
	}
}

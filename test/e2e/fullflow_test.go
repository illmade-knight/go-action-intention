//go:build integration

package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"cloud.google.com/go/firestore"
	"cloud.google.com/go/pubsub/v2"
	"github.com/google/uuid"
	"github.com/illmade-knight/go-dataflow/pkg/cache"
	"github.com/illmade-knight/go-secure-messaging/pkg/transport"
	"github.com/illmade-knight/go-test/emulators"
	"github.com/illmade-knight/routing-service/pkg/routing"
	"github.com/illmade-knight/routing-service/routingservice"
	routingtest "github.com/illmade-knight/routing-service/test" // REFACTOR: Use the public test helper package
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFullStoreAndRetrieveFlow(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	logger := zerolog.New(zerolog.NewTestWriter(t))
	const projectID = "test-project"
	runID := uuid.NewString()

	// 1. Setup Emulators
	pubsubConn := emulators.SetupPubsubEmulator(t, ctx, emulators.GetDefaultPubsubConfig(projectID))
	psClient, err := pubsub.NewClient(ctx, projectID, pubsubConn.ClientOptions...)
	require.NoError(t, err)
	t.Cleanup(func() { _ = psClient.Close() })

	firestoreConn := emulators.SetupFirestoreEmulator(t, ctx, emulators.GetDefaultFirestoreConfig(projectID))
	fsClient, err := firestore.NewClient(ctx, projectID, firestoreConn.ClientOptions...)
	require.NoError(t, err)
	t.Cleanup(func() { _ = fsClient.Close() })

	// 2. Arrange service dependencies using public test helpers
	recipientUserID := "user-bob"
	_, err = fsClient.Collection("device-tokens").Doc(recipientUserID).Set(ctx, map[string]interface{}{
		"Tokens": []routing.DeviceToken{{Token: "persistent-device-token-123", Platform: "ios"}},
	})
	require.NoError(t, err)

	tokenFetcher, err := routingtest.NewTestFirestoreTokenFetcher(ctx, fsClient, projectID, logger)
	require.NoError(t, err)

	messageStore, err := routingtest.NewTestMessageStore(fsClient, logger)
	require.NoError(t, err)

	offlineHandled := make(chan string, 1)
	routingDeps := &routing.Dependencies{
		PresenceCache:      cache.NewInMemoryCache[string, routing.ConnectionInfo](nil),
		DeviceTokenFetcher: tokenFetcher,
		PushNotifier:       &mockPushNotifier{handled: offlineHandled},
		MessageStore:       messageStore,
	}

	ingressTopicID := "ingress-topic-" + runID
	subID := "sub-" + runID
	createPubsubResources(t, ctx, psClient, projectID, ingressTopicID, subID)
	consumer, err := routingtest.NewTestConsumer(subID, psClient, logger)
	require.NoError(t, err)
	producer := routingtest.NewTestProducer(psClient.Publisher(ingressTopicID))

	// 3. Start the Routing Service
	routingService, err := routingservice.New(&routing.Config{HTTPListenAddr: ":0"}, routingDeps, consumer, producer, logger)
	require.NoError(t, err)
	require.NoError(t, routingService.Start(ctx))
	t.Cleanup(func() { _ = routingService.Shutdown(context.Background()) })

	// --- PHASE 1: Send message and verify storage ---
	t.Log("Phase 1: Sending message to offline user...")
	envelope := transport.SecureEnvelope{MessageID: uuid.NewString(), RecipientID: recipientUserID}
	envelopeBytes, err := json.Marshal(envelope)
	require.NoError(t, err)

	var routingServerURL string
	require.Eventually(t, func() bool {
		port := routingService.GetHTTPPort()
		if port != "" {
			routingServerURL = "http://localhost" + port
			return true
		}
		return false
	}, 5*time.Second, 50*time.Millisecond)

	sendReq, _ := http.NewRequest(http.MethodPost, routingServerURL+"/send", bytes.NewReader(envelopeBytes))
	sendReq.Header.Set("Content-Type", "application/json")
	sendResp, err := http.DefaultClient.Do(sendReq)
	require.NoError(t, err)
	require.Equal(t, http.StatusAccepted, sendResp.StatusCode)

	select {
	case receivedRecipientID := <-offlineHandled:
		require.Equal(t, recipientUserID, receivedRecipientID)
		t.Log("✅ Push notification correctly triggered.")
	case <-time.After(15 * time.Second):
		t.Fatal("Test timed out waiting for push notification")
	}

	docs, err := fsClient.Collection("user-messages").Doc(recipientUserID).Collection("messages").Documents(ctx).GetAll()
	require.NoError(t, err)
	require.Len(t, docs, 1, "Expected exactly one message to be stored in firestore")
	t.Log("✅ Message correctly stored in Firestore.")

	// --- PHASE 2: Retrieve message and verify cleanup ---
	t.Log("Phase 2: Retrieving message as user comes online...")
	getReq, _ := http.NewRequest(http.MethodGet, routingServerURL+"/messages", nil)
	getReq.Header.Set("X-User-ID", recipientUserID)
	getResp, err := http.DefaultClient.Do(getReq)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, getResp.StatusCode)

	var receivedEnvelopes []*transport.SecureEnvelope
	err = json.NewDecoder(getResp.Body).Decode(&receivedEnvelopes)
	require.NoError(t, err)
	require.Len(t, receivedEnvelopes, 1)
	assert.Equal(t, envelope.MessageID, receivedEnvelopes[0].MessageID)
	t.Log("✅ Correct message retrieved from /messages endpoint.")

	docsAfter, err := fsClient.Collection("user-messages").Doc(recipientUserID).Collection("messages").Documents(ctx).GetAll()
	require.NoError(t, err)
	require.Empty(t, docsAfter, "Expected message to be deleted from firestore after retrieval")
	t.Log("✅ Message correctly deleted from Firestore after retrieval.")
}

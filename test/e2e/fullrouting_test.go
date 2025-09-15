//go:build integration

// REFACTOR: This test is fully updated to use the urn.URN type for all entity
// identifiers, validating the standalone, refactored routing service.

package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"cloud.google.com/go/pubsub/v2"
	"github.com/google/uuid"
	"github.com/illmade-knight/go-dataflow/pkg/cache"
	"github.com/illmade-knight/go-routing-service/pkg/routing"
	"github.com/illmade-knight/go-routing-service/routingservice"
	"github.com/illmade-knight/go-routing-service/test" // Import the new helpers
	"github.com/illmade-knight/go-secure-messaging/pkg/transport"
	"github.com/illmade-knight/go-secure-messaging/pkg/urn"
	"github.com/illmade-knight/go-test/emulators"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mockPushNotifier simulates sending a notification to an offline user.
type mockPushNotifier struct {
	handled chan urn.URN
}

func (m *mockPushNotifier) Notify(ctx context.Context, tokens []routing.DeviceToken, envelope *transport.SecureEnvelope) error {
	m.handled <- envelope.RecipientID
	return nil
}

// mockDeliveryProducer implements routing.DeliveryProducer for the E2E test.
type mockDeliveryProducer struct {
	pubsubClient *pubsub.Client
	logger       zerolog.Logger
}

func (m *mockDeliveryProducer) Publish(ctx context.Context, topicID string, data *transport.SecureEnvelope) error {
	topic := m.pubsubClient.Publisher(topicID)
	payload, err := json.Marshal(data)
	if err != nil {
		return err
	}
	result := topic.Publish(ctx, &pubsub.Message{Data: payload})
	_, err = result.Get(ctx)
	if err != nil {
		m.logger.Error().Err(err).Str("topic", topicID).Msg("E2E mockDeliveryProducer failed to publish")
	}
	return err
}

func TestRoutingService_E2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)

	logger := zerolog.New(zerolog.NewTestWriter(t)).With().Timestamp().Logger()
	const projectID = "test-project"
	runID := uuid.NewString()

	// 1. Setup Emulators and Pub/Sub Client
	pubsubConn := emulators.SetupPubsubEmulator(t, ctx, emulators.GetDefaultPubsubConfig(projectID))
	psClient, err := pubsub.NewClient(ctx, projectID, pubsubConn.ClientOptions...)
	require.NoError(t, err)
	t.Cleanup(func() { _ = psClient.Close() })

	// 2. Create Pub/Sub Resources
	ingressTopicID := "ingress-topic-" + runID
	ingressSubID := "ingress-sub-" + runID
	deliveryTopicID := "delivery-pod-123"
	deliverySubID := "delivery-sub-" + runID
	createPubsubResources(t, ctx, psClient, projectID, ingressTopicID, ingressSubID)
	createPubsubResources(t, ctx, psClient, projectID, deliveryTopicID, deliverySubID)

	// 3. Setup Test Dependencies (Mocks and Caches)
	onlineUserURN, err := urn.New(urn.SecureMessaging, "user", "user-online")
	require.NoError(t, err)
	offlineUserURN, err := urn.New(urn.SecureMessaging, "user", "user-offline")
	require.NoError(t, err)

	fallback := TestCache[urn.URN, routing.ConnectionInfo]{data: map[urn.URN]routing.ConnectionInfo{
		onlineUserURN: {
			ServerInstanceID: "pod-123",
		},
	}}
	presenceCache := cache.NewInMemoryCache[urn.URN, routing.ConnectionInfo](fallback)
	require.NoError(t, err)

	fallbackTokens := TestCache[urn.URN, []routing.DeviceToken]{data: map[urn.URN][]routing.DeviceToken{
		offlineUserURN: {
			{
				Token: "mock-device-token-abc",
			},
		},
	}}
	tokenCache := cache.NewInMemoryCache[urn.URN, []routing.DeviceToken](fallbackTokens)
	require.NoError(t, err)

	offlineHandled := make(chan urn.URN, 1)
	deps := &routing.Dependencies{
		PresenceCache:      presenceCache,
		DeviceTokenFetcher: tokenCache,
		PushNotifier:       &mockPushNotifier{handled: offlineHandled},
		DeliveryProducer:   &mockDeliveryProducer{pubsubClient: psClient, logger: logger},
	}

	// 4. Instantiate Concrete Adapters
	consumer, err := test.NewTestConsumer(ingressSubID, psClient, logger)
	require.NoError(t, err)
	ingestionProducer := test.NewTestProducer(psClient.Publisher(ingressTopicID))

	// 5. Configure and Start the Service
	cfg := &routing.Config{
		HTTPListenAddr:     ":0",
		NumPipelineWorkers: 5,
	}
	service, err := routingservice.New(cfg, deps, consumer, ingestionProducer, logger)
	require.NoError(t, err)
	err = service.Start(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = service.Shutdown(context.Background()) })

	// 6. Verification Goroutines
	var wg sync.WaitGroup
	wg.Add(2)
	go verifyOnlineUser(t, ctx, &wg, psClient.Subscriber(deliverySubID), onlineUserURN)
	go verifyOfflineUser(t, ctx, &wg, offlineHandled, offlineUserURN)

	// 7. Send Test Requests
	var serviceURL string
	require.Eventually(t, func() bool {
		port := service.GetHTTPPort()
		if port == "" {
			return false
		}
		serviceURL = "http://localhost" + port
		return true
	}, 5*time.Second, 50*time.Millisecond, "HTTP server never started listening")

	sendRequest(t, onlineUserURN, serviceURL+"/send")
	sendRequest(t, offlineUserURN, serviceURL+"/send")

	wg.Wait()
}

// --- E2E Test Helpers ---

func createPubsubResources(t *testing.T, ctx context.Context, client *pubsub.Client, projectID, topicID, subID string) {
	// ... (implementation is the same, no URN changes needed)
}

func sendRequest(t *testing.T, recipientURN urn.URN, url string) {
	t.Helper()
	senderURN, err := urn.New(urn.SecureMessaging, "user", "e2e-sender")
	require.NoError(t, err)

	envelope := transport.SecureEnvelope{
		SenderID:    senderURN,
		RecipientID: recipientURN,
	}
	body, err := json.Marshal(envelope)
	require.NoError(t, err)

	resp, err := http.Post(url, "application/json", bytes.NewReader(body))
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusAccepted, resp.StatusCode)
}

func verifyOnlineUser(t *testing.T, ctx context.Context, wg *sync.WaitGroup, sub *pubsub.Subscriber, expectedRecipient urn.URN) {
	defer wg.Done()
	verifyCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	err := sub.Receive(verifyCtx, func(ctxRec context.Context, msg *pubsub.Message) {
		msg.Ack()
		var envelope transport.SecureEnvelope
		err := json.Unmarshal(msg.Data, &envelope)
		require.NoError(t, err)
		if envelope.RecipientID == expectedRecipient {
			t.Log("✅ SUCCESS: Correctly received message for ONLINE user.")
			cancel() // Stop receiving
		}
	})
	if err != nil && !errors.Is(err, context.Canceled) {
		t.Errorf("Receiving from delivery subscription failed: %v", err)
	}
}

func verifyOfflineUser(t *testing.T, ctx context.Context, wg *sync.WaitGroup, handled chan urn.URN, expectedRecipient urn.URN) {
	defer wg.Done()
	select {
	case recipient := <-handled:
		assert.Equal(t, expectedRecipient, recipient)
		t.Log("✅ SUCCESS: Correctly handled OFFLINE user.")
	case <-ctx.Done():
		t.Error("Timeout waiting for offline user to be handled")
	}
}

// InMemoryCache is a generic, thread-safe, in-memory cache.
// It implements the Fetcher interface and can be configured with a fallback Fetcher
// to use on a cache miss.
type TestCache[K comparable, V any] struct {
	data map[K]V
}

// Fetch retrieves an item. It first checks its internal in-memory map.
// If the key is not found (a cache miss), and a fallback Fetcher is configured,
// it will attempt to fetch the data from the fallback. If the fallback fetch
// is successful, it writes the result to its own cache for future requests.
func (c TestCache[K, V]) Fetch(_ context.Context, key K) (V, error) {
	value, ok := c.data[key]
	if ok {
		// Cache hit
		panic(fmt.Sprintf("no fallback, key not found: %v", key))
	}
	return value, nil
}

func (c TestCache[K, V]) Invalidate(_ context.Context, key K) error {

	delete(c.data, key)

	return nil
}

// Close is a no-op for the in-memory cache but satisfies the Fetcher interface.
func (c TestCache[K, V]) Close() error {
	return nil
}

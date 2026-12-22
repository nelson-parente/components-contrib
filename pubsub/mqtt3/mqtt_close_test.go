/*
Copyright 2026 The Dapr Authors
Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at
    http://www.apache.org/licenses/LICENSE-2.0
Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package mqtt

import (
	"context"
	"fmt"
	"testing"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/stretchr/testify/require"

	"github.com/dapr/components-contrib/pubsub"
	"github.com/dapr/kit/logger"
)

func newSubscribedPubSub(t *testing.T, ctx context.Context, topics int) *mqttPubSub {
	t.Helper()

	m := NewMQTTPubSub(logger.NewLogger("mqtt-test")).(*mqttPubSub)
	m.metadata = &mqttMetadata{}
	m.conn = newMockedMQTTClient(make(chan mqttMessage))
	m.topics = make(map[string]mqttPubSubSubscription)

	for i := range topics {
		err := m.Subscribe(ctx, pubsub.SubscribeRequest{Topic: fmt.Sprintf("topic-%d", i)},
			func(context.Context, *pubsub.NewMessage) error { return nil })
		require.NoError(t, err)
	}
	return m
}

// The runtime cancels the context of each subscription at the same time as it
// closes the component. Each subscription then removes its topic while Close
// clears all of them. This must not be a concurrent map write, which stops the
// process, and it must not be a deadlock.
func TestCloseWhileSubscriptionsAreCanceled(t *testing.T) {
	for range 200 {
		ctx, cancel := context.WithCancel(t.Context())
		m := newSubscribedPubSub(t, ctx, 20)

		closed := make(chan error, 1)
		go cancel()
		go func() { closed <- m.Close() }()

		select {
		case err := <-closed:
			require.NoError(t, err)
		case <-time.After(10 * time.Second):
			require.FailNow(t, "Close did not return")
		}
		require.Empty(t, m.topics)
	}
}

// The handler lookup reads the topics while a canceled subscription removes its own.
func TestHandlerLookupWhileSubscriptionsAreCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	m := newSubscribedPubSub(t, ctx, 200)

	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 2000 {
			m.handlerForTopic("not-subscribed")
		}
	}()
	cancel()
	<-done

	require.Eventually(t, func() bool {
		m.subscribingLock.RLock()
		defer m.subscribingLock.RUnlock()
		return len(m.topics) == 0
	}, 10*time.Second, 10*time.Millisecond)
	require.NoError(t, m.Close())
}

// unsubscribeBlockedClient never completes the token of an Unsubscribe call.
// This is what the real client does when the broker does not answer.
type unsubscribeBlockedClient struct {
	*mockedMQTTClient
	called chan struct{}
}

func (c *unsubscribeBlockedClient) Unsubscribe(...string) mqtt.Token {
	close(c.called)
	return &mockedMQTTToken{complete: make(chan struct{})}
}

func TestCloseDoesNotWaitForUnsubscribe(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	m := newSubscribedPubSub(t, ctx, 1)
	m.metadata.CleanSession = true
	client := &unsubscribeBlockedClient{newMockedMQTTClient(make(chan mqttMessage)), make(chan struct{})}
	m.conn = client

	cancel()
	<-client.called

	start := time.Now()
	require.NoError(t, m.Close())
	require.Less(t, time.Since(start), defaultWait/2)
}

func TestSubscribeAfterClose(t *testing.T) {
	m := newSubscribedPubSub(t, t.Context(), 1)
	require.NoError(t, m.Close())

	err := m.Subscribe(t.Context(), pubsub.SubscribeRequest{Topic: "topic"},
		func(context.Context, *pubsub.NewMessage) error { return nil })
	require.ErrorContains(t, err, "component is closed")
	require.Empty(t, m.topics)
}

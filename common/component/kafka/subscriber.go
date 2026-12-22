/*
Copyright 2024 The Dapr Authors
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

package kafka

import (
	"context"
	"errors"
	"time"

	"github.com/dapr/components-contrib/pubsub"
)

// Subscribe adds a handler and configuration for a topic, and subscribes.
// Unsubscribes to the topic on context cancel.
func (k *Kafka) Subscribe(ctx context.Context, handlerConfig SubscriptionHandlerConfig, topics ...string) {
	k.subscribeLock.Lock()
	defer k.subscribeLock.Unlock()
	k.lastSubscribeID++
	id := k.lastSubscribeID
	if k.topicOwners == nil {
		k.topicOwners = make(map[string]uint64, len(topics))
	}
	for _, topic := range topics {
		k.subscribeTopics[topic] = handlerConfig
		k.topicOwners[topic] = id
	}

	k.logger.Debugf("Subscribing to topic: %v", topics)

	k.reloadConsumerGroup()

	k.wg.Add(1)
	go func() {
		defer k.wg.Done()
		isGraceful := false

		select {
		case <-ctx.Done():
			if errors.Is(context.Cause(ctx), pubsub.ErrGracefulShutdown) {
				isGraceful = true
				k.logger.Debugf("Kafka component is closing. Context is done due to shutdown process.")
			}
		case <-k.closeCh:
			k.logger.Debugf("Kafka component is closing. Channel is closed.")
		}

		k.subscribeLock.Lock()
		defer k.subscribeLock.Unlock()

		// This teardown is asynchronous: the caller that cancels ctx cannot
		// wait for it, and can subscribe to the same topic again before this
		// goroutine gets the lock. Such a topic belongs to the newer
		// subscription. Removing it here would stop consumption with no error
		// and nothing to start it again.
		owned := make([]string, 0, len(topics))
		for _, topic := range topics {
			if k.topicOwners[topic] == id {
				owned = append(owned, topic)
			}
		}
		if len(owned) == 0 {
			k.logger.Debugf("Not unsubscribing from topics %v: a newer subscription uses them", topics)
			return
		}

		// On graceful shutdown, pause fetching from the broker before tearing
		// down the consumer group. Pausing here stops Sarama from issuing
		// further FetchRequests while the consume goroutine winds down,
		// keeping the close path quieter and bounding any last-second
		// claim-buffer growth between session cancel and LeaveGroup.
		if cg := k.currentConsumerGroup(); isGraceful && cg != nil {
			k.logger.Debugf("Pausing all partitions before closing consumer group.")
			cg.PauseAll()
		}

		k.logger.Debugf("Unsubscribing to topic: %v", owned)

		for _, topic := range owned {
			delete(k.subscribeTopics, topic)
			delete(k.topicOwners, topic)
		}

		k.reloadConsumerGroup()

		// Only the last subscription to exit closes the consumer group.
		// Closing while sibling Subscribe goroutines still hold subscriptions
		// on the same component would race with the new consume goroutine
		// reloadConsumerGroup just started for the remaining topics, leaving
		// it to error out with "tried to use a consumer group that was
		// closed".
		if cg := k.currentConsumerGroup(); isGraceful && len(k.subscribeTopics) == 0 && cg != nil {
			k.logger.Debugf("Last subscription closing; closing consumer group.")
			if err := cg.Close(); err != nil {
				k.logger.Errorf("failed to close consumer group: %v", err)
			}
		}
	}()
}

// reloadConsumerGroup reloads the consumer group with the new topics.
func (k *Kafka) reloadConsumerGroup() {
	if k.consumerCancel != nil {
		k.consumerCancel()
		k.consumerCancel = nil
		k.consumerWG.Wait()
	}

	if len(k.subscribeTopics) == 0 || k.closed.Load() {
		return
	}

	topics := k.subscribeTopics.TopicList()

	k.logger.Debugf("Subscribed and listening to topics: %s", topics)

	consumer := &consumer{k: k}

	ctx, cancel := context.WithCancel(context.Background())
	k.consumerCancel = cancel

	k.consumerWG.Add(1)
	go func() {
		defer k.consumerWG.Done()
		k.consume(ctx, topics, consumer)
		k.logger.Debugf("Closing ConsumerGroup for topics: %v", topics)
	}()
}

func (k *Kafka) consume(ctx context.Context, topics []string, consumer *consumer) {
	for {
		clients, err := k.latestClients()
		switch {
		case err != nil || clients == nil:
			// latestClients can only fail while first creating the clients
			// (e.g. brokers unreachable); its cached path is infallible.
			// Producer recreation deliberately lives on the publish path
			// (transactionalProducer), not here, so a producer-side problem
			// never gates consumption. Retry below instead of returning.
			k.logger.Errorf("failed to get latest Kafka clients: %v. Retrying...", err)
		case clients.consumerGroup == nil:
			k.logger.Errorf("component is closed")
			return
		default:
			err = clients.consumerGroup.Consume(ctx, topics, consumer)
			if errors.Is(err, context.Canceled) {
				return
			}
			if err != nil {
				k.logger.Errorf("Error consuming %v. Retrying...: %v", topics, err)
			}
		}

		select {
		case <-k.closeCh:
			return
		case <-ctx.Done():
			return
		case <-time.After(k.consumeRetryInterval):
		}
	}
}

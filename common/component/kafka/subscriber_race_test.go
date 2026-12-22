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

package kafka

import (
	"context"
	"strconv"
	"testing"

	"github.com/IBM/sarama"
	"github.com/stretchr/testify/require"

	"github.com/dapr/components-contrib/common/component/kafka/mocks"
	"github.com/dapr/kit/logger"
)

// The consumer looks up the handler of a topic for every claim and every
// message. A subscription to another topic can start or stop at that time. Go
// stops the process when it detects a map read during a map write.
func TestSubscribeDuringHandlerLookup(t *testing.T) {
	const topic = "busy"

	looking := make(chan struct{}, 1)
	var k *Kafka
	cg := mocks.NewConsumerGroup().WithConsumeFn(func(ctx context.Context, _ []string, _ sarama.ConsumerGroupHandler) error {
		// Do what ConsumeClaim does until the session ends.
		for ctx.Err() == nil {
			k.checkBulkSubscribe(topic)
			if _, err := k.GetTopicHandlerConfig(topic); err != nil {
				t.Errorf("handler lookup of topic %s: %v", topic, err)
				return err
			}
			select {
			case looking <- struct{}{}:
			default:
			}
		}
		return nil
	})
	k = NewKafka(logger.NewLogger("test"))
	k.mockConsumerGroup = cg

	handlerConfig := SubscriptionHandlerConfig{
		Handler: func(context.Context, *NewEvent) error { return nil },
	}
	busyCtx, stopBusy := context.WithCancel(t.Context())
	defer stopBusy()
	k.Subscribe(busyCtx, handlerConfig, topic)

	for i := range 50 {
		<-looking
		ctx, cancel := context.WithCancel(t.Context())
		k.Subscribe(ctx, handlerConfig, "other-"+strconv.Itoa(i))
		<-looking
		cancel()
	}

	require.NoError(t, k.Close())
}

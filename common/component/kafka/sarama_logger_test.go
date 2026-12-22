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
	"testing"

	"github.com/IBM/sarama"
	saramamocks "github.com/IBM/sarama/mocks"
	"github.com/stretchr/testify/require"

	"github.com/dapr/components-contrib/common/component/kafka/mocks"
	"github.com/dapr/kit/logger"
)

// Sarama reads sarama.Logger without a lock in the goroutines of every client.
// Init of a second component must not write it while the first one runs.
func TestInitDoesNotReplaceSaramaLogger(t *testing.T) {
	initKafka := func(l logger.Logger) {
		k := NewKafka(l)
		k.mockProducer = saramamocks.NewSyncProducer(t, saramamocks.NewTestConfig())
		k.mockConsumerGroup = mocks.NewConsumerGroup()
		t.Cleanup(func() { _ = k.Close() })
		require.NoError(t, k.Init(t.Context(), map[string]string{
			"brokers":       "localhost:9092",
			"authType":      "none",
			"consumerGroup": "g1",
		}))
	}

	before := sarama.Logger

	// Do what a client of another component does in the background.
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			default:
				sarama.Logger.Println("log of another component")
			}
		}
	}()

	initKafka(logger.NewLogger("kafka_first"))
	last := logger.NewLogger("kafka_last")
	initKafka(last)
	close(stop)
	<-stopped

	require.Same(t, before, sarama.Logger)
	require.Equal(t, last, saramaLogger.target.Load().daprLogger)
}

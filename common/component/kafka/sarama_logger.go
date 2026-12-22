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
	"sync/atomic"

	"github.com/IBM/sarama"

	"github.com/dapr/kit/logger"
)

// saramaLogger sends the Sarama logs to the logger of the Kafka component that
// was initialized last.
//
// sarama.Logger is one variable for the whole process, and Sarama reads it
// without a lock in the goroutines of every client. Do not write it after the
// first client starts. Change the target of saramaLogger instead.
var saramaLogger processLogger

func init() {
	sarama.Logger = &saramaLogger
}

type processLogger struct {
	target atomic.Pointer[SaramaLogBridge]
}

func (p *processLogger) set(l logger.Logger) {
	p.target.Store(&SaramaLogBridge{daprLogger: l})
}

func (p *processLogger) Print(v ...interface{}) {
	if b := p.target.Load(); b != nil {
		b.Print(v...)
	}
}

func (p *processLogger) Printf(format string, v ...interface{}) {
	if b := p.target.Load(); b != nil {
		b.Printf(format, v...)
	}
}

func (p *processLogger) Println(v ...interface{}) {
	if b := p.target.Load(); b != nil {
		b.Println(v...)
	}
}

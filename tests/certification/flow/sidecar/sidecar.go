/*
Copyright 2021 The Dapr Authors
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

package sidecar

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync/atomic"
	"time"

	"github.com/cenkalti/backoff"
	"google.golang.org/grpc"
	grpcbackoff "google.golang.org/grpc/backoff"

	"github.com/dapr/dapr/pkg/runtime"
	"github.com/dapr/dapr/pkg/runtime/registry"
	"github.com/dapr/kit/logger"

	"github.com/dapr/components-contrib/tests/certification/embedded"
	"github.com/dapr/components-contrib/tests/certification/flow"

	rtembedded "github.com/dapr/components-contrib/tests/certification/embedded"
	// Go SDK
	dapr "github.com/dapr/go-sdk/client"
)

// connectTimeout is the time that a sidecar has to open its gRPC API port. The
// port opens after all the components are initialized.
const connectTimeout = time.Minute

type (
	Client struct {
		dapr.Client
		registry.ComponentRegistry
		rt     *runtime.DaprRuntime
		errCh  chan error
		closed atomic.Bool
	}

	Sidecar struct {
		appID                    string
		options                  []embedded.Option
		gracefulShutdownDuration time.Duration
	}

	ClientCallback func(client *Client)

	options struct {
		clientCallback ClientCallback
	}

	Option func(o *options)
)

func WithClientCallback(callback ClientCallback) Option {
	return func(o *options) {
		o.clientCallback = callback
	}
}

func GetClient(ctx flow.Context, sidecarName string) *Client {
	var client *Client
	ctx.MustGet(sidecarName, &client)
	return client
}

func Run(appID string, options ...embedded.Option) (string, flow.Runnable, flow.Runnable) {
	return New(appID, options...).ToStep()
}

func New(appID string, options ...embedded.Option) Sidecar {
	return Sidecar{
		appID:   appID,
		options: options,
	}
}

func (s Sidecar) AppID() string {
	return s.appID
}

func (s Sidecar) ToStep() (string, flow.Runnable, flow.Runnable) {
	return s.appID, s.Start, s.Stop
}

func Start(appID string, options ...embedded.Option) flow.Runnable {
	return Sidecar{appID, options, 0}.Start
}

func (s Sidecar) Start(ctx flow.Context) error {
	logContrib := logger.NewLogger("dapr.contrib")

	var options options
	opts := append(rtembedded.CommonComponents(logContrib), s.options...)

	var client Client
	opts = append(opts, func(cfg *runtime.Config) {
		cfg.Registry = cfg.Registry.WithComponentsCallback(func(reg registry.ComponentRegistry) error {
			client.ComponentRegistry = reg
			return nil
		})
	})

	rt, rtConf, err := rtembedded.NewRuntime(ctx, s.appID, opts...)
	if err != nil {
		return err
	}
	s.gracefulShutdownDuration = time.Duration(rtConf.DaprGracefulShutdownSeconds) * time.Second

	client.rt = rt
	client.errCh = make(chan error, 1)

	// stopped is closed when the runtime returns. Read runErr only after that.
	stopped := make(chan struct{})
	var runErr error
	go func() {
		runErr = rt.Run(ctx)
		client.errCh <- runErr
		close(stopped)
	}()

	ctx.Cleanup(func() {
		s.Stop(ctx)
	})

	daprClient, err := connect(ctx, rtConf.DaprAPIGRPCPort, stopped)
	if err != nil {
		select {
		case <-stopped:
			return stoppedError(runErr)
		default:
			return err
		}
	}

	client.Client = daprClient

	ctx.Set(s.appID, &client)

	if options.clientCallback != nil {
		options.clientCallback(&client)
	}

	// Wait for the sidecar to be healthy
	var bo backoff.BackOff = backoff.NewConstantBackOff(100 * time.Millisecond)
	bo = backoff.WithMaxRetries(bo, 200) // 20 seconds
	bo = backoff.WithContext(bo, ctx)
	retryErr := backoff.Retry(func() error {
		select {
		case <-stopped:
			return backoff.Permanent(stoppedError(runErr))
		default:
		}
		if !rtConf.Healthz.IsReady() {
			return fmt.Errorf("sidecar is not ready")
		}
		return nil
	}, bo)

	if retryErr != nil {
		return retryErr
	}

	return nil
}

func stoppedError(err error) error {
	if err == nil {
		return errors.New("sidecar stopped before it was ready")
	}
	return fmt.Errorf("sidecar stopped before it was ready: %w", err)
}

// connect returns a client when the gRPC API port of the sidecar is open. It
// stops early when the stopped channel is closed.
func connect(ctx context.Context, port string, stopped <-chan struct{}) (dapr.Client, error) {
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	go func() {
		select {
		case <-stopped:
			cancel()
		case <-ctx.Done():
		}
	}()

	// By default, gRPC waits 1 second after the first failed attempt, and then
	// longer each time. The Go SDK stops after 5 seconds in total. A port that
	// opens after 3 seconds can then be too late.
	params := grpc.WithConnectParams(grpc.ConnectParams{
		Backoff: grpcbackoff.Config{
			BaseDelay:  100 * time.Millisecond,
			Multiplier: 1.5,
			Jitter:     0.2,
			MaxDelay:   500 * time.Millisecond,
		},
		MinConnectTimeout: 5 * time.Second,
	})

	for {
		client, err := dapr.NewClientWithAddressContext(ctx, net.JoinHostPort("127.0.0.1", port), params)
		if err == nil {
			return client, nil
		}
		if ctx.Err() != nil || !errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
	}
}

func Stop(appID string) flow.Runnable {
	return Sidecar{appID: appID}.Stop
}

func (s Sidecar) Stop(ctx flow.Context) error {
	var client *Client
	if ctx.Get(s.appID, &client) {
		client.rt.ShutdownWithWait()
		if client.closed.CompareAndSwap(false, true) {
			if err := <-client.errCh; err != nil {
				logger.NewLogger("dapr.contrib").Errorf("error on shutdown: %s", err)
				return err
			}
		}
		return nil
	}

	return nil
}

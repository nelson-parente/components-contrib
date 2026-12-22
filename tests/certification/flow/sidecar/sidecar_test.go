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

package sidecar

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dapr/components-contrib/state"
	inmemory "github.com/dapr/components-contrib/state/in-memory"
	"github.com/dapr/components-contrib/tests/certification/embedded"
	"github.com/dapr/components-contrib/tests/certification/flow"
	state_loader "github.com/dapr/dapr/pkg/components/state"
	dapr_testing "github.com/dapr/dapr/pkg/testing"
	"github.com/dapr/kit/logger"
)

const slowStore = `apiVersion: dapr.io/v1alpha1
kind: Component
metadata:
  name: store
spec:
  type: state.slow
  version: v1
  initTimeout: 30s
  metadata: []
`

const config = `apiVersion: dapr.io/v1alpha1
kind: Configuration
metadata:
  name: config
spec: {}
`

type fakeStore struct {
	state.Store
	init func() error
}

func (s *fakeStore) Init(ctx context.Context, md state.Metadata) error {
	if err := s.init(); err != nil {
		return err
	}
	return s.Store.Init(ctx, md)
}

// start starts a sidecar with one state store, which runs init when it is initialized.
func start(t *testing.T, init func() error, beforeStart func(httpPort int)) (error, time.Duration) {
	t.Helper()

	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "store.yaml"), []byte(slowStore), 0o600))
	// The embedded runtime reads config.yaml from the working directory.
	t.Chdir(t.TempDir())
	require.NoError(t, os.WriteFile("config.yaml", []byte(config), 0o600))
	ports, err := dapr_testing.GetFreePorts(2)
	require.NoError(t, err)

	reg := state_loader.NewRegistry()
	reg.Logger = logger.NewLogger("test")
	reg.RegisterComponent(func(l logger.Logger) state.Store {
		return &fakeStore{Store: inmemory.NewInMemoryStateStore(l), init: init}
	}, "slow")

	if beforeStart != nil {
		beforeStart(ports[1])
	}

	var elapsed time.Duration
	flow.New(t, "sidecar").
		Step("start", func(ctx flow.Context) error {
			begin := time.Now()
			err = Start("test-sidecar",
				embedded.WithoutApp(),
				embedded.WithResourcesPath(dir),
				embedded.WithProfilingEnabled(false),
				embedded.WithDaprGRPCPort(strconv.Itoa(ports[0])),
				embedded.WithDaprHTTPPort(strconv.Itoa(ports[1])),
				embedded.WithStates(reg),
			)(ctx)
			elapsed = time.Since(begin)
			return nil
		}).
		Run()
	return err, elapsed
}

func TestStart(t *testing.T) {
	t.Run("fast component", func(t *testing.T) {
		err, _ := start(t, func() error { return nil }, nil)
		require.NoError(t, err)
	})

	t.Run("component that needs 3 seconds", func(t *testing.T) {
		err, elapsed := start(t, func() error { time.Sleep(3 * time.Second); return nil }, nil)
		require.NoError(t, err)
		assert.Less(t, elapsed, 5*time.Second)
	})

	t.Run("component that needs more than the connect timeout of the Go SDK", func(t *testing.T) {
		err, _ := start(t, func() error { time.Sleep(7 * time.Second); return nil }, nil)
		require.NoError(t, err)
	})

	t.Run("component that fails", func(t *testing.T) {
		err, elapsed := start(t, func() error { return errors.New("no such database") }, nil)
		require.ErrorContains(t, err, "no such database")
		assert.Less(t, elapsed, 5*time.Second)
	})

	t.Run("API port in use", func(t *testing.T) {
		err, elapsed := start(t, func() error { return nil }, func(httpPort int) {
			l, lerr := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(httpPort))
			require.NoError(t, lerr)
			t.Cleanup(func() { l.Close() })
		})
		require.ErrorContains(t, err, "could not listen on any endpoint")
		assert.Less(t, elapsed, 20*time.Second)
	})
}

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

package embedded

import (
	"errors"
	"math/rand/v2"
	"net"
	"strconv"
)

// The ports that this package picks for a sidecar are in this range. It is
// below the range from which the kernel gives out free ports (32768 and up on
// Linux, 49152 and up on macOS), and no Docker Compose file of the
// certification tests publishes a port in it.
const (
	reservedPortMin = 10000
	reservedPortMax = 14999
)

// reservedPorts returns free ports for the metrics server and the internal
// gRPC server of a sidecar.
//
// Do not ask the kernel for these ports. The tests ask the kernel for the
// ports of the APIs and of the app, and release them before the sidecar
// listens on them. The kernel can then give out the same port again, and the
// sidecar waits for a port that it holds itself.
func reservedPorts() (metrics int, internalGRPC int, err error) {
	var ports []int
	for range 1000 {
		port := reservedPortMin + rand.IntN(reservedPortMax-reservedPortMin+1) //nolint:gosec
		l, lerr := net.Listen("tcp", ":"+strconv.Itoa(port))
		if lerr != nil {
			continue
		}
		// Keep the port until the function returns, so that the ports are different.
		defer l.Close()

		ports = append(ports, port)
		if len(ports) == 2 {
			return ports[0], ports[1], nil
		}
	}
	return 0, 0, errors.New("could not find free ports for the sidecar")
}

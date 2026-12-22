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

package conversation

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWithChatRequestEdit(t *testing.T) {
	edit := func(body map[string]json.RawMessage) {
		delete(body, "temperature")
		body["added"] = json.RawMessage(`"yes"`)
	}

	tests := []struct {
		name     string
		path     string
		body     string
		wantBody string
	}{
		{name: "chat completion", path: "/v1/chat/completions", body: `{"model":"m","temperature":0,"seed":12345678901234567}`, wantBody: `{"added":"yes","model":"m","seed":12345678901234567}`},
		{name: "azure path with a query", path: "/openai/deployments/m/chat/completions?api-version=1", body: `{"model":"m"}`, wantBody: `{"added":"yes","model":"m"}`},
		{name: "other path", path: "/v1/embeddings", body: `{"temperature":0}`, wantBody: `{"temperature":0}`},
		{name: "not a JSON object", path: "/v1/chat/completions", body: `[1, 2]`, wantBody: `[1, 2]`},
		{name: "JSON null", path: "/v1/chat/completions", body: `null`, wantBody: `null`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var bodies []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, err := io.ReadAll(r.Body)
				assert.NoError(t, err)
				assert.Equal(t, int64(len(raw)), r.ContentLength)
				bodies = append(bodies, string(raw))
				if len(bodies) == 1 {
					// A 307 redirect sends the same body again.
					http.Redirect(w, r, tt.path, http.StatusTemporaryRedirect)
				}
			}))
			defer srv.Close()

			original := &http.Client{}
			client := WithChatRequestEdit(original, edit)
			resp, err := client.Post(srv.URL+tt.path, "application/json", strings.NewReader(tt.body))
			require.NoError(t, err)
			require.NoError(t, resp.Body.Close())

			assert.Equal(t, []string{tt.wantBody, tt.wantBody}, bodies)
			assert.Nil(t, original.Transport, "the client passed in must not change")
		})
	}
}

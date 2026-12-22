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

package deepseek

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tmc/langchaingo/llms"

	"github.com/dapr/components-contrib/conversation"
	"github.com/dapr/components-contrib/metadata"
	"github.com/dapr/kit/logger"
)

// TestThinkingOnTheWire verifies the default model runs in non-thinking mode,
// as the deepseek-chat default before it did, and that a model set in the
// metadata keeps the mode DeepSeek gives it.
func TestThinkingOnTheWire(t *testing.T) {
	tests := []struct {
		name         string
		model        string
		wantModel    string
		wantThinking any
	}{
		{name: "default model", wantModel: defaultModel, wantThinking: map[string]any{"type": "disabled"}},
		{name: "model set in the metadata", model: "deepseek-flash", wantModel: "deepseek-flash", wantThinking: nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var body map[string]any
			var header http.Header
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				header = r.Header
				raw, err := io.ReadAll(r.Body)
				assert.NoError(t, err)
				assert.NoError(t, json.Unmarshal(raw, &body))
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":"1","object":"chat.completion","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
			}))
			defer server.Close()

			props := map[string]string{"key": "test-key", "endpoint": server.URL, "maxTokens": "50", "headers": `{"X-Tenant-ID":"tenant-a"}`}
			if tt.model != "" {
				props["model"] = tt.model
			}
			d := NewDeepseek(logger.NewLogger("test")).(*Deepseek)
			require.NoError(t, d.Init(t.Context(), conversation.Metadata{Base: metadata.Base{Properties: props}}))

			_, err := d.Converse(t.Context(), &conversation.Request{
				Message: &[]llms.MessageContent{llms.TextParts(llms.ChatMessageTypeHuman, "hi")},
			})
			require.NoError(t, err)

			assert.Equal(t, tt.wantModel, body["model"])
			assert.Equal(t, tt.wantThinking, body["thinking"])
			assert.InDelta(t, 50, body["max_tokens"], 0)
			assert.Equal(t, "tenant-a", header.Get("X-Tenant-ID"))
			assert.Equal(t, "Bearer test-key", header.Get("Authorization"))
		})
	}
}

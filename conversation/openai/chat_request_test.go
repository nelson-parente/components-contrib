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

package openai

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tmc/langchaingo/llms"

	"github.com/dapr/components-contrib/conversation"
	"github.com/dapr/kit/ptr"
)

const chatReply = `{"id":"1","object":"chat.completion","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`

// TestChatRequestOnTheWire verifies the Chat Completions body carries nothing
// the configured model rejects. gpt-6-luna reasons by default, and then accepts
// neither a temperature other than 1 nor function tools.
func TestChatRequestOnTheWire(t *testing.T) {
	tests := []struct {
		name            string
		model           string
		request         conversation.Request
		wantModel       string
		wantTemperature any
		wantEffort      any
	}{
		{name: "default model, plain request", wantModel: conversation.DefaultOpenAIModel},
		{name: "default model, temperature is not sent", request: conversation.Request{Temperature: 0.5}, wantModel: conversation.DefaultOpenAIModel},
		{name: "default model, tools turn reasoning off", request: conversation.Request{Tools: weatherTools()}, wantModel: conversation.DefaultOpenAIModel, wantEffort: "none"},
		{name: "default model, empty tools", request: conversation.Request{Tools: &[]llms.Tool{}}, wantModel: conversation.DefaultOpenAIModel},
		{name: "default model, effort without tools", request: conversation.Request{ReasoningEffort: ptr.Of("low")}, wantModel: conversation.DefaultOpenAIModel, wantEffort: "low"},
		{name: "default model, requested effort is kept with tools", request: conversation.Request{Tools: weatherTools(), ReasoningEffort: ptr.Of("high")}, wantModel: conversation.DefaultOpenAIModel, wantEffort: "high"},
		{name: "gpt-6-luna set in the metadata", model: "gpt-6-luna", request: conversation.Request{Tools: weatherTools()}, wantModel: "gpt-6-luna", wantEffort: "none"},
		{name: "other models are left as they are", model: "gpt-4o", request: conversation.Request{Tools: weatherTools(), Temperature: 0.5}, wantModel: "gpt-4o", wantTemperature: 0.5},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("OPENAI_MODEL", "")
			fake, url := newFakeOpenAI(t, http.StatusOK, chatReply)
			props := map[string]string{"key": "test-key", "endpoint": url, "maxTokens": "50"}
			if tt.model != "" {
				props["model"] = tt.model
			}
			o := initOpenAI(t, props)

			tt.request.Message = &[]llms.MessageContent{llms.TextParts(llms.ChatMessageTypeHuman, "hi")}
			_, err := o.Converse(t.Context(), &tt.request)
			require.NoError(t, err)

			assert.Equal(t, "/chat/completions", fake.path)
			assert.Equal(t, tt.wantModel, fake.body["model"])
			assert.Equal(t, tt.wantTemperature, fake.body["temperature"])
			assert.Equal(t, tt.wantEffort, fake.body["reasoning_effort"])
			assert.InDelta(t, 50, fake.body["max_completion_tokens"], 0)
			assert.Len(t, fake.body["messages"], 1)
			if tt.request.Tools != nil && len(*tt.request.Tools) > 0 {
				assert.Len(t, fake.body["tools"], 1)
			}
		})
	}
}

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
	"encoding/json"
	"strings"
)

// isGPT6Luna reports whether model is gpt-6-luna or a dated snapshot of it.
func isGPT6Luna(model string) bool {
	return model == "gpt-6-luna" || strings.HasPrefix(model, "gpt-6-luna-")
}

// editGPT6LunaRequest makes a Chat Completions request acceptable to gpt-6-luna,
// which reasons unless told not to, and while reasoning rejects function tools
// and any temperature other than 1.
//
// langchaingo always sends a temperature, 0 when the request sets none, except
// to the reasoning models it knows, such as gpt-5. It is removed here too.
//
// langchaingo cannot send the reasoning effort none, so it is added here when
// the request has tools. An effort set by the request is kept, and OpenAI
// rejects it together with tools: that combination needs useResponsesAPI.
func editGPT6LunaRequest(body map[string]json.RawMessage) {
	delete(body, "temperature")

	var tools []json.RawMessage
	if err := json.Unmarshal(body["tools"], &tools); err != nil || len(tools) == 0 {
		return
	}
	if _, ok := body["reasoning_effort"]; !ok {
		body["reasoning_effort"] = json.RawMessage(`"none"`)
	}
}

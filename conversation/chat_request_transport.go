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
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

// WithChatRequestEdit returns a copy of client that passes the JSON body of
// every chat completion request through edit before it is sent. It is for
// request fields langchaingo's OpenAI client always sends or has no option for.
// A body that is not a JSON object is sent unchanged.
func WithChatRequestEdit(client *http.Client, edit func(body map[string]json.RawMessage)) *http.Client {
	base := client.Transport
	if base == nil {
		base = http.DefaultTransport
	}

	c := *client
	c.Transport = &chatRequestTransport{base: base, edit: edit}
	return &c
}

type chatRequestTransport struct {
	base http.RoundTripper
	edit func(body map[string]json.RawMessage)
}

func (t *chatRequestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodPost || req.Body == nil || !strings.HasSuffix(req.URL.Path, "/chat/completions") {
		return t.base.RoundTrip(req)
	}

	raw, err := io.ReadAll(req.Body)
	_ = req.Body.Close()
	if err != nil {
		return nil, err
	}

	var body map[string]json.RawMessage
	if json.Unmarshal(raw, &body) == nil && body != nil {
		t.edit(body)
		if raw, err = json.Marshal(body); err != nil {
			return nil, err
		}
	}

	req = req.Clone(req.Context())
	req.Body = io.NopCloser(bytes.NewReader(raw))
	req.GetBody = func() (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(raw)), nil
	}
	req.ContentLength = int64(len(raw))
	req.Header.Del("Content-Length")
	return t.base.RoundTrip(req)
}

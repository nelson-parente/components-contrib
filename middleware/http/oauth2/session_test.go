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

package oauth2

import (
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dapr/components-contrib/middleware"
	"github.com/dapr/kit/logger"
)

func newTestApp(t *testing.T, props map[string]string) *httptest.Server {
	t.Helper()
	md := middleware.Metadata{}
	md.Properties = map[string]string{
		"clientID":       "testId",
		"clientSecret":   "testSecret",
		"authURL":        "https://idp.invalid/authorize",
		"tokenURL":       "https://idp.invalid/token",
		"redirectUrl":    "https://app.invalid/callback",
		"authHeaderName": "X-Auth",
	}
	for k, v := range props {
		md.Properties[k] = v
	}
	handler, err := NewOAuth2Middleware(logger.NewLogger("oauth2.test")).GetHandler(t.Context(), md)
	require.NoError(t, err)
	srv := httptest.NewServer(handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(r.Header.Get("X-Auth")))
	})))
	t.Cleanup(srv.Close)
	return srv
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// Browsers send several requests with the same session cookie at the same time.
func TestConcurrentRequestsInOneSession(t *testing.T) {
	handler := newTestApp(t, map[string]string{"forceHTTPS": "true"}).Config.Handler

	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			for i := range 2000 {
				target := "http://dapr.io/page"
				if i%2 == 1 {
					target += "?state=unknown"
				}
				r := httptest.NewRequest(http.MethodGet, target, nil)
				r.Header.Set("Cookie", sessionCookieName+"=one-session")
				handler.ServeHTTP(httptest.NewRecorder(), r)
			}
		})
	}
	wg.Wait()
}

func TestConcurrentNewSessionsAreDistinct(t *testing.T) {
	store := newSessionStore(time.Hour)
	var (
		wg  sync.WaitGroup
		mu  sync.Mutex
		ids = make(map[string]struct{})
	)
	for range 16 {
		wg.Go(func() {
			for range 500 {
				w := httptest.NewRecorder()
				store.start(w, httptest.NewRequest(http.MethodGet, "http://dapr.io", nil))
				id := w.Result().Cookies()[0].Value
				mu.Lock()
				ids[id] = struct{}{}
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	require.Len(t, ids, 16*500)
	require.Len(t, store.sessions, 16*500)
}

// Several clients log in one after the other. The cookie jar follows the cookie
// rules of a browser, so it drops a cookie that is already expired.
func TestLogin(t *testing.T) {
	idp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "token-" + r.FormValue("code"), "token_type": "Bearer"})
	}))
	t.Cleanup(idp.Close)
	srv := newTestApp(t, map[string]string{"tokenURL": idp.URL})

	for i := range 10 {
		user := "user" + strconv.Itoa(i)
		jar, err := cookiejar.New(nil)
		require.NoError(t, err)
		client := &http.Client{Jar: jar, CheckRedirect: noRedirect}
		get := func(target string) (status int, location string) {
			req, rerr := http.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
			require.NoError(t, rerr)
			res, rerr := client.Do(req)
			require.NoError(t, rerr)
			require.NoError(t, res.Body.Close())
			return res.StatusCode, res.Header.Get("Location")
		}

		status, location := get(srv.URL + "/page?q=1")
		require.Equal(t, http.StatusFound, status)
		authURL, err := url.Parse(location)
		require.NoError(t, err)

		status, location = get(srv.URL + "/callback?code=" + user + "&state=" + authURL.Query().Get("state"))
		require.Equal(t, http.StatusFound, status, "user %s", user)
		require.Equal(t, "/page?q=1", location)

		status, _ = get(srv.URL + "/page?q=1")
		require.Equal(t, http.StatusOK, status, "user %s", user)
	}
}

func TestSessionExpires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := newSessionStore(time.Hour)
		store.get("id").setAuthHeader("X-Auth", "Bearer abcd")

		time.Sleep(59 * time.Minute)
		require.Equal(t, "Bearer abcd", store.get("id").authHeader("X-Auth"))

		time.Sleep(2 * time.Minute)
		synctest.Wait()
		require.Empty(t, store.sessions)

		// Let the timer of the store finish before the test ends.
		time.Sleep(time.Hour)
	})
}

func TestSessionCookieDomain(t *testing.T) {
	tests := map[string]string{
		"localhost":              "",
		"localhost:3500":         "",
		"127.0.0.1":              "",
		"10.1.2.3:3500":          "",
		"[::1]:3500":             "",
		"example.com":            "example.com",
		"app.example.com:443":    "example.com",
		"a.b.c.example.com:3500": "example.com",
	}
	for host, want := range tests {
		t.Run(host, func(t *testing.T) {
			require.Equal(t, want, sessionCookieDomain(host))
		})
	}
}

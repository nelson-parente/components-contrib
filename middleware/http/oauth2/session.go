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
	"crypto/rand"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	sessionCookieName = "gosessionsid"
	sessionLifetime   = 2 * time.Hour
)

// sessions is the session store of all OAuth2 middlewares in the process.
var sessions = newSessionStore(sessionLifetime)

// session holds the login state of one client. Requests with the same session
// cookie use it at the same time.
type session struct {
	mu          sync.Mutex
	state       string
	redirectURL *url.URL
	authHeaders map[string]string
}

// startLogin saves the data that finishes the login after the redirect.
func (s *session) startLogin(state string, redirectURL *url.URL) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state = state
	s.redirectURL = redirectURL
}

// login returns the data of startLogin. The URL is a copy, and is nil when no
// login has started.
func (s *session) login() (state string, redirectURL *url.URL) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.redirectURL == nil {
		return s.state, nil
	}
	u := *s.redirectURL
	return s.state, &u
}

func (s *session) authHeader(name string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.authHeaders[name]
}

func (s *session) setAuthHeader(name, value string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.authHeaders == nil {
		s.authHeaders = make(map[string]string, 1)
	}
	s.authHeaders[name] = value
}

type sessionStore struct {
	lifetime time.Duration
	mu       sync.Mutex
	sessions map[string]*session
}

func newSessionStore(lifetime time.Duration) *sessionStore {
	return &sessionStore{
		lifetime: lifetime,
		sessions: make(map[string]*session),
	}
}

// start returns the session of the request. If the request has no session
// cookie, start adds one to the response.
func (s *sessionStore) start(w http.ResponseWriter, r *http.Request) *session {
	if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" {
		return s.get(c.Value)
	}

	id := rand.Text()
	//nolint:gosec // No Secure attribute: the app can use plain HTTP.
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    id,
		Path:     "/",
		Domain:   sessionCookieDomain(r.Host),
		Expires:  time.Now().Add(s.lifetime),
		HttpOnly: true,
	})
	return s.get(id)
}

// get returns the session with this ID, and creates it if it does not exist.
func (s *sessionStore) get(id string) *session {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[id]
	if !ok {
		sess = &session{}
		s.sessions[id] = sess
		time.AfterFunc(s.lifetime, func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			delete(s.sessions, id)
		})
	}
	return sess
}

// sessionCookieDomain returns the parent domain of a subdomain, so that the
// sibling subdomains share the session. It returns an empty string when the
// host cannot have a cookie domain, for example an IP address.
func sessionCookieDomain(host string) string {
	if i := strings.IndexByte(host, ':'); i > 0 {
		host = host[:i]
	}
	labels := strings.Split(host, ".")
	if len(labels) < 2 {
		return ""
	}
	if len(labels) >= 4 {
		if _, err := strconv.Atoi(labels[len(labels)-1]); err == nil {
			return ""
		}
	}
	return strings.Join(labels[len(labels)-2:], ".")
}

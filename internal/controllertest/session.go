// Package controllertest boots a disposable UniFi Network controller in simulation
// mode and provides a raw HTTP session against it. The session deliberately
// returns undecoded JSON: its consumers are probes looking for fields the
// SDK's generated structs do NOT know about yet.
package controllertest

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/cookiejar"
	"sync"
	"time"
)

// ErrNotJSON is returned by GetJSON when the response body cannot be
// decoded as JSON at all (e.g. the controller's boot-time HTML
// placeholder page). It is distinct from a legal JSON `null` body, which
// GetJSON reports as (nil, status, nil) — callers that need to tell the
// two apart should check errors.Is(err, ErrNotJSON).
var ErrNotJSON = errors.New("response body is not JSON")

// Session is a cookie-authenticated raw client for a UniFi controller
// (self-signed TLS accepted). It speaks both auth dialects: the classic
// controller's /api/login, and UniFi OS's SSO, which additionally requires a
// CSRF header on every write.
type Session struct {
	baseURL string
	// rootURL is the console root for a UniFi OS target, where the SSO login
	// endpoint lives. baseURL there points into the /proxy/network prefix, so
	// the two differ; for a classic controller rootURL is empty.
	rootURL string
	// csrf is the UniFi OS CSRF token minted at login. Empty for classic
	// sessions, which need no such header.
	csrf string
	// apiKey, when set, authenticates every request with the X-API-KEY header
	// a UniFi OS console mints, in place of a login. It needs no CSRF token
	// and is not rate-limited the way SSO login is.
	apiKey string
	client *http.Client

	// uosUsername and uosPassword are the credentials LoginUOS last
	// succeeded with, so a site created after login can be granted to the
	// session by logging in again; see RefreshUOS.
	uosUsername, uosPassword string

	// username and password are the classic credentials Login last
	// succeeded with, kept so a session the controller stops honouring can
	// log in again; see do. Empty for API-key and UniFi OS sessions.
	username, password string
	// relogin serialises re-logins, so tests sharing one session that all
	// see the expired cookie at once log in once rather than each in turn.
	relogin sync.Mutex
}

func NewSession(baseURL string) *Session {
	jar, _ := cookiejar.New(nil)
	return &Session{
		baseURL: baseURL,
		client: &http.Client{
			Jar:     jar,
			Timeout: 30 * time.Second,
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // local throwaway controller
			},
		},
	}
}

// LoginUOS authenticates against UniFi OS SSO. It keeps the TOKEN cookie in
// the jar and the CSRF token the console returns, which every subsequent write
// must echo back — without it UniFi OS answers 403 Forbidden.
//
// Call this ONCE per session. UniFi OS rate-limits the login endpoint (HTTP
// 429 "You've reached the login attempt limit") after a handful of attempts,
// counting successful ones, and the block then applies for minutes. A test
// that re-authenticates per request locks itself out and the failure surfaces
// as unrelated 401s on later calls.
func (s *Session) LoginUOS(ctx context.Context, username, password string) error {
	creds, err := json.Marshal(map[string]string{"username": username, "password": password})
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.rootURL+"/api/auth/login", bytes.NewReader(creds))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		return err
	}

	if resp.StatusCode == http.StatusTooManyRequests {
		return fmt.Errorf("UniFi OS login rate-limited (HTTP 429): log in once per session")
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("UniFi OS login returned HTTP %s", resp.Status)
	}

	// The console returns the token under either spelling depending on
	// whether it minted a fresh one or refreshed the current one.
	csrf := resp.Header.Get("X-Csrf-Token")
	if csrf == "" {
		csrf = resp.Header.Get("X-Updated-Csrf-Token")
	}
	if csrf == "" {
		return errors.New("UniFi OS login returned no CSRF token")
	}
	s.csrf = csrf
	s.uosUsername, s.uosPassword = username, password
	return nil
}

// Refresh logs a session in again with the credentials it last logged in
// with: UniFi OS SSO or the classic /api/login. It reports false for an
// API-key session, which has nothing to refresh. Mind the console's login
// rate limit: this is for a session that has stopped working, never for
// routine use.
func (s *Session) Refresh(ctx context.Context) (bool, error) {
	switch {
	case s.apiKey != "":
		return false, nil
	case s.uosUsername != "":
		return true, s.LoginUOS(ctx, s.uosUsername, s.uosPassword)
	case s.username != "":
		return true, s.Login(ctx, s.username, s.password)
	}
	return false, nil
}

// Login authenticates against the classic /api/login endpoint; the session
// cookie is kept in the jar. HTTP 200 alone is not enough: while booting,
// the controller answers every path — including /api/login — with a 200
// HTML "Server status" placeholder page, so success additionally requires
// a JSON body whose meta.rc is "ok".
func (s *Session) Login(ctx context.Context, username, password string) error {
	creds, err := json.Marshal(map[string]string{"username": username, "password": password})
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.baseURL+"/api/login", bytes.NewReader(creds))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("login returned HTTP %s", resp.Status)
	}

	var body struct {
		Meta struct {
			RC string `json:"rc"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return fmt.Errorf("login returned a non-JSON body (controller may still be booting): %w", ErrNotJSON)
	}
	if body.Meta.RC != "ok" {
		return fmt.Errorf("login returned meta.rc %q", body.Meta.RC)
	}
	s.username, s.password = username, password
	return nil
}

// GetJSON fetches path and returns the decoded body, the HTTP status code,
// and any error. Non-2xx statuses are not errors: probes need to
// distinguish 404 (endpoint absent in this controller version) from
// failure. A body that fails to decode as JSON returns (nil, status,
// ErrNotJSON); a legal JSON `null` body returns (nil, status, nil) — the
// two are not the same thing, and callers that care (e.g. the drift probe)
// must use errors.Is to tell them apart.
func (s *Session) GetJSON(ctx context.Context, path string) (any, int, error) {
	return s.do(ctx, http.MethodGet, path, nil)
}

// PostJSON sends a JSON body; same return convention as GetJSON (non-2xx
// statuses are results, not errors — probes classify them).
func (s *Session) PostJSON(ctx context.Context, path string, body any) (any, int, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, 0, err
	}
	return s.do(ctx, http.MethodPost, path, payload)
}

// DeleteJSON deletes path; same return convention as GetJSON.
func (s *Session) DeleteJSON(ctx context.Context, path string) (any, int, error) {
	return s.do(ctx, http.MethodDelete, path, nil)
}

// PutJSON sends a JSON body via PUT; same return convention as GetJSON. The
// classic controller API updates site-wide settings objects (as opposed to
// rest/* collections, which use POST) at /api/s/{site}/set/setting/{key}.
func (s *Session) PutJSON(ctx context.Context, path string, body any) (any, int, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, 0, err
	}
	return s.do(ctx, http.MethodPut, path, payload)
}

// do sends one request. On a classic session, a 401 api.err.LoginRequired
// means the controller stopped honouring the cookie -- seen mid-suite on
// 10.6.109 with one session shared across a whole test binary -- so do logs
// in again with the same credentials and retries once. A second
// LoginRequired is returned as is.
func (s *Session) do(ctx context.Context, method, path string, payload []byte) (any, int, error) {
	decoded, status, err := s.send(ctx, method, path, payload)
	if status != http.StatusUnauthorized || s.username == "" || !loginRequired(decoded) {
		return decoded, status, err
	}
	if lerr := s.loginAgain(ctx); lerr != nil {
		return decoded, status, err
	}
	return s.send(ctx, method, path, payload)
}

// loginAgain logs the classic session in again, once for every caller that
// saw the cookie expire together.
func (s *Session) loginAgain(ctx context.Context) error {
	s.relogin.Lock()
	defer s.relogin.Unlock()
	// Another caller may have logged in while this one waited; a cheap
	// authenticated read says whether the cookie works again.
	if _, status, _ := s.send(ctx, http.MethodGet, "/api/self", nil); status == http.StatusOK {
		return nil
	}
	log.Printf("controllertest: %s stopped honouring the session (api.err.LoginRequired); logging in again", s.baseURL)
	if err := s.Login(ctx, s.username, s.password); err != nil {
		log.Printf("controllertest: logging in again to %s: %v", s.baseURL, err)
		return err
	}
	return nil
}

// loginRequired reports whether a decoded body is the classic controller's
// expired-session envelope.
func loginRequired(decoded any) bool {
	m, _ := decoded.(map[string]any)
	meta, _ := m["meta"].(map[string]any)
	msg, _ := meta["msg"].(string)
	return msg == "api.err.LoginRequired"
}

func (s *Session) send(ctx context.Context, method, path string, payload []byte) (any, int, error) {
	var reader io.Reader
	if payload != nil {
		reader = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.baseURL+path, reader)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if s.apiKey != "" {
		req.Header.Set("X-Api-Key", s.apiKey)
	}
	// UniFi OS rejects every write that does not echo the login's CSRF token.
	if s.csrf != "" {
		req.Header.Set("X-Csrf-Token", s.csrf)
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp.StatusCode, err
	}

	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return nil, resp.StatusCode, ErrNotJSON
	}
	return decoded, resp.StatusCode, nil
}

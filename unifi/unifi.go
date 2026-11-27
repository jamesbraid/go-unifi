package unifi

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/go-retryablehttp"
)

//go:generate go run ../cmd/fields/ -output-dir=../unifi/

const (
	loginPath    = "/api/login"
	loginPathNew = "/api/auth/login"
)

// errLoginNotEstablished is returned by login when the controller answers with a
// success status but no session was established (e.g. an empty body returned
// under a login rate-limit). It is retryable by loginWithRetry.
var errLoginNotEstablished = errors.New("login response did not establish a session")

// Login retry tuning. These are vars (not consts) so tests can shorten the
// backoff; production code never mutates them.
var (
	// loginRetryMax bounds how many times loginWithRetry will attempt a login
	// before giving up. UniFi rate-limits POST /api/auth/login, so a normal
	// Terraform workflow (several back-to-back operations) needs more than the
	// transport-level retry budget to ride out the limit.
	loginRetryMax = 8
	// loginRetryBackoff is the base wait between login attempts when the
	// controller sends no usable Retry-After hint. UniFi's login 429 carries
	// none, so the wait grows exponentially from this base (capped by
	// loginRetryBackoffCap) — with the defaults the total budget is ~90s, enough
	// to ride out a real login-throttle window (observed ~45s on a live UDM-Pro
	// after several back-to-back runs).
	loginRetryBackoff = 1 * time.Second
	// loginRetryBackoffCap caps each exponential-fallback wait.
	loginRetryBackoffCap = 30 * time.Second
	// loginRetryMaxWait caps an honored Retry-After so a pathological hint
	// (e.g. Retry-After: 3600) cannot stall the whole run.
	loginRetryMaxWait = 2 * time.Minute
)

// Config holds all configuration for creating a new ApiClient.
type Config struct {
	BaseURL        string
	APIKey         string
	Username       string
	Password       string
	AllowInsecure  bool
	CloudConnector bool
	HardwareID     string
	Logger         any
	TimeoutSeconds *int
	RetryMax       *int

	// IncludeRequestBodyInErrors appends the request body to the error
	// returned for a non-2xx response. It is off by default and should stay
	// off outside debugging.
	//
	// The body is redacted against the field names the controller marks
	// sensitive, but that list cannot cover a secret the controller never
	// declared, and the failure mode is silent: the value simply appears in
	// an error string, which callers put into logs, diagnostics and issue
	// reports. Defaulting to off makes leaking a deliberate choice by the
	// caller rather than the consequence of a name the redactor did not
	// anticipate.
	IncludeRequestBodyInErrors bool
}

// New creates a fully initialized ApiClient from the provided configuration.
// For cloud connector mode, set CloudConnector=true and optionally HardwareID.
// For direct connection, provide BaseURL and either APIKey or Username/Password.
func New(ctx context.Context, cfg *Config) (*ApiClient, error) {
	c := retryablehttp.NewClient()
	timeoutSeconds := 30
	if cfg.TimeoutSeconds != nil {
		timeoutSeconds = *cfg.TimeoutSeconds
	}
	c.HTTPClient.Timeout = time.Duration(timeoutSeconds) * time.Second

	// nil disables retryablehttp's default logger.
	c.Logger = cfg.Logger

	if cfg.RetryMax != nil {
		c.RetryMax = *cfg.RetryMax
	}

	// Login 429s are surfaced as RateLimitError (see doRequest) so loginWithRetry
	// can honor Retry-After with a login-specific budget. All other requests let
	// the transport retry 429 itself — retryablehttp's DefaultBackoff honors
	// Retry-After — because with API-key auth there is no login step, and a
	// single controller rate-limit hit would otherwise fail the whole run.
	c.CheckRetry = func(ctx context.Context, resp *http.Response, err error) (bool, error) {
		if resp != nil && resp.StatusCode == http.StatusTooManyRequests {
			if resp.Request != nil &&
				(strings.HasSuffix(resp.Request.URL.Path, loginPath) ||
					strings.HasSuffix(resp.Request.URL.Path, loginPathNew)) {
				return false, nil
			}
			return true, nil
		}
		// A POST the controller has seen must never be replayed. Measured on
		// 10.6.101: a create the controller rejects with a 500 can still
		// persist the document, so each transport-level replay of a failed
		// create can seed another copy. PUT stays retryable because on this
		// API it is a full-document replace — a replay rewrites the same
		// document — and GET/DELETE are idempotent by nature.
		if requestMethod(ctx, resp) == http.MethodPost {
			if resp != nil {
				return false, nil
			}
			// Transport error, no response. retryablehttp cannot say whether
			// the request body went out before the failure — a timeout or a
			// reset can arrive after the controller processed the create, and
			// replaying then is as unsafe as replaying a 500. The one error
			// that proves the request never left is a dial failure, so only
			// that case keeps the default retry behaviour.
			var opErr *net.OpError
			if errors.As(err, &opErr) && opErr.Op == "dial" {
				return retryablehttp.DefaultRetryPolicy(ctx, resp, err)
			}
			return false, nil
		}
		return retryablehttp.DefaultRetryPolicy(ctx, resp, err)
	}

	// When the retry budget is spent on controller rate limiting, hand the final
	// 429 back so doRequest surfaces a typed RateLimitError (with its Retry-After
	// hint) instead of retryablehttp's opaque "giving up" error.
	c.ErrorHandler = func(resp *http.Response, err error, numTries int) (*http.Response, error) {
		if resp != nil && resp.StatusCode == http.StatusTooManyRequests && err == nil {
			return resp, nil
		}
		if resp != nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
		}
		if err == nil {
			err = fmt.Errorf("giving up after %d attempt(s)", numTries)
		}
		return nil, err
	}

	if cfg.AllowInsecure {
		transport := &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
			DialContext: (&net.Dialer{
				Timeout:   10 * time.Second,
				KeepAlive: time.Duration(timeoutSeconds) * time.Second,
			}).DialContext,
		}
		c.HTTPClient.Transport = transport
	}

	jar, _ := cookiejar.New(nil)
	c.HTTPClient.Jar = jar

	client := &ApiClient{
		c:                          c,
		apiKey:                     cfg.APIKey,
		username:                   cfg.Username,
		password:                   cfg.Password,
		includeRequestBodyInErrors: cfg.IncludeRequestBodyInErrors,
	}

	if cfg.CloudConnector {
		var err error
		if cfg.HardwareID != "" {
			_, err = client.enableCloudConnectorByHardwareID(ctx, cfg.HardwareID)
		} else {
			_, err = client.enableCloudConnector(ctx)
		}
		if err != nil {
			return nil, fmt.Errorf("unable to enable cloud connector: %w", err)
		}
	} else {
		if err := client.setBaseURL(cfg.BaseURL); err != nil {
			return nil, fmt.Errorf("invalid base URL: %w", err)
		}
	}

	// setAPIUrlStyle is best-effort; API key connections pre-configure the path.
	_ = client.setAPIUrlStyle(ctx)

	if cfg.Username != "" && cfg.Password != "" && client.apiKey == "" {
		if err := client.loginWithRetry(ctx); err != nil {
			return nil, fmt.Errorf("unable to login: %w", err)
		}
	}

	// Version detection is best-effort; version info is not required for
	// operation. The cause is kept so a caller can say why it is missing.
	client.versionErr = client.setServerVersion(ctx)

	return client, nil
}

type ApiClient struct {
	loginMu sync.RWMutex // serializes non-apiKey requests for CSRF token propagation

	c       *retryablehttp.Client
	baseURL *url.URL

	includeRequestBodyInErrors bool

	apiKey    string
	username  string
	password  string
	loginPath string
	apiPath   string // path to API, e.g. "proxy/network" for new style API, "/api" for old style API

	csrf        string
	tokenExpiry time.Time
	loginErr    error // cached login error to prevent retry storms

	version        string
	versionErr     error
	controllerUUID string

	// Cloud Connector support
	cloudConsoleID string // Console ID for Cloud Connector API proxy
}

func (c *ApiClient) Version() string {
	return c.version
}

// VersionErr reports why Version is empty: every endpoint the client asked
// for the controller version, and how each one failed. It is nil when the
// version is known.
func (c *ApiClient) VersionErr() error {
	return c.versionErr
}

// ControllerUUID returns the controller identity reported by the status
// endpoint. It is empty when the endpoint did not provide one.
func (c *ApiClient) ControllerUUID() string {
	return c.controllerUUID
}

// isNewStyle returns true if the client is configured for UniFi OS authentication
// (TOKEN cookie + X-CSRF-Token via /api/auth/login). Returns false for standalone
// Network Application authentication (unifises cookie via /api/login).
func (c *ApiClient) isNewStyle() bool {
	return c.loginPath == loginPathNew
}

// isLoggedIn checks whether the client has a valid authentication session.
// For UniFi OS (new-style): checks for a non-empty CSRF token.
// For standalone (old-style): checks the cookiejar for a unifises session cookie.
func (c *ApiClient) isLoggedIn() bool {
	if c.isNewStyle() {
		return c.csrf != ""
	}
	return c.hasCookie("unifises")
}

// hasCookie checks if the cookiejar contains a cookie with the given name.
func (c *ApiClient) hasCookie(name string) bool {
	if c.baseURL == nil {
		return false
	}
	return slices.ContainsFunc(c.c.HTTPClient.Jar.Cookies(c.baseURL), func(cookie *http.Cookie) bool {
		return cookie.Name == name
	})
}

func (c *ApiClient) setBaseURL(base string) error {
	var err error
	c.baseURL, err = url.Parse(base)
	if err != nil {
		return err
	}

	// error for people who are still passing hard coded old paths
	if path := strings.TrimSuffix(c.baseURL.Path, "/"); path == "/api" {
		return fmt.Errorf("expected a base URL without the `/api`, got: %q", c.baseURL)
	}

	return nil
}

// getHosts retrieves the list of UniFi hosts from the Site Manager API.
// This requires an API key and is typically the first step in using the Cloud Connector API.
func (c *ApiClient) getHosts(ctx context.Context) (*UnifiHostList, error) {
	if c.apiKey == "" {
		return nil, errors.New("API key required to fetch hosts from Site Manager API")
	}

	var hostList UnifiHostList
	err := c.do(ctx, "GET", "https://api.ui.com/v1/hosts", nil, &hostList)
	if err != nil {
		return nil, fmt.Errorf("unable to fetch hosts: %w", err)
	}

	return &hostList, nil
}

// setCloudConsoleID configures the client to use the Cloud Connector API for all requests.
// When set, all API calls will be proxied through https://api.ui.com/v1/connector/consoles/{consoleId}/proxy/...
// This requires an API key and console firmware >= 5.0.3.
func (c *ApiClient) setCloudConsoleID(consoleID string) {
	c.cloudConsoleID = consoleID
	if consoleID != "" {
		// When using cloud connector, force the base URL to api.ui.com
		// and default to new-style paths (cloud connector is always UniFi OS).
		c.baseURL, _ = url.Parse("https://api.ui.com")
		c.apiPath = "/proxy/network"
		c.loginPath = loginPathNew
	}
}

// enableCloudConnector fetches available hosts and configures the client to use
// the Cloud Connector API, taking the first host that claims owner=true and
// falling back to the first host when none does.
// Returns the selected console ID and any error encountered.
func (c *ApiClient) enableCloudConnector(ctx context.Context) (string, error) {
	hosts, err := c.getHosts(ctx)
	if err != nil {
		return "", err
	}

	if len(hosts.Data) == 0 {
		return "", errors.New("no hosts found in Site Manager API")
	}

	selectedHost := findOwnerHost(hosts)
	if selectedHost == nil {
		selectedHost = &hosts.Data[0]
	}

	c.setCloudConsoleID(selectedHost.ID)
	return selectedHost.ID, nil
}

// enableCloudConnectorByHardwareID fetches available hosts and configures the client
// to use the Cloud Connector API with the host matching the specified hardware ID.
// Returns the selected console ID and any error encountered.
func (c *ApiClient) enableCloudConnectorByHardwareID(ctx context.Context, hardwareID string) (string, error) {
	hosts, err := c.getHosts(ctx)
	if err != nil {
		return "", err
	}

	host := findHostByHardwareID(hosts, hardwareID)
	if host == nil {
		return "", fmt.Errorf("no host found with hardware ID: %s", hardwareID)
	}

	c.setCloudConsoleID(host.ID)
	return host.ID, nil
}

// findHostByHardwareID searches a host list for a specific hardware ID.
// Returns nil if not found.
func findHostByHardwareID(hostList *UnifiHostList, hardwareID string) *UnifiHost {
	if hostList == nil {
		return nil
	}

	for i := range hostList.Data {
		if hostList.Data[i].HardwareID == hardwareID {
			return &hostList.Data[i]
		}
	}
	return nil
}

// findOwnerHost returns the first host where owner=true.
// Returns nil if no owner host found.
func findOwnerHost(hostList *UnifiHostList) *UnifiHost {
	if hostList == nil {
		return nil
	}

	for i := range hostList.Data {
		if hostList.Data[i].Owner {
			return &hostList.Data[i]
		}
	}
	return nil
}

func (c *ApiClient) setAPIUrlStyle(ctx context.Context) error {
	// API keys are a UniFi OS-only feature and only work with the new-style
	// /proxy/network path. Skip the unauthenticated HTTP probe for API key
	// connections because newer UniFi OS firmware returns 302 for GET /,
	// which would otherwise cause the probe to incorrectly set the old-style
	// apiPath ("/") instead of "/proxy/network".
	// This also covers cloud connector mode, which requires an API key and
	// has paths already configured by setCloudConsoleID.
	if c.apiKey != "" {
		c.apiPath = "/proxy/network"
		c.loginPath = loginPathNew
		return nil
	}

	// check if new style API
	// this is modified from the unifi-poller (https://github.com/unifi-poller/unifi) implementation.
	// see https://github.com/unifi-poller/unifi/blob/4dc44f11f61a2e08bf7ec5b20c71d5bced837b5d/unifi.go#L101-L104
	// and https://github.com/unifi-poller/unifi/commit/43a6b225031a28f2b358f52d03a7217c7b524143

	req, err := retryablehttp.NewRequestWithContext(ctx, http.MethodGet, c.baseURL.String(), nil)
	if err != nil {
		return err
	}

	// We can't share these cookies with other requests, so make a new client.
	// Checking the return code on the first request so don't follow a redirect.
	client := retryablehttp.NewClient()

	client.HTTPClient.Timeout = c.c.HTTPClient.Timeout
	client.HTTPClient.Transport = c.c.HTTPClient.Transport
	client.HTTPClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)

	if resp.StatusCode == http.StatusOK {
		// the new API returns a 200 for a / request
		c.apiPath = "/proxy/network"
		c.loginPath = loginPathNew
		return nil
	}

	if resp.StatusCode == http.StatusFound {
		// The old version returns a "302" (to /manage) for a / request
		c.apiPath = "/"
		c.loginPath = loginPath
		return nil
	}

	return errors.New("failed to get api url style")
}

func (c *ApiClient) login(ctx context.Context) error {
	// Clear stale session cookies before login; sending them causes errors.
	if c.baseURL != nil {
		c.c.HTTPClient.Jar.SetCookies(c.baseURL, []*http.Cookie{
			{Name: "TOKEN", MaxAge: -1},
			{Name: "unifises", MaxAge: -1},
		})
	}
	c.csrf = ""

	// Call doRequest directly to avoid login-check recursion and deadlock on loginMu.
	err := c.doRequest(ctx, http.MethodPost, c.loginPath, &struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}{
		Username: c.username,
		Password: c.password,
	}, nil)
	if err != nil {
		c.loginErr = err
		return err
	}

	// A 2xx with no session (empty body / missing CSRF cookie) happens when the
	// controller throttles login without a clear error status. Treat it as a
	// retryable failure instead of a silent "logged-in but broken" state.
	if !c.isLoggedIn() {
		c.loginErr = errLoginNotEstablished
		return errLoginNotEstablished
	}

	c.loginErr = nil
	return nil
}

// loginWithRetry performs login, retrying on controller rate-limiting (HTTP 429)
// and on success-without-session responses. It honors the controller's
// Retry-After hint (capped by loginRetryMaxWait) so a normal Terraform workflow
// survives the login rate-limit instead of failing with a confusing error.
func (c *ApiClient) loginWithRetry(ctx context.Context) error {
	var lastErr error
	for attempt := 0; attempt < loginRetryMax; attempt++ {
		err := c.login(ctx)
		if err == nil {
			return nil
		}
		lastErr = err

		var rle *RateLimitError
		isRateLimit := errors.As(err, &rle)
		if !isRateLimit && !errors.Is(err, errLoginNotEstablished) {
			return err // not a transient rate-limit condition
		}

		if attempt == loginRetryMax-1 {
			break // don't sleep after the final attempt
		}

		var wait time.Duration
		if isRateLimit && rle.RetryAfter > 0 {
			// Honor the controller's Retry-After hint, capped.
			wait = rle.RetryAfter
			if wait > loginRetryMaxWait {
				wait = loginRetryMaxWait
			}
		} else {
			// No usable Retry-After (UniFi's login 429 sends none): back off
			// exponentially from the base so a single run rides out the window.
			wait = loginRetryBackoff << attempt
			if wait <= 0 || wait > loginRetryBackoffCap {
				wait = loginRetryBackoffCap
			}
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
	return lastErr
}

// ensureLoggedIn acquires an exclusive lock and performs login if needed.
// Only one goroutine will attempt login; others wait and reuse the result.
func (c *ApiClient) ensureLoggedIn(ctx context.Context) error {
	c.loginMu.Lock()
	defer c.loginMu.Unlock()

	// Double-check: another goroutine may have already logged in while we waited.
	if c.isLoggedIn() && (c.tokenExpiry.IsZero() || time.Now().Before(c.tokenExpiry)) {
		return nil
	}

	// If not logged in and a previous login already failed, don't retry.
	if !c.isLoggedIn() && c.loginErr != nil {
		return c.loginErr
	}

	// Clear any stale loginErr before attempting (e.g. token-expiry refresh).
	c.loginErr = nil
	return c.loginWithRetry(ctx)
}

func (c *ApiClient) setServerVersion(ctx context.Context) error {
	var status struct {
		Meta struct {
			ServerVersion string `json:"server_version"`
			UUID          string `json:"uuid"`
		} `json:"meta"`
	}

	// A failed status means the controller is not answering at all, and
	// asking two more endpoints would only multiply the wait.
	if err := c.do(ctx, http.MethodGet, "status", nil, &status); err != nil {
		return fmt.Errorf("unable to determine controller version: status: %w", err)
	}
	c.controllerUUID = status.Meta.UUID
	if status.Meta.ServerVersion != "" {
		c.version = status.Meta.ServerVersion
		return nil
	}
	errs := []error{errors.New("status: no server_version")}

	// Controllers since 6.0, and every UniFi OS console with an API key,
	// leave server_version out of status (measured on Network 11.0.104).
	// sysinfo still reports it, but only for a site that exists, so the
	// default site is a guess.
	if si, err := c.sysinfo(ctx, "default"); err != nil {
		errs = append(errs, fmt.Errorf("sysinfo on site default: %w", err))
	} else if si.Version != "" {
		c.version = si.Version
		return nil
	} else {
		errs = append(errs, errors.New("sysinfo on site default: no version"))
	}

	// The Integration API reports the application version without naming a
	// site, which covers a controller that has no site called default.
	var info struct {
		ApplicationVersion string `json:"applicationVersion"`
	}
	if err := c.do(ctx, http.MethodGet, "integration/v1/info", nil, &info); err != nil {
		errs = append(errs, fmt.Errorf("integration/v1/info: %w", err))
	} else if info.ApplicationVersion != "" {
		c.version = info.ApplicationVersion
		return nil
	} else {
		errs = append(errs, errors.New("integration/v1/info: no applicationVersion"))
	}

	return fmt.Errorf("unable to determine controller version: %w", errors.Join(errs...))
}

func (c *ApiClient) do(
	ctx context.Context,
	method, relativeURL string,
	reqBody any,
	respBody any,
	query ...map[string]string,
) error {
	// For username/password auth (no API key), ensure we are logged in before making requests.
	if c.apiKey == "" && c.username != "" && c.password != "" {
		// Wait for any in-progress login to complete, then check if we need to login.
		c.loginMu.RLock()
		needsLogin := !c.isLoggedIn() || (!c.tokenExpiry.IsZero() && time.Now().After(c.tokenExpiry))
		c.loginMu.RUnlock()

		if needsLogin {
			if err := c.ensureLoggedIn(ctx); err != nil {
				return err
			}
		}

		// Acquire read lock for the duration of the request (blocks while login is in progress).
		c.loginMu.RLock()
		defer c.loginMu.RUnlock()

		// Verify authentication after awaiting the login semaphore.
		if !c.isLoggedIn() {
			if c.loginErr != nil {
				return fmt.Errorf("login failed: %w", c.loginErr)
			}
			return &LoginRequiredError{}
		}
	}

	return c.doRequest(ctx, method, relativeURL, reqBody, respBody, query...)
}

// ctxKeyRequestMethod carries the request's HTTP method to CheckRetry, which
// receives no request when the transport fails before producing a response.
type ctxKeyRequestMethod struct{}

// requestMethod recovers the in-flight request's method inside CheckRetry.
// With a response in hand the request rides along on it; on a transport error
// there is none, so doRequest plants the method in the context instead.
func requestMethod(ctx context.Context, resp *http.Response) string {
	if resp != nil && resp.Request != nil {
		return resp.Request.Method
	}
	if method, ok := ctx.Value(ctxKeyRequestMethod{}).(string); ok {
		return method
	}
	return ""
}

// doRequest performs the actual HTTP request. It is separated from do so that
// login can call it directly without triggering login-check recursion.
func (c *ApiClient) doRequest(
	ctx context.Context,
	method, relativeURL string,
	reqBody any,
	respBody any,
	query ...map[string]string,
) error {
	// CheckRetry (see New) must know the method even when the transport
	// returns no response, and the context is the only channel that reaches
	// it there.
	ctx = context.WithValue(ctx, ctxKeyRequestMethod{}, method)

	var (
		reqReader io.Reader
		err       error
		reqBytes  []byte
	)
	if reqBody != nil {
		reqBytes, err = json.Marshal(reqBody)
		if err != nil {
			return fmt.Errorf("unable to marshal JSON: %s %s %w", method, relativeURL, err)
		}
		reqReader = bytes.NewReader(reqBytes)
	}

	reqURL, err := url.Parse(relativeURL)
	if err != nil {
		return fmt.Errorf("unable to parse URL: %s %s %w", method, relativeURL, err)
	}

	if len(query) > 0 {
		queryValues := reqURL.Query()
		for _, q := range query {
			for key, value := range q {
				queryValues.Set(key, value)
			}
		}
		reqURL.RawQuery = queryValues.Encode()
	}

	// Handle Cloud Connector API routing
	if c.cloudConsoleID != "" && !reqURL.IsAbs() && !strings.HasPrefix(relativeURL, "/v1/hosts") {
		// Route through Cloud Connector proxy: /v1/connector/consoles/{id}/proxy/...
		if !strings.HasPrefix(relativeURL, "/") {
			reqURL.Path = path.Join(c.apiPath, reqURL.Path)
		}
		reqURL.Path = path.Join("/v1/connector/consoles", c.cloudConsoleID, reqURL.Path)
	} else if !strings.HasPrefix(relativeURL, "/") && !reqURL.IsAbs() {
		// Regular API path handling
		reqURL.Path = path.Join(c.apiPath, reqURL.Path)
	}

	url := c.baseURL.ResolveReference(reqURL)
	req, err := retryablehttp.NewRequestWithContext(ctx, method, url.String(), reqReader)
	if err != nil {
		return fmt.Errorf("unable to create request: %s %s %w", method, relativeURL, err)
	}

	req.Header.Set("User-Agent", "terraform-provider-unifi/0.1")
	req.Header.Add("Accept", "application/json")
	req.Header.Add("Content-Type", "application/json; charset=utf-8")

	if c.apiKey != "" {
		req.Header.Set("X-Api-Key", c.apiKey)
	}
	if c.csrf != "" {
		req.Header.Set("X-Csrf-Token", c.csrf)
	}

	resp, err := c.c.Do(req)
	if err != nil {
		return fmt.Errorf("unable to perform request: %s %s %w", method, relativeURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		var typeName string
		if t := reflect.TypeOf(respBody); t != nil {
			typeName = t.String()
		}
		return &NotFoundError{
			Type: typeName,
		}
	}

	// Surface controller rate-limiting (HTTP 429) as a typed error so callers
	// (notably login) can back off honoring Retry-After instead of failing with
	// an opaque error. The transport is configured not to retry 429 itself.
	if resp.StatusCode == http.StatusTooManyRequests {
		return &RateLimitError{RetryAfter: parseRetryAfter(resp)}
	}

	if csrf := resp.Header.Get("X-Updated-Csrf-Token"); csrf != "" {
		c.csrf = csrf
	} else if csrf := resp.Header.Get("X-Csrf-Token"); csrf != "" {
		c.csrf = csrf
	}
	if exp := resp.Header.Get("X-Token-Expire-Time"); exp != "" {
		if ms, err := strconv.ParseInt(exp, 10, 64); err == nil {
			c.tokenExpiry = time.UnixMilli(ms)
		}
	}

	successCodes := []int{http.StatusOK, http.StatusCreated, http.StatusAccepted, http.StatusNoContent}
	if !slices.Contains(successCodes, resp.StatusCode) {
		if resp.StatusCode == http.StatusUnauthorized {
			return &LoginRequiredError{APIKey: c.apiKey != ""}
		}
		errBytes, _ := io.ReadAll(resp.Body)
		errBody := struct {
			Meta meta `json:"meta"`
			Data []struct {
				// Measured on 10.4.57: the per-failure detail sits
				// directly on the data element, not under data[].meta.
				// Both are decoded because only the former is confirmed.
				RC         string           `json:"rc"`
				Message    string           `json:"msg"`
				Validation *ValidationError `json:"validationError"`
				Meta       meta             `json:"meta"`
			} `json:"data"`
			// Some responses carry the validation detail beside the
			// envelope rather than inside meta; take it from either.
			Validation *ValidationError `json:"validationError"`
		}{}
		if err = json.Unmarshal(errBytes, &errBody); err != nil {
			return err
		}
		// data[] carries the specific failure -- which field, and what it
		// had to match -- while meta carries only a generic code. On a bad
		// enum value meta says api.err.InvalidPayload and data says
		// api.err.InvalidValue plus the field name and pattern, so prefer
		// data whenever it reports anything.
		var apiErr error
		for _, d := range errBody.Data {
			detail := meta{RC: d.RC, Message: d.Message, Validation: d.Validation}
			if detail.RC != "error" {
				detail = d.Meta
			}
			if detail.RC == "error" {
				apiErr = detail.error()
				break
			}
		}
		if apiErr == nil {
			apiErr = errBody.Meta.error()
		}
		// The v2 API reports errors with a different shape
		// ({"code","message","errorCode"}) that the v1 meta decoder above leaves
		// empty. Fall back to it so callers get the controller's actual message
		// (e.g. api.err.PurePoeRequiresUplinkException) instead of a bare HTTP 400.
		var ae *APIError
		if !errors.As(apiErr, &ae) || ae == nil || ae.Message == "" {
			v2 := struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			}{}
			if json.Unmarshal(errBytes, &v2) == nil && (v2.Message != "" || v2.Code != "") {
				msg := v2.Message
				switch {
				case msg == "":
					msg = v2.Code
				case v2.Code != "":
					msg = v2.Code + ": " + msg
				}
				apiErr = &APIError{RC: v2.Code, Message: msg}
			}
		}
		// Whichever decoder produced the error, give it the controller's
		// field-level detail if that arrived outside meta.
		if errBody.Validation != nil {
			if errors.As(apiErr, &ae) && ae != nil && ae.Validation == nil {
				ae.Validation = errBody.Validation
			}
		}
		if c.includeRequestBodyInErrors {
			return fmt.Errorf(
				"%w (%s) for %s %s\npayload: %s",
				apiErr,
				strings.TrimSpace(resp.Status),
				method,
				url.String(),
				redactSensitivePayload(reqBytes),
			)
		}
		return fmt.Errorf(
			"%w (%s) for %s %s",
			apiErr,
			strings.TrimSpace(resp.Status),
			method,
			url.String(),
		)
	}

	if respBody == nil || resp.ContentLength == 0 {
		return nil
	}

	// TODO: check rc in addition to status code?

	err = json.NewDecoder(resp.Body).Decode(respBody)
	if err != nil {
		return fmt.Errorf("unable to decode body: %s %s %w", method, relativeURL, err)
	}

	return nil
}

type meta struct {
	RC      string `json:"rc"`
	Message string `json:"msg"`
	// Validation is the controller's field-level rejection detail. It rides
	// in the same object as rc and msg when the controller has one.
	Validation *ValidationError `json:"validationError"`
}

func (m *meta) error() error {
	if m.RC != "ok" {
		return &APIError{
			RC:         m.RC,
			Message:    m.Message,
			Validation: m.Validation,
		}
	}

	return nil
}

// parseRetryAfter reads the Retry-After header from a 429 response, supporting
// both the delta-seconds form ("120") and the HTTP-date form. Returns 0 when the
// header is absent or unparseable.
func parseRetryAfter(resp *http.Response) time.Duration {
	if resp == nil {
		return 0
	}
	v := resp.Header.Get("Retry-After")
	if v == "" {
		return 0
	}
	if secs, err := strconv.Atoi(v); err == nil {
		if secs <= 0 {
			return 0
		}
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}

// sensitivePayloadKeys are substrings of JSON field names whose values carry
// secrets (WireGuard/IPsec keys, passphrases, RADIUS secrets, …) and must be
// redacted from error messages and logs.
var sensitivePayloadKeys = []string{
	"private_key",
	"passphrase",
	"pre_shared_key",
	"password",
	"secret",
	"psk",
}

// redactSensitivePayload returns the JSON request body with the values of any
// sensitive fields replaced by "REDACTED", so secrets (e.g.
// x_wireguard_private_key, x_passphrase, x_ipsec_pre_shared_key) are never
// leaked into error messages. If the body is not valid JSON it is omitted.
func redactSensitivePayload(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return "[non-JSON payload omitted]"
	}
	redactSensitiveValue(v)
	out, err := json.Marshal(v)
	if err != nil {
		return "[payload omitted]"
	}
	return string(out)
}

func redactSensitiveValue(v any) {
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			if isSensitiveKey(k) {
				if _, ok := val.(string); ok {
					t[k] = "REDACTED"
					continue
				}
			}
			redactSensitiveValue(val)
		}
	case []any:
		for _, item := range t {
			redactSensitiveValue(item)
		}
	}
}

func isSensitiveKey(k string) bool {
	lk := strings.ToLower(k)
	// The controller's own list first: exact names it marks sensitive.
	// sensitivePayloadKeys below is a substring fallback for shapes the
	// metadata does not enumerate (x_passphrase and friends); it is not
	// sufficient alone -- it misses 51 of the controller's 64 names.
	if sensitiveWireFields[lk] {
		return true
	}
	if sensitiveNamePattern.MatchString(lk) {
		return true
	}
	for _, s := range sensitivePayloadKeys {
		if strings.Contains(lk, s) {
			return true
		}
	}
	return false
}

func Ptr[T any](in T) *T {
	return &in
}

// Copyright (c) IBM Corporation
// SPDX-License-Identifier: Apache-2.0

package v2

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestHeaderTransport_SetsHeaders verifies that the transport injects
// the configured headers on every outgoing request.
func TestHeaderTransport_SetsHeaders(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer my-token", r.Header.Get("Authorization"))
		assert.Equal(t, "turbonomic-terraform-provider/2.0.0", r.Header.Get("User-Agent"))
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	transport := &headerTransport{
		wrapped: http.DefaultTransport,
		headers: map[string]string{
			"Authorization": "Bearer my-token",
			"User-Agent":    "turbonomic-terraform-provider/2.0.0",
		},
	}
	client := &http.Client{Transport: transport}

	resp, err := client.Get(server.URL)
	require.NoError(t, err)
	_ = resp.Body.Close()
}

// TestHeaderTransport_NilWrapped verifies that the transport falls back to
// http.DefaultTransport when no wrapped transport is provided.
func TestHeaderTransport_NilWrapped(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer nil-wrapped-token", r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	transport := &headerTransport{
		headers: map[string]string{
			"Authorization": "Bearer nil-wrapped-token",
		},
	}
	client := &http.Client{Transport: transport}

	resp, err := client.Get(server.URL)
	require.NoError(t, err)
	_ = resp.Body.Close()
}

// TestHeaderTransport_DoesNotMutateOriginalRequest verifies that the original
// http.Request is not modified (the transport must clone before setting headers).
func TestHeaderTransport_DoesNotMutateOriginalRequest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	transport := &headerTransport{
		wrapped: http.DefaultTransport,
		headers: map[string]string{
			"Authorization": "Bearer tok",
			"User-Agent":    "my-app/1.0",
		},
	}
	original, _ := http.NewRequest("GET", server.URL, nil)
	original.Header.Set("X-Custom", "preserved")

	resp, err := transport.RoundTrip(original)
	require.NoError(t, err)
	_ = resp.Body.Close()

	assert.Empty(t, original.Header.Get("Authorization"), "original request must not be mutated")
	assert.Empty(t, original.Header.Get("User-Agent"), "original request must not be mutated")
	assert.Equal(t, "preserved", original.Header.Get("X-Custom"))
}

// TestNewClient_UserAgentOnAllRequests verifies that NewClient sends the
// ApiInfo User-Agent on every API request, not only on authentication.
func TestNewClient_UserAgentOnAllRequests(t *testing.T) {
	const ua = "turbonomic-terraform-provider/2.0.0"
	apiCallSeen := false

	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, ua, r.Header.Get("User-Agent"), "path %s", r.URL.Path)
		if r.URL.Path == "/api/v3/login" {
			w.WriteHeader(http.StatusOK)
			return
		}
		apiCallSeen = true
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, "[]")
	}))
	defer server.Close()

	c, err := NewClient(&ClientParameters{
		Hostname:   strings.TrimPrefix(server.URL, "https://"),
		Username:   "user",
		Password:   "pass",
		Skipverify: true,
		ApiInfo:    ApiInfo{ApiOrigin: "turbonomic-terraform-provider", Version: "2.0.0"},
	})
	require.NoError(t, err)

	resp, err := c.GetHTTPClient().Get(server.URL + "/api/v3/groups")
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.True(t, apiCallSeen)
}

// TestNewClient_OAuthInjectsBearer verifies that after successful OAuth
// authentication, every API request carries the bearer token.
func TestNewClient_OAuthInjectsBearer(t *testing.T) {
	const token = "oauth-test-token"
	apiCallSeen := false

	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth2/token":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprintf(w, `{"access_token":"%s","token_type":"Bearer","expires_in":3600}`, token)
		default:
			apiCallSeen = true
			assert.Equal(t, "Bearer "+token, r.Header.Get("Authorization"))
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprint(w, "[]")
		}
	}))
	defer server.Close()

	params := &ClientParameters{
		Hostname: strings.TrimPrefix(server.URL, "https://"),
		OAuthCreds: OAuthCreds{
			ClientId:     "cid",
			ClientSecret: "csecret",
			Role:         "ADMINISTRATOR",
		},
	}

	c, err := newClientWithHTTPClient(server.Client(), params)
	require.NoError(t, err)

	// Make a direct request through the v2 client's HTTP client to confirm the
	// bearer token is present on every call.
	resp, err := c.GetHTTPClient().Get(server.URL + "/api/v3/groups")
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.True(t, apiCallSeen)
}

// TestNewClient_PasswordNoBearer verifies that username/password authentication
// does not install a bearer token on the transport (session cookies are used instead).
func TestNewClient_PasswordNoBearer(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v3/login":
			w.WriteHeader(http.StatusOK)
		default:
			assert.Empty(t, r.Header.Get("Authorization"), "password auth must not set a bearer token")
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprint(w, "[]")
		}
	}))
	defer server.Close()

	params := &ClientParameters{
		Hostname: strings.TrimPrefix(server.URL, "https://"),
		Username: "user",
		Password: "pass",
	}

	c, err := newClientWithHTTPClient(server.Client(), params)
	require.NoError(t, err)

	resp, err := c.GetHTTPClient().Get(server.URL + "/api/v3/groups")
	require.NoError(t, err)
	_ = resp.Body.Close()
}

// TestNewClient_NilParams verifies that NewClient rejects nil parameters.
func TestNewClient_NilParams(t *testing.T) {
	_, err := NewClient(nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "nil")
}

// TestNewClientWithHTTPClient_NilClient verifies that NewClientWithHTTPClient
// rejects a nil http.Client.
func TestNewClientWithHTTPClient_NilClient(t *testing.T) {
	_, err := NewClientWithHTTPClient(nil, "example.com", ApiInfo{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "nil")
}

// TestNewClientWithHTTPClient_SetsUserAgent verifies that NewClientWithHTTPClient
// installs User-Agent header transport when ApiInfo is provided.
func TestNewClientWithHTTPClient_SetsUserAgent(t *testing.T) {
	const ua = "turbonomic-terraform-provider/2.0.0"
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, ua, r.Header.Get("User-Agent"))
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, "[]")
	}))
	defer server.Close()

	c, err := NewClientWithHTTPClient(
		server.Client(),
		strings.TrimPrefix(server.URL, "https://"),
		ApiInfo{ApiOrigin: "turbonomic-terraform-provider", Version: "2.0.0"},
	)
	require.NoError(t, err)

	resp, err := c.GetHTTPClient().Get(server.URL + "/api/v3/groups")
	require.NoError(t, err)
	_ = resp.Body.Close()
}

// newClientWithHTTPClient is a test helper that constructs a Client using the
// provided http.Client (e.g. from httptest.NewTLSServer) so that tests can use
// a self-signed TLS certificate without modifying the production NewClient path.
func newClientWithHTTPClient(httpClient *http.Client, params *ClientParameters) (*Client, error) {
	logConfig := newLogConfig()
	baseURL := fmt.Sprintf("https://%s/api/v3", params.Hostname)

	token, err := authenticate(httpClient, baseURL, params, logConfig)
	if err != nil {
		return nil, err
	}
	headers := make(map[string]string)
	if token != "" {
		headers["Authorization"] = "Bearer " + token
	} else {
		logConfig.Logger.Debug(logConfig.Ctx, "token is empty, skipping bearer transport configuration")
	}
	if params.ApiInfo.ApiOrigin != "" {
		headers["User-Agent"] = params.ApiInfo.ApiOrigin + "/" + params.ApiInfo.Version
	}
	if len(headers) > 0 {
		httpClient.Transport = &headerTransport{
			wrapped: httpClient.Transport,
			headers: headers,
		}
	}

	return &Client{
		httpClient: httpClient,
		baseURL:    baseURL,
		apiInfo:    params.ApiInfo,
		logger:     logConfig.Logger,
		ctx:        logConfig.Ctx,
	}, nil
}

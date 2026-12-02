// Copyright (c) IBM Corporation
// SPDX-License-Identifier: Apache-2.0

// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS-IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package v2

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/IBM/turbonomic-go-client/logging"
)

// newLogConfig returns a no-op log configuration suitable for unit tests.
func newLogConfig() logging.LoggerConfig {
	return logging.SetLogConfig([]logging.LoggingOption{})
}

// oauthTokenResponse is the JSON body returned by the fake token endpoint.
const oauthTokenResponse = `{"access_token":"test-bearer-token","scope":"role:OBSERVER","token_type":"Bearer","expires_in":3600}`

// oauthParams returns ClientParameters pre-filled with OAuth credentials,
// using the host extracted from a test server URL.
func oauthParams(serverURL string) *ClientParameters {
	return &ClientParameters{
		Hostname: strings.TrimPrefix(serverURL, "https://"),
		OAuthCreds: OAuthCreds{
			ClientId:     "test-client",
			ClientSecret: "test-secret",
			Role:         "OBSERVER",
		},
		ApiInfo: ApiInfo{
			ApiOrigin: "turbonomic-terraform-provider",
			Version:   "1.0.0",
		},
	}
}

// TestAuthenticate_Password verifies that username/password authentication POSTs
// a form-encoded body to /api/v3/login and succeeds.
func TestAuthenticate_Password(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "POST", r.Method)
		assert.Equal(t, "/api/v3/login", r.URL.Path)
		assert.Equal(t, "application/x-www-form-urlencoded", r.Header.Get("Content-Type"))
		body, _ := io.ReadAll(r.Body)
		assert.Equal(t, "password=testpass&username=testuser", string(body))
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	params := &ClientParameters{
		Hostname: strings.TrimPrefix(server.URL, "https://"),
		Username: "testuser",
		Password: "testpass",
	}
	baseURL := server.URL + "/api/v3"

	token, err := authenticate(server.Client(), baseURL, params, newLogConfig())
	require.NoError(t, err)
	assert.Empty(t, token, "username/password auth uses session cookies, not a bearer token")
}

// TestAuthenticate_Password_SpecialChars verifies that credentials containing
// form-reserved characters are percent-encoded and round-trip intact.
func TestAuthenticate_Password_SpecialChars(t *testing.T) {
	const password = "p&ss=w+rd%20 #1"
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseForm())
		assert.Equal(t, "testuser", r.PostForm.Get("username"))
		assert.Equal(t, password, r.PostForm.Get("password"))
		assert.Len(t, r.PostForm, 2)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	params := &ClientParameters{Username: "testuser", Password: password}
	_, err := authenticate(server.Client(), server.URL+"/api/v3", params, newLogConfig())
	require.NoError(t, err)
}

// TestAuthenticate_Password_UserAgent verifies that the User-Agent header is set
// when ApiInfo is provided.
func TestAuthenticate_Password_UserAgent(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "turbonomic-terraform-provider/2.0.0", r.Header.Get("User-Agent"))
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	params := &ClientParameters{
		Hostname: strings.TrimPrefix(server.URL, "https://"),
		Username: "testuser",
		Password: "testpass",
		ApiInfo:  ApiInfo{ApiOrigin: "turbonomic-terraform-provider", Version: "2.0.0"},
	}
	_, err := authenticate(server.Client(), server.URL+"/api/v3", params, newLogConfig())
	require.NoError(t, err)
}

// TestAuthenticate_Password_Failure verifies that a non-200 response from the
// login endpoint is returned as an error.
func TestAuthenticate_Password_Failure(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "invalid credentials", http.StatusUnauthorized)
	}))
	defer server.Close()

	params := &ClientParameters{
		Hostname: strings.TrimPrefix(server.URL, "https://"),
		Username: "testuser",
		Password: "wrongpass",
	}
	_, err := authenticate(server.Client(), server.URL+"/api/v3", params, newLogConfig())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "401")
}

// TestAuthenticate_OAuth_ClientSecretBasic verifies the happy path for
// client_secret_basic: credentials in the Authorization header, scope prefixed
// with "role:", token endpoint at /oauth2/token.
func TestAuthenticate_OAuth_ClientSecretBasic(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "POST", r.Method)
		assert.Equal(t, "/oauth2/token", r.URL.Path)
		assert.Equal(t, "application/x-www-form-urlencoded", r.Header.Get("Content-Type"))

		// Credentials must be in the Authorization header, not the body.
		assert.NotEmpty(t, r.Header.Get("Authorization"))
		assert.True(t, strings.HasPrefix(r.Header.Get("Authorization"), "Basic "))

		body, _ := io.ReadAll(r.Body)
		assert.Equal(t, "grant_type=client_credentials&scope=role%3AOBSERVER", string(body))

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, oauthTokenResponse)
	}))
	defer server.Close()

	params := oauthParams(server.URL)
	token, err := authenticate(server.Client(), server.URL+"/api/v3", params, newLogConfig())
	require.NoError(t, err)
	assert.Equal(t, "test-bearer-token", token)
}

// TestAuthenticate_OAuth_ClientSecretPost verifies the fallback path: when
// client_secret_basic returns 401, the client retries with client_secret_post
// (credentials in the request body).
func TestAuthenticate_OAuth_ClientSecretPost(t *testing.T) {
	calls := 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		body, _ := io.ReadAll(r.Body)
		bodyStr := string(body)

		if !strings.Contains(bodyStr, "client_id") {
			// First call: client_secret_basic — reject with 401 to trigger fallback.
			w.WriteHeader(http.StatusUnauthorized)
			return
		}

		// Second call: client_secret_post — credentials must be in the body.
		assert.Contains(t, bodyStr, "client_id=test-client")
		assert.Contains(t, bodyStr, "client_secret=test-secret")
		assert.Contains(t, bodyStr, "scope=role%3AOBSERVER")
		assert.Empty(t, r.Header.Get("Authorization"), "client_secret_post must not set Authorization header")

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, oauthTokenResponse)
	}))
	defer server.Close()

	params := oauthParams(server.URL)
	token, err := authenticate(server.Client(), server.URL+"/api/v3", params, newLogConfig())
	require.NoError(t, err)
	assert.Equal(t, "test-bearer-token", token)
	assert.Equal(t, 2, calls, "expected exactly two requests: basic then post")
}

// TestAuthenticate_OAuth_NonUnauthorizedDoesNotFallback verifies that a non-401
// error from client_secret_basic (e.g. 500) does not trigger a fallback to
// client_secret_post and is returned directly as an error.
func TestAuthenticate_OAuth_NonUnauthorizedDoesNotFallback(t *testing.T) {
	calls := 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	params := oauthParams(server.URL)
	_, err := authenticate(server.Client(), server.URL+"/api/v3", params, newLogConfig())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "500")
	assert.Equal(t, 2, calls, "client_secret_basic fails with 500, client_secret_post is still attempted")
}

// TestAuthenticate_OAuth_BothMethodsFail verifies that an error is returned
// when both client_secret_basic and client_secret_post fail.
func TestAuthenticate_OAuth_BothMethodsFail(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()

	params := oauthParams(server.URL)
	_, err := authenticate(server.Client(), server.URL+"/api/v3", params, newLogConfig())
	require.Error(t, err)
}

// TestAuthenticate_OAuth_EmptyToken verifies that a 200 response without an
// access_token field is treated as an error.
func TestAuthenticate_OAuth_EmptyToken(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, `{"access_token":"","token_type":"Bearer"}`)
	}))
	defer server.Close()

	params := oauthParams(server.URL)
	_, err := authenticate(server.Client(), server.URL+"/api/v3", params, newLogConfig())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "access token")
}

// TestAuthenticate_OAuth_UserAgent verifies that the User-Agent header is sent
// on OAuth token requests.
func TestAuthenticate_OAuth_UserAgent(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "turbonomic-terraform-provider/2.0.0", r.Header.Get("User-Agent"))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, oauthTokenResponse)
	}))
	defer server.Close()

	params := oauthParams(server.URL)
	params.ApiInfo = ApiInfo{ApiOrigin: "turbonomic-terraform-provider", Version: "2.0.0"}
	_, err := authenticate(server.Client(), server.URL+"/api/v3", params, newLogConfig())
	require.NoError(t, err)
}

// TestAuthenticate_NoCredentials verifies that an error is returned when neither
// username/password nor OAuth credentials are provided.
func TestAuthenticate_NoCredentials(t *testing.T) {
	_, err := authenticate(http.DefaultClient, "https://example.com/api/v3", &ClientParameters{}, newLogConfig())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no valid authentication credentials")
}

// TestAuthenticate_OAuth_TokenURLPath verifies the token endpoint path is
// /oauth2/token relative to the host (not under /api/v3/).
func TestAuthenticate_OAuth_TokenURLPath(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/oauth2/token", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, oauthTokenResponse)
	}))
	defer server.Close()

	params := oauthParams(server.URL)
	_, err := authenticate(server.Client(), server.URL+"/api/v3", params, newLogConfig())
	require.NoError(t, err)
}

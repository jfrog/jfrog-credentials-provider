// Copyright (c) JFrog Ltd. (2025)
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	service "jfrog-credential-provider/internal"
	"jfrog-credential-provider/internal/logger"
	"jfrog-credential-provider/internal/utils"
)

type googleTransport func(*http.Request) (*http.Response, error)

func (f googleTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func googleRequest() utils.CredentialProviderRequest {
	return utils.CredentialProviderRequest{
		ServiceAccountToken:       "ksa-jwt",
		ServiceAccountAnnotations: map[string]string{"iam.gke.io/gcp-service-account": "workload@example.iam.gserviceaccount.com"},
	}
}

func TestGoogleWorkloadExchange(t *testing.T) {
	// Keep the full on-prem membership URL: its colons and slashes must survive
	// form encoding, independently of the audience requested for the ID token.
	const stsAudience = "identitynamespace:example-fleet.svc.id.goog:https://gkehub.googleapis.com/projects/example-fleet/locations/europe-west4/memberships/example-cluster"
	for _, tc := range []struct {
		name, failAt, response string
		status                 int
	}{
		{name: "success"},
		{name: "JFrog denied", failAt: "registry.example", status: 403, response: `{"error":"google-id-token"}`},
		{name: "JFrog empty", failAt: "registry.example", status: 200, response: `{}`},
		{name: "STS denied", failAt: "sts.googleapis.com", status: 403, response: `{"error":"ksa-jwt"}`},
		{name: "STS malformed", failAt: "sts.googleapis.com", status: 200, response: `not-json-ksa-jwt`},
		{name: "STS empty", failAt: "sts.googleapis.com", status: 200, response: `{}`},
		{name: "STS expired", failAt: "sts.googleapis.com", status: 200, response: `{"access_token":"sts-token","token_type":"Bearer","expires_in":0}`},
		{name: "STS wrong type", failAt: "sts.googleapis.com", status: 200, response: `{"access_token":"sts-token","token_type":"Other","expires_in":3600}`},
		{name: "IAM denied", failAt: "iamcredentials.googleapis.com", status: 403, response: `{"error":"sts-token"}`},
		{name: "IAM malformed", failAt: "iamcredentials.googleapis.com", status: 200, response: `not-json-sts-token`},
		{name: "IAM empty", failAt: "iamcredentials.googleapis.com", status: 200, response: `{}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("jfrog_oidc_audience", "artifactory-audience")
			t.Setenv("jfrog_oidc_provider_name", "google-provider")
			t.Setenv("google_sts_audience", stsAudience)
			// This node setting must not influence the workload's target identity.
			t.Setenv("google_service_account_email", "node@example.iam.gserviceaccount.com")
			var hosts []string
			client := &http.Client{Transport: googleTransport(func(r *http.Request) (*http.Response, error) {
				hosts = append(hosts, r.URL.Host)
				if r.Method != http.MethodPost {
					t.Fatalf("unexpected method: %s", r.Method)
				}
				response := ""
				switch r.URL.Host {
				case "sts.googleapis.com":
					if r.URL.Scheme != "https" || r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
						t.Fatal("STS requires HTTPS and a form-encoded token exchange")
					}
					if len(hosts) != 1 || r.URL.Path != "/v1/token" || r.Header.Get("Authorization") != "" {
						t.Fatal("invalid STS routing/auth")
					}
					if err := r.ParseForm(); err != nil {
						t.Fatal(err)
					}
					for k, v := range map[string]string{
						"subject_token":        "ksa-jwt",
						"subject_token_type":   "urn:ietf:params:oauth:token-type:jwt",
						"grant_type":           "urn:ietf:params:oauth:grant-type:token-exchange",
						"requested_token_type": "urn:ietf:params:oauth:token-type:access_token",
						"scope":                "https://www.googleapis.com/auth/cloud-platform",
						"audience":             stsAudience,
					} {
						if r.Form.Get(k) != v {
							t.Fatalf("wrong STS field %s", k)
						}
					}
					response = `{"access_token":"sts-token","token_type":"Bearer","expires_in":3600}`
				case "iamcredentials.googleapis.com":
					if r.URL.Scheme != "https" || r.Header.Get("Content-Type") != "application/json" {
						t.Fatal("IAM requires HTTPS and a JSON ID token request")
					}
					if len(hosts) != 2 || r.URL.Path != "/v1/projects/-/serviceAccounts/workload@example.iam.gserviceaccount.com:generateIdToken" || r.Header.Get("Authorization") != "Bearer sts-token" {
						t.Fatal("IAM did not use workload credentials")
					}
					var body map[string]interface{}
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Fatal(err)
					}
					if body["audience"] != "artifactory-audience" || body["includeEmail"] != true {
						t.Fatal("incorrect ID token parameters")
					}
					response = `{"token":"google-id-token"}`
				case "registry.example":
					if len(hosts) != 3 || r.URL.Path != "/access/api/v1/oidc/token" {
						t.Fatal("incorrect JFrog routing")
					}
					var body map[string]string
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Fatal(err)
					}
					if body["subject_token"] != "google-id-token" || body["provider_name"] != "google-provider" || body["audience"] != "artifactory-audience" || body["subject_token_type"] != "urn:ietf:params:oauth:token-type:id_token" {
						t.Fatal("JFrog did not receive Google ID token")
					}
					response = `{"username":"puller","access_token":"registry-token"}`
				default:
					t.Fatalf("unexpected endpoint (node fallback?): %s", r.URL.Host)
				}
				status := 200
				if r.URL.Host == tc.failAt {
					status = tc.status
					response = tc.response
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(response)), Header: make(http.Header)}, nil
			})}
			svc := service.NewService(client, logger.Logger{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
			var username, token string
			var err error
			if tc.failAt == "" {
				t.Setenv("google_auth_method", "workload_identity")
				t.Setenv("cloud_provider", "")
				username, token = cloudProviderAuth(svc, context.Background(), &svc.Logger, "registry.example", "", googleRequest())
			} else {
				username, token, err = authenticateGoogleWorkload(svc, context.Background(), googleRequest(), "registry.example")
			}
			if tc.failAt != "" {
				if err == nil || username != "" || token != "" {
					t.Fatal("expected authentication failure")
				}
				if len(hosts) == 0 || hosts[len(hosts)-1] != tc.failAt {
					t.Fatalf("continued after failure: %v", hosts)
				}
				if strings.Contains(err.Error(), "ksa-jwt") || strings.Contains(err.Error(), "sts-token") || strings.Contains(err.Error(), "google-id-token") {
					t.Fatal("error leaked credential")
				}
			} else if err != nil || username != "puller" || token != "registry-token" || len(hosts) != 3 {
				t.Fatalf("exchange failed: %v", err)
			}
		})
	}
}

func TestGoogleWorkloadMissingInputsFailClosed(t *testing.T) {
	for _, missing := range []string{"token", "annotation", "sts audience", "jfrog_oidc_audience", "jfrog_oidc_provider_name"} {
		t.Run(missing, func(t *testing.T) {
			t.Setenv("jfrog_oidc_audience", "artifactory")
			t.Setenv("jfrog_oidc_provider_name", "google")
			t.Setenv("google_sts_audience", "identitynamespace:pool:provider")
			t.Setenv("google_service_account_email", "node@example.com")
			request := googleRequest()
			switch missing {
			case "token":
				request.ServiceAccountToken = ""
			case "annotation":
				delete(request.ServiceAccountAnnotations, "iam.gke.io/gcp-service-account")
			case "jfrog_oidc_audience", "jfrog_oidc_provider_name":
				t.Setenv(missing, "")
			case "sts audience":
				t.Setenv("google_sts_audience", "")
			}
			svc := service.NewService(&http.Client{Transport: googleTransport(func(r *http.Request) (*http.Response, error) {
				t.Fatalf("unexpected network call: %s", r.URL)
				return nil, fmt.Errorf("unexpected network")
			})}, logger.Logger{})
			if _, _, err := authenticateGoogleWorkload(svc, context.Background(), request, "registry.example"); err == nil {
				t.Fatal("missing input accepted")
			}
		})
	}
}

func TestGoogleNodeIdentityStillUsesMetadata(t *testing.T) {
	t.Setenv("jfrog_oidc_audience", "artifactory")
	t.Setenv("jfrog_oidc_provider_name", "google")
	t.Setenv("google_sts_audience", "")
	t.Setenv("google_auth_method", "")
	t.Setenv("google_service_account_email", "node@example.com")
	var hosts []string
	svc := service.NewService(&http.Client{Transport: googleTransport(func(r *http.Request) (*http.Response, error) {
		hosts = append(hosts, r.URL.Host)
		body := ""
		switch len(hosts) {
		case 1:
			if r.URL.Host != "169.254.169.254" || r.Header.Get("Metadata-Flavor") != "Google" {
				t.Fatal("expected node metadata")
			}
			body = `{"access_token":"node-access-token"}`
		case 2:
			if r.URL.Host != "iamcredentials.googleapis.com" || r.Header.Get("Authorization") != "Bearer node-access-token" {
				t.Fatal("expected node IAM request")
			}
			body = `{"token":"node-id-token"}`
		case 3:
			b, _ := io.ReadAll(r.Body)
			if r.URL.Host != "registry.example" || !strings.Contains(string(b), `"subject_token":"node-id-token"`) {
				t.Fatal("expected node JFrog exchange")
			}
			body = `{"username":"node-puller","access_token":"registry-token"}`
		default:
			t.Fatal("unexpected request")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}, logger.Logger{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if user, _ := handleGoogleAuth(svc, context.Background(), &svc.Logger, "registry.example", utils.CredentialProviderRequest{}); user != "node-puller" || len(hosts) != 3 {
		t.Fatal("node flow failed")
	}
}

func TestGoogleLegacyProjectedTokenUnchanged(t *testing.T) {
	t.Setenv("google_auth_method", "")
	t.Setenv("google_service_account_email", "legacy@example.com")
	t.Setenv("jfrog_oidc_audience", "artifactory")
	t.Setenv("jfrog_oidc_provider_name", "cluster-issuer")
	calls := 0
	svc := service.NewService(&http.Client{Transport: googleTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if r.URL.Host != "registry.example" || body["subject_token"] != "ksa-jwt" {
			t.Fatal("legacy projected-token behavior changed")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"username":"legacy","access_token":"pull-token"}`))}, nil
	})}, logger.Logger{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	request := googleRequest()
	request.ServiceAccountAnnotations["JFrogExchange"] = "true"
	if user, _ := handleGoogleAuth(svc, context.Background(), &svc.Logger, "registry.example", request); user != "legacy" || calls != 1 {
		t.Fatal("legacy exchange failed")
	}
}

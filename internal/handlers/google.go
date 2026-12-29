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

package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	service "jfrog-credential-provider/internal"
	"net/http"
	"net/url"
	"strings"
)

const (
	GOOGLE_OIDC_TOKEN_URL                    = "https://iamcredentials.googleapis.com/v1/projects/-/serviceAccounts/$serviceaccount:generateIdToken"
	GOOGLE_SERVICE_ACCOUNT_IMPERSONATION_URL = "http://169.254.169.254/computeMetadata/v1/instance/service-accounts/$serviceaccount/token"
	GOOGLE_METADATA_URL                      = "http://169.254.169.254/computeMetadata/v1/instance/id"
)

type GoogleOidcResult struct {
	Token string `json:"token"`
}

type GoogleOidcRequest struct {
	Audience     string `json:"audience"`
	IncludeEmail bool   `json:"includeEmail"`
}

type GoogleTokenResult struct {
	TokenType  string `json:"token_type"`
	Token      string `json:"access_token"`
	Expiration int    `json:"expires_in"`
}

func GetGoogleOIDCToken(s *service.Service, ctx context.Context,
	google_service_account_email string, audience string) (string, error) {
	token, err := getGoogleServiceAccountToken(s, ctx, google_service_account_email)
	if err != nil {
		return "", err
	}

	return getServiceAccountOidcToken(s, ctx, token, google_service_account_email, audience)
}

func getGoogleServiceAccountToken(s *service.Service, ctx context.Context,
	google_service_account_email string) (string, error) {

	token_url := strings.Replace(GOOGLE_SERVICE_ACCOUNT_IMPERSONATION_URL, "$serviceaccount", google_service_account_email, 1)
	s.Logger.Info("token_url :" + token_url)

	// Get service account token
	req, err := http.NewRequestWithContext(ctx, "GET", token_url, nil)
	if err != nil {
		return "", fmt.Errorf("NewRequestWithContext from google metadata token failed: %v", err)
	}
	// Add header "Metadata-Flavor: Google"
	req.Header.Add("Metadata-Flavor", "Google")
	// Make the token impersonation request to get service account token
	resp, err := s.Client.Do(req)
	if err != nil {
		return "", fmt.Errorf("Calling google get impersonation token failed: %v", err)
	}
	defer resp.Body.Close()

	// Read the response body
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("error reading response body: %v", err)
	}
	// Check if the status code is successful
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GET token API call failed with status code: %d, body: %s", resp.StatusCode, string(body))
	}
	var tokenResult GoogleTokenResult
	if err := json.Unmarshal(body, &tokenResult); err != nil {
		s.Logger.Error("get token response body: " + string(body))
		return "", fmt.Errorf("error unmarshaling JSON: %v", err)
	}
	return tokenResult.Token, nil
}

func getServiceAccountOidcToken(s *service.Service, ctx context.Context, token, serviceAccount, audience string) (string, error) {
	endpoint := strings.Replace(GOOGLE_OIDC_TOKEN_URL, "$serviceaccount", url.PathEscape(serviceAccount), 1)
	body, err := json.Marshal(GoogleOidcRequest{Audience: audience, IncludeEmail: true})
	if err != nil {
		return "", fmt.Errorf("marshal Google ID token request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("create Google ID token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := s.Client.Do(req)
	if err != nil {
		return "", fmt.Errorf("request Google ID token: %w", err)
	}
	defer resp.Body.Close()

	// Error bodies can echo credentials.
	if resp.StatusCode == http.StatusForbidden {
		return "", fmt.Errorf("Google ID token creation returned status 403: check iam.serviceAccounts.getOpenIdToken on the target service account")
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Google ID token creation returned status %d", resp.StatusCode)
	}
	var result GoogleOidcResult
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result); err != nil || result.Token == "" {
		return "", fmt.Errorf("invalid Google ID token response")
	}
	return result.Token, nil
}

func CheckIfGoogle(s *service.Service, ctx context.Context) (bool, error) {
	s.Logger.Info("Checking if cloud provider is Google")
	req, err := http.NewRequestWithContext(ctx, "GET", GOOGLE_METADATA_URL, nil)
	if err != nil {
		return false, fmt.Errorf("Error creating request to check if cloud provider is Google: %v", err)
	}
	req.Header.Add("Metadata-Flavor", "Google")
	resp, err := s.Client.Do(req)
	if err != nil {
		return false, fmt.Errorf("Error checking if cloud provider is Google: %v", err)
	}
	defer resp.Body.Close()
	s.Logger.Info(fmt.Sprintf("Google metadata server response status code: %d", resp.StatusCode))
	return (resp.StatusCode == http.StatusOK), nil
}

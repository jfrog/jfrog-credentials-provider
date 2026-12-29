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
	"context"
	"encoding/json"
	"fmt"
	"io"
	service "jfrog-credential-provider/internal"
	"net/http"
	"net/url"
	"strings"
)

const googleSTSTokenURL = "https://sts.googleapis.com/v1/token"

// GetGoogleWorkloadOIDCToken exchanges the pulling workload's KSA token. It never
// uses node metadata credentials. Google STS verifies the JWT and IAM authorizes
// the federated principal to mint an ID token for the selected service account.
func GetGoogleWorkloadOIDCToken(s *service.Service, ctx context.Context, subjectToken, stsAudience, serviceAccount, audience string) (string, error) {
	if subjectToken == "" || stsAudience == "" || serviceAccount == "" || audience == "" {
		return "", fmt.Errorf("Google workload identity requires a KSA token, google_sts_audience, GSA annotation and jfrog_oidc_audience")
	}
	data := url.Values{
		"grant_type":           {"urn:ietf:params:oauth:grant-type:token-exchange"},
		"audience":             {stsAudience},
		"scope":                {"https://www.googleapis.com/auth/cloud-platform"},
		"requested_token_type": {"urn:ietf:params:oauth:token-type:access_token"},
		"subject_token_type":   {"urn:ietf:params:oauth:token-type:jwt"},
		"subject_token":        {subjectToken},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, googleSTSTokenURL, strings.NewReader(data.Encode()))
	if err != nil {
		return "", fmt.Errorf("create Google STS request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := s.Client.Do(req)
	if err != nil {
		return "", fmt.Errorf("Google STS exchange: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		// Do not include response bodies: upstream errors can echo credentials.
		return "", fmt.Errorf("Google STS exchange returned status %d", resp.StatusCode)
	}
	var result GoogleTokenResult
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result); err != nil {
		return "", fmt.Errorf("invalid Google STS response")
	}
	if result.Token == "" || !strings.EqualFold(result.TokenType, "Bearer") || result.Expiration <= 0 {
		return "", fmt.Errorf("Google STS response missing a valid bearer access token")
	}
	return getServiceAccountOidcToken(s, ctx, result.Token, serviceAccount, audience)
}

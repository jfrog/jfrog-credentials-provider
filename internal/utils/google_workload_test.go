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

package utils

import "testing"

func TestGoogleWorkloadConfigValidation(t *testing.T) {
	for _, missing := range []string{"", "tokenAttributes", "audience", "google_sts_audience", "annotation", "requireServiceAccount", "jfrog_oidc_provider_name", "jfrog_oidc_audience", "google_auth_method"} {
		t.Run(missing, func(t *testing.T) {
			config := Provider{
				Name:                 "jfrog-credentials-provider",
				MatchImages:          []string{"registry.example"},
				DefaultCacheDuration: "15m",
				Env: []EnvVar{
					{Name: "artifactory_url", Value: "registry.example"},
					{Name: "google_auth_method", Value: "workload_identity"},
					{Name: "jfrog_oidc_audience", Value: "artifactory"},
					{Name: "jfrog_oidc_provider_name", Value: "google"},
					{Name: "google_sts_audience", Value: "identitynamespace:pool:provider"},
				},
				TokenAttributes: &TokenAttributes{
					ServiceAccountTokenAudience:          "pool",
					RequireServiceAccount:                true,
					RequiredServiceAccountAnnotationKeys: []string{"iam.gke.io/gcp-service-account"},
				},
			}
			for i, env := range config.Env {
				if env.Name == missing {
					config.Env[i].Value = ""
					if missing == "google_auth_method" {
						config.Env[i].Value = "typo"
					}
				}
			}
			switch missing {
			case "tokenAttributes":
				config.TokenAttributes = nil
			case "audience":
				config.TokenAttributes.ServiceAccountTokenAudience = ""
			case "annotation":
				config.TokenAttributes.RequiredServiceAccountAnnotationKeys = nil
			case "requireServiceAccount":
				config.TokenAttributes.RequireServiceAccount = false
			}
			err := ValidateJfrogProviderConfig(config, CloudProviderGoogle)
			if (err != nil) != (missing != "") {
				t.Fatalf("unexpected validation: %v", err)
			}
		})
	}
}

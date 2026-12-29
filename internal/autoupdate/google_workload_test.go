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

package autoupdate

import (
	"encoding/json"
	"jfrog-credential-provider/internal/logger"
	"jfrog-credential-provider/internal/utils"
	"testing"
)

func TestGoogleWorkloadValidationPreservesIdentity(t *testing.T) {
	for _, mode := range []string{"", "workload_identity"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("google_auth_method", mode)
			request := utils.CredentialProviderRequest{
				ServiceAccountToken:       "ksa-token",
				ServiceAccountAnnotations: map[string]string{"iam.gke.io/gcp-service-account": "workload@example.com"},
			}
			body, err := createRequestJson(&logger.Logger{}, "registry.example", request)
			if err != nil {
				t.Fatal(err)
			}
			var got utils.CredentialProviderRequest
			if err = json.Unmarshal(body, &got); err != nil {
				t.Fatal(err)
			}
			if mode == "workload_identity" {
				if got.ServiceAccountToken != request.ServiceAccountToken || got.ServiceAccountAnnotations["iam.gke.io/gcp-service-account"] != "workload@example.com" {
					t.Fatal("workload identity lost during validation")
				}
			} else if got.ServiceAccountToken != "" {
				t.Fatal("legacy validation behavior changed")
			}
		})
	}
}

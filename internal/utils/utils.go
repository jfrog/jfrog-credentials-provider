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

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"jfrog-credential-provider/internal/logger"
	"math/big"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	CloudProviderAWS               = "aws"
	CloudProviderAzure             = "azure"
	CloudProviderGoogle            = "google"
	GoogleWorkloadIdentity         = "workload_identity"
	GoogleServiceAccountAnnotation = "iam.gke.io/gcp-service-account"
)

// CredentialProviderRequest is the request sent by the kubelet.
type CredentialProviderRequest struct {
	ApiVersion                string            `json:"apiVersion"`
	Kind                      string            `json:"kind"`
	Image                     string            `json:"image"`
	ServiceAccountToken       string            `json:"serviceAccountToken"`
	ServiceAccountAnnotations map[string]string `json:"serviceAccountAnnotations"`
}

type AuthCredential struct {
	Username string `json:"username"`
	Password string `json:"password"`
}
type AuthSection struct {
	Registry map[string]AuthCredential `json:"-"`
}

// CredentialProviderResponse is the response expected by the kubelet.
type CredentialProviderResponse struct {
	ApiVersion   string      `json:"apiVersion"`
	Kind         string      `json:"kind"`
	CacheKeyType string      `json:"cacheKeyType"`
	Auth         AuthSection `json:"auth"`
}

type Provider struct {
	Name                 string           `json:"name" yaml:"name"`
	MatchImages          []string         `json:"matchImages" yaml:"matchImages"`
	DefaultCacheDuration string           `json:"defaultCacheDuration" yaml:"defaultCacheDuration"`
	APIVersion           string           `json:"apiVersion" yaml:"apiVersion"`
	Env                  []EnvVar         `json:"env,omitempty" yaml:"env,omitempty"`
	Args                 []string         `json:"args,omitempty" yaml:"args,omitempty"`
	TokenAttributes      *TokenAttributes `json:"tokenAttributes,omitempty" yaml:"tokenAttributes,omitempty"`
	// handling extra fields for the provider config
	ExtraFields map[string]interface{} `json:"-" yaml:",inline"`
}

type TokenAttributes struct {
	ServiceAccountTokenAudience          string   `json:"serviceAccountTokenAudience,omitempty" yaml:"serviceAccountTokenAudience,omitempty"`
	CacheType                            string   `json:"cacheType,omitempty" yaml:"cacheType,omitempty"`
	RequireServiceAccount                bool     `json:"requireServiceAccount" yaml:"requireServiceAccount"`
	RequiredServiceAccountAnnotationKeys []string `json:"requiredServiceAccountAnnotationKeys,omitempty" yaml:"requiredServiceAccountAnnotationKeys,omitempty"`
	OptionalServiceAccountAnnotationKeys []string `json:"optionalServiceAccountAnnotationKeys,omitempty" yaml:"optionalServiceAccountAnnotationKeys,omitempty"`
}

type EnvVar struct {
	Name  string `json:"name" yaml:"name"`
	Value string `json:"value" yaml:"value"`
}

type CredentialProviderConfig struct {
	APIVersion string     `json:"apiVersion" yaml:"apiVersion"`
	Kind       string     `json:"kind" yaml:"kind"`
	Providers  []Provider `json:"providers" yaml:"providers"`
}

type AWSEnvVariables struct {
	AWSAuthMethod                  string
	AWSRoleName                    string
	AWSExternalRoleARN             string
	AWSExternalRoleDurationSeconds int
	JFrogOIDCProviderName          string
	SecretName                     string
	ResourceServerName             string
	UserPoolName                   string
	UserPoolResourceScope          string
}

func getStructFields(s interface{}) []string {
	fields := make([]string, 0)
	t := reflect.TypeOf(s)

	if t.Kind() == reflect.Ptr {
		t = t.Elem()
	}

	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		tag := field.Tag.Get("json")
		fieldName := strings.Split(tag, ",")[0]
		if fieldName == "-" {
			continue
		}

		if fieldName == "" {
			fieldName = field.Name
		}

		fields = append(fields, fieldName)
	}
	return fields
}

func (a AuthSection) MarshalJSON() ([]byte, error) {
	// Create a map to hold our custom JSON structure
	m := map[string]interface{}{}
	// Add all registry credentials directly to the map
	for k, v := range a.Registry {
		m[k] = v
	}
	return json.Marshal(m)
}

func (a *AuthSection) UnmarshalJSON(data []byte) error {
	var m map[string]AuthCredential
	if err := json.Unmarshal(data, &m); err != nil {
		return err
	}
	a.Registry = m
	return nil
}

func (p Provider) MarshalJSON() ([]byte, error) {
	type Alias Provider

	standardBytes, err := json.Marshal((*Alias)(&p))
	if err != nil {
		return nil, err
	}

	var finalMap map[string]interface{}
	if err := json.Unmarshal(standardBytes, &finalMap); err != nil {
		return nil, err
	}
	for key, value := range p.ExtraFields {
		finalMap[key] = value
	}

	return json.Marshal(finalMap)
}

func (p *Provider) UnmarshalJSON(data []byte) error {
	type Alias Provider
	providerAliasMap := (*Alias)(p)

	if err := json.Unmarshal(data, &providerAliasMap); err != nil {
		return err
	}

	// Unmarshal the raw JSON into a map to capture everything
	var allFields map[string]interface{}
	if err := json.Unmarshal(data, &allFields); err != nil {
		return err
	}

	// Delete the known fields from the map to only keep the extra fields
	knownFields := getStructFields(p)

	for _, key := range knownFields {
		delete(allFields, key)
	}

	// Assign the remaining fields to ExtraFields
	p.ExtraFields = allFields
	return nil
}

func GetEnvs(logs *logger.Logger, key, fallback string) string {
	logs.Info("Fetching environment variable:" + key)
	if value, ok := os.LookupEnv(key); ok {
		logs.Debug("Found environment variable:" + key + "=" + value)
		return value
	}
	return fallback
}

func GetEnvsBool(logs *logger.Logger, key string, fallback bool) bool {
	valueString := GetEnvs(logs, key, "")
	if value, err := strconv.ParseBool(valueString); err == nil {
		return value
	}
	return fallback
}

func GetCurrentBinaryPath(logs *logger.Logger) string {
	currentBinaryPath, err := os.Executable()
	if err != nil {
		logs.Exit("Error getting current binary path: "+err.Error(), 1)
	}
	logs.Debug("Current binary path:" + currentBinaryPath)
	return currentBinaryPath
}

func ReadFile(filePath string, isYaml bool, v interface{}, cloudProvider string) error {
	// Read the file
	data, err := os.ReadFile(filePath)
	if err != nil {
		return fmt.Errorf("failed to read file %s: %w", filePath, err)
	}

	// Parse the file based on the format
	if isYaml {
		if err := yaml.Unmarshal(data, v); err != nil {
			return fmt.Errorf("failed to parse YAML file %s: %w", filePath, err)
		}
	} else {
		if err := json.Unmarshal(data, v); err != nil {
			return fmt.Errorf("failed to parse JSON file %s: %w", filePath, err)
		}
	}
	// Validate the parsed data
	if config, ok := v.(*CredentialProviderConfig); ok {
		if err := ValidateProviderConfig(config.Providers); err != nil {
			return fmt.Errorf("validation failed for file %s: %w", filePath, err)
		}
	} else if provider, ok := v.(*Provider); ok {
		if err := ValidateJfrogProviderConfig(*provider, cloudProvider); err != nil {
			return fmt.Errorf("validation failed for file %s: %w", filePath, err)
		}
	} else {
		return fmt.Errorf("invalid type for validation, expected CredentialProviderConfig")
	}

	return nil
}

func MergeFiles(file1, file2, outputFile string, isYaml, dryRun bool, logs *logger.Logger, cloudProvider string) error {
	// Read and parse the first file
	var config CredentialProviderConfig

	// cloudProvider is being passed to be used by the validateJfrogProviderConfig function
	if err := ReadFile(file1, isYaml, &config, cloudProvider); err != nil {
		return err
	}

	// Read and parse the second file
	var provider Provider
	if err := ReadFile(file2, isYaml, &provider, cloudProvider); err != nil {
		return err
	}

	providerExist := checkProviderExists(config.Providers, provider)
	// Add the new provider to the config
	if !providerExist {
		config.Providers = append(config.Providers, provider)
	} else {
		// Delete the existing provider with the same artifactory url
		config.Providers = slices.DeleteFunc(config.Providers, func(p Provider) bool {
			return GetEnvVarValue(p.Env, "artifactory_url") == GetEnvVarValue(provider.Env, "artifactory_url")
		})
		// Add the new provider to the config
		config.Providers = append(config.Providers, provider)
	}
	var mergedData []byte
	var err error
	if isYaml {
		mergedData, err = yaml.Marshal(&config)
	} else {
		mergedData, err = json.MarshalIndent(&config, "", "  ")
	}
	if err != nil {
		return fmt.Errorf("failed to marshal merged config: %w", err)
	}

	if dryRun {
		logs.Info("Dry run: Below config would be written to " + outputFile)
		logs.Info(string(mergedData))
		return nil
	}

	if err := os.WriteFile(outputFile, mergedData, 0644); err != nil {
		return fmt.Errorf("failed to write output file: %w", err)
	}
	logs.Info("Merged config written to " + outputFile)
	return nil
}

func checkProviderExists(providers []Provider, newProvider Provider) bool {
	for _, provider := range providers {
		if GetEnvVarValue(provider.Env, "artifactory_url") == GetEnvVarValue(newProvider.Env, "artifactory_url") {
			return true
		}
	}
	return false
}

func ValidateProviderConfig(config []Provider) error {

	for _, provider := range config {
		if provider.Name == "" || len(provider.MatchImages) == 0 || provider.DefaultCacheDuration == "" {
			return fmt.Errorf("missing required fields in provider '%s'", provider.Name)
		}
	}

	return nil
}

func ValidateJfrogProviderConfig(config Provider, cloudProvider string) error {

	if config.Name == "" || len(config.MatchImages) == 0 || config.DefaultCacheDuration == "" {
		return fmt.Errorf("missing required fields in provider : name, matchImages, or defaultCacheDuration ]")
	}

	if GetEnvVarValue(config.Env, "artifactory_url") == "" {
		return fmt.Errorf("missing required fields in provider: artifactory_url")
	}

	switch cloudProvider {
	case CloudProviderAWS:
		awsAuthMethod := GetEnvVarValue(config.Env, "aws_auth_method")
		if awsAuthMethod != "cognito_oidc" && awsAuthMethod != "assume_role" && awsAuthMethod != "assume_external_role" {
			return fmt.Errorf("aws_auth_method can only be set as cognito_oidc, assume_role or assume_external_role however the current value is: %s", awsAuthMethod)
		}

		if awsAuthMethod == "cognito_oidc" {
			if GetEnvVarValue(config.Env, "jfrog_oidc_provider_name") == "" || GetEnvVarValue(config.Env, "secret_name") == "" || GetEnvVarValue(config.Env, "user_pool_name") == "" || GetEnvVarValue(config.Env, "resource_server_name") == "" || GetEnvVarValue(config.Env, "user_pool_resource_scope") == "" {
				return fmt.Errorf("aws_auth_method as cognito_oidc has one or more missing environment variables: jfrog_oidc_provider_name, secret_name, userPoolResourceDomain, userPoolResourceScope")
			}
		}

		if awsAuthMethod == "assume_external_role" && GetEnvVarValue(config.Env, "aws_external_role_arn") == "" {
			return fmt.Errorf("aws_auth_method as assume_external_role requires aws_external_role_arn to be set")
		}

	case CloudProviderAzure:
		azureAuthMethod := GetEnvVarValue(config.Env, "azure_auth_method")
		if azureAuthMethod != "" && azureAuthMethod != "imds_direct" {
			return fmt.Errorf("azure_auth_method can only be set as imds_direct however the current value is :%s", azureAuthMethod)
		}
		if config.TokenAttributes != nil && slices.Contains(config.TokenAttributes.RequiredServiceAccountAnnotationKeys, "JFrogExchange") {
			if GetEnvVarValue(config.Env, "azure_app_audience") == "" || GetEnvVarValue(config.Env, "jfrog_oidc_provider_name") == "" {
				return fmt.Errorf("ERROR in JFrog Credentials provider, environment variables missing: azure_app_audience, jfrog_oidc_provider_name")
			}
		} else if azureAuthMethod == "imds_direct" {
			// IMDS direct flow: fetches an app-scoped access token from IMDS using the
			// app client id; no Azure AD impersonation, so no tenant id or audience.
			if GetEnvVarValue(config.Env, "azure_app_client_id") == "" || GetEnvVarValue(config.Env, "azure_nodepool_client_id") == "" || GetEnvVarValue(config.Env, "jfrog_oidc_provider_name") == "" {
				return fmt.Errorf("ERROR in JFrog Credentials provider, environment variables missing: azure_app_client_id, azure_nodepool_client_id, jfrog_oidc_provider_name")
			}
		} else if GetEnvVarValue(config.Env, "azure_app_client_id") == "" || GetEnvVarValue(config.Env, "azure_tenant_id") == "" || GetEnvVarValue(config.Env, "azure_app_audience") == "" || GetEnvVarValue(config.Env, "azure_nodepool_client_id") == "" || GetEnvVarValue(config.Env, "jfrog_oidc_provider_name") == "" {
			return fmt.Errorf("ERROR in JFrog Credentials provider, environment variables missing: azure_app_client_id, azure_tenant_id, azure_app_audience, azure_nodepool_client_id, jfrog_oidc_provider_name")
		}
	case CloudProviderGoogle:
		method := GetEnvVarValue(config.Env, "google_auth_method")
		if method != "" && method != GoogleWorkloadIdentity {
			return fmt.Errorf("google_auth_method must be workload_identity or omitted")
		}
		if method == GoogleWorkloadIdentity {
			if GetEnvVarValue(config.Env, "jfrog_oidc_provider_name") == "" || GetEnvVarValue(config.Env, "jfrog_oidc_audience") == "" {
				return fmt.Errorf("Google workload identity requires jfrog_oidc_provider_name and jfrog_oidc_audience")
			}
			if config.TokenAttributes == nil {
				return fmt.Errorf("Google workload identity requires tokenAttributes")
			}
			if GetEnvVarValue(config.Env, "google_sts_audience") == "" || config.TokenAttributes.ServiceAccountTokenAudience == "" {
				return fmt.Errorf("Google workload identity requires google_sts_audience and serviceAccountTokenAudience")
			}
			if !config.TokenAttributes.RequireServiceAccount ||
				!slices.Contains(config.TokenAttributes.RequiredServiceAccountAnnotationKeys, GoogleServiceAccountAnnotation) {
				return fmt.Errorf("Google workload identity requires a service account and the iam.gke.io/gcp-service-account annotation")
			}
			return nil
		}
		if GetEnvVarValue(config.Env, "google_service_account_email") == "" || GetEnvVarValue(config.Env, "jfrog_oidc_provider_name") == "" || GetEnvVarValue(config.Env, "jfrog_oidc_audience") == "" {
			return fmt.Errorf("ERROR in JFrog Credentials provider, environment variables missing: google_service_account_email, jfrog_oidc_provider_name, jfrog_oidc_audience")
		}
	}
	return nil
}

func GetEnvVarValue(envVars []EnvVar, name string) string {
	for _, env := range envVars {
		if env.Name == name {
			return env.Value
		}
	}
	return ""
}

func RandString(n int) string {
	const letters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	result := make([]byte, n)

	for i := range result {
		num, _ := rand.Int(rand.Reader, big.NewInt(int64(len(letters))))
		result[i] = letters[num.Int64()]
	}

	return string(result)
}

# GCP Workload Identity Federation mode

Set `providerConfig[].gcp.google_auth_method: workload_identity` to exchange the **pulling workload's** kubelet-supplied Kubernetes service account (KSA) token for a Google-signed ID token. This is a new, explicit mode. Omitting the setting preserves both existing paths in [GCP.md](./GCP.md): node identity (Option A), and direct Kubernetes-token exchange with JFrog (Option B).

```mermaid
sequenceDiagram
    participant K as Kubelet
    participant P as Credential provider
    participant S as Google STS
    participant I as IAM Credentials
    participant J as JFrog
    K->>P: Pulling workload's KSA token and annotations
    P->>S: Exchange KSA JWT using fleet trust
    S-->>P: Federated access token
    P->>I: generateIdToken for workload's authorized GSA
    I-->>P: Google-signed ID token, Artifactory audience
    P->>J: Exchange Google ID token
    J-->>P: Registry credentials
    P-->>K: Registry credentials
```

The mode never obtains node metadata credentials and never falls back to either existing mode. The target Google service account (GSA) comes from the request's `iam.gke.io/gcp-service-account` annotation, not `google_service_account_email`. IAM verifies that the federated KSA is allowed to mint an ID token for that GSA. STS access tokens are only used with IAM; JFrog receives the Google ID token. See the [STS API](https://docs.cloud.google.com/iam/docs/reference/sts/rest/v1/TopLevel/token) and [generateIdToken API](https://docs.cloud.google.com/iam/docs/reference/credentials/rest/v1/projects.serviceAccounts/generateIdToken).

## Fleet and IAM prerequisites

For Google Distributed Cloud / Anthos on VMware or bare metal, inspect the existing fleet membership:

```bash
gcloud container fleet memberships describe MEMBERSHIP_ID \
  --project=FLEET_PROJECT_ID --location=MEMBERSHIP_LOCATION \
  --format='yaml(authority)'
```

Use the returned `authority.workloadIdentityPool` and `authority.identityProvider` exactly. Do not substitute the private Kubernetes issuer URL for the identity provider. [Fleet configuration](https://docs.cloud.google.com/kubernetes-engine/fleet-management/docs/use-workload-identity)

| Setting | Value for fleet federation |
| --- | --- |
| `google_service_account_token_audience` | `WORKLOAD_IDENTITY_POOL`, typically `FLEET_PROJECT_ID.svc.id.goog` |
| `google_sts_audience` | `identitynamespace:WORKLOAD_IDENTITY_POOL:IDENTITY_PROVIDER` |
| `jfrog_oidc_audience` | Audience of the final Google ID token, e.g. `artifactory` |

Google must trust the cluster's issuer and current public signing keys. Fleet supports private issuers through uploaded JWKS; Google then validates tokens without reaching `https://kubernetes.default.svc.cluster.local`. Inspect existing registration and signing-key rotation management before changing it. [Private-issuer registration](https://docs.cloud.google.com/sdk/gcloud/reference/container/fleet/memberships/register#--has-private-issuer)

Enable the IAM Service Account Credentials API in the relevant project. Grant the intended KSA principal permission on only its target GSA:

```bash
gcloud iam service-accounts add-iam-policy-binding "$GSA_EMAIL" \
  --role=roles/iam.serviceAccountOpenIdTokenCreator \
  --member="serviceAccount:${WORKLOAD_IDENTITY_POOL}[${NAMESPACE}/${KSA}]"
```

This role supplies `iam.serviceAccounts.getOpenIdToken`; an existing `roles/iam.workloadIdentityUser` binding also supplies that permission. A node identity binding or GSA self-binding is not required for this flow. [Service account permissions](https://docs.cloud.google.com/iam/docs/service-account-permissions)

The explicit `google_auth_method=workload_identity` setting selects this flow; no `JFrogExchange` annotation is required. Annotate each **pulling workload's KSA**, not just the installer DaemonSet's service account:

```yaml
apiVersion: v1
kind: ServiceAccount
metadata:
  name: image-puller
  namespace: my-app
  annotations:
    iam.gke.io/gcp-service-account: image-puller@my-project.iam.gserviceaccount.com
```

Use distinct GSAs for distinct Artifactory permission boundaries. The Google token identifies the GSA; it does not retain the original Kubernetes namespace or Pod claims. Identical namespace/KSA names can share identity across a fleet, so account for [fleet identity sameness](https://docs.cloud.google.com/kubernetes-engine/fleet-management/docs/about-fleet-workload-identity-federation).

## Provider and Artifactory configuration

Start with [the workload identity values example](./examples/gcp-workload-identity-values.yaml). It requires `tokenAttributes.enabled: true`, the two Google audience settings above, and `jfrog_oidc_provider_name` / `jfrog_oidc_audience`. It does not require `google_service_account_email`.

The kubelet must support and enable service-account tokens for credential providers. Nodes need outbound access to `sts.googleapis.com`, `iamcredentials.googleapis.com`, and Artifactory. Keep the kubelet credential cache shorter than the registry token lifetime; the example uses 15 minutes. Its `ServiceAccount` cache scope is appropriate for GSA-based permissions shared by Pods using that KSA. [Kubelet configuration](https://kubernetes.io/docs/tasks/administer-cluster/kubelet-credential-provider/)

Create a separate JFrog OIDC provider trusting `https://accounts.google.com`, leaving any existing cluster-issuer provider available for the old mode. Map these incoming claims:

```json
{
  "iss": "https://accounts.google.com",
  "sub": "GSA_NUMERIC_UNIQUE_ID",
  "aud": "artifactory"
}
```

Obtain the numeric subject with `gcloud iam service-accounts describe "$GSA_EMAIL" --format='value(uniqueId)'`. Configure the mapping's resulting JFrog user/scope with only the required repository permissions. The provider uses `jfrog_oidc_audience` for both the Google ID token and the JFrog exchange request. [JFrog OIDC mappings](https://docs.jfrog.com/administration/docs/openid-connect-integration)

// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package config

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/wso2/aep/aep-api/internal/platform/auth/dialect"
)

// Config holds all application configuration.
// MaxCodingAgentJobTTL bounds CODING_AGENT_JOB_TTL. After a re-dispatch the
// finished Job's TTL has to run out and OpenChoreo re-create the Job (Cloud
// applies a release up to 13 min after it is requested) before the attempt
// can start, all inside delivery.CycleApplyCap (30 min from dispatch): 30 - 13
// = 17 min. A longer TTL would fail every agent-death re-dispatch
// `startup_failed:not_applied` (design/oc-job-dispatch.md).
const MaxCodingAgentJobTTL = 17 * time.Minute

// MaxCodingAgentDeadline bounds CODING_AGENT_DEADLINE and
// CODING_AGENT_VALIDATION_DEADLINE. Kubernetes sets no cap of its own; this
// one keeps a mistyped value from holding an agent slot, and spending tokens,
// for days.
const MaxCodingAgentDeadline = 12 * time.Hour

type Config struct {
	ServerHost string
	ServerPort int
	LogLevel   string

	PlatformAPI PlatformAPIConfig
	DatabaseURL string

	// DeploymentTier guards dev-only destructive migrations and seed paths.
	// The destructive BFF migrations refuse to run unless tier=dev.
	DeploymentTier string

	// PlatformResourcesEnabled gates discovery of cluster-scoped platform
	// resource types (ResourceTypeCatalog.List → OC ListClusterResourceTypes).
	// Defaults TRUE: platform resources are a core capability; deployments that
	// offer no platform-resource catalog must opt out explicitly
	// (PLATFORM_RESOURCES_ENABLED=false). Unlike AutoMergeCodingPRs (an opt-in extra that
	// defaults false), this is an opt-out. Read from PLATFORM_RESOURCES_ENABLED.
	PlatformResourcesEnabled bool

	// AutoMergeCodingPRs gates auto-merge of coding-agent pull requests: when
	// true, a coding-agent PR is squash-merged the moment it opens, removing the
	// human review gate and letting the path-based build fan-out deploy the fix
	// end-to-end without a human. Defaults FALSE (secure default): auto-merge
	// deploys UNREVIEWED agent-authored code, which is not guaranteed correct, so
	// a deployment must opt in explicitly (set it in that deployment's config,
	// e.g. docker-compose). Read from AUTO_MERGE_CODING_PRS.
	AutoMergeCodingPRs bool

	// TenantGateMode controls the central per-route tenant gate (§6.1b).
	// ENFORCE BY DEFAULT (zero-config): "enforce" 404s a path-vs-JWT org
	// mismatch (closes IDOR-1..5). Set TENANT_GATE_MODE=log to downgrade to
	// observe-only — compute the decision, emit a "would-deny" canary
	// line, and pass through. Read from TENANT_GATE_MODE; unset ⇒ enforce.
	TenantGateMode string

	// SREHandoff configures the OpenChoreo SRE agent's handoff into AE: the
	// key it authenticates with, which `aectl sre install` sets. Read from
	// SRE_HANDOFF_TOKEN (from a Secret only). Each tool call names its org,
	// which aep-api verifies against the observer's recorded alerts.
	SREHandoff SREHandoffConfig

	// TryItCallbackURL is the platform tester's OAuth callback, registered as a
	// redirect URI on every project's sign-in resource so a client that is not
	// one of the project's own components — the platform's test app — can
	// complete a sign-in there. One fixed URL for the whole platform. Empty
	// disables the registration.
	TryItCallbackURL string

	// Build watcher git_clone_failed_auth retry budget. Default 3 attempts.
	// Configurable via BUILD_AUTH_RETRY_BUDGET; tests set to 0 to force
	// exhaustion on the first auth failure.
	BuildAuthRetryBudget int

	// ThunderEnvAdminRoute picks which address admin calls to an ENVIRONMENT's
	// Thunder go to — the second identity tier, one instance per (org,
	// environment), whose binding the OpenChoreo Environment records.
	//
	//	issuer   the instance's public issuer. The only address that
	//	         works from the local docker-compose stack, where aep-api runs
	//	         outside the cluster and the binding's `*.svc.cluster.local`
	//	         admin URL resolves to nothing.
	//	binding  the in-cluster Service address the binding records. Right for an
	//	         aep-api running INSIDE the cluster, where the public hostnames do
	//	         not resolve from a pod.
	//
	// From THUNDER_ENV_ADMIN_ROUTE. Unset, it follows where this process is
	// running — `binding` in a pod (KUBERNETES_SERVICE_HOST is set), `issuer`
	// otherwise — because the wrong one of the two reaches nothing at all.
	// Anything but `binding` reads as `issuer`.
	ThunderEnvAdminRoute string

	// KubeAPI is the Kubernetes API the IDPApplication CR LIST uses.
	// Set KUBE_API_BASE_URL to the dataplane apiserver on a split-plane
	// install; otherwise the in-cluster host is used. BaseURL empty ⇒
	// sign-in wait stays unwired (local compose has no kube API).
	KubeAPI KubeAPIConfig

	// APIGatewayHost is an OVERRIDE for host:port of the API Platform gateway
	// runtime — the hop that terminates authentication for a managed API.
	// Published to a consumer of a protected sibling as `<DEP>_GATEWAY_URL` so a
	// SPA's nginx can proxy the browser's /api through it instead of straight at
	// the project Service.
	//
	// Loaded from API_GATEWAY_HOST. Empty — the normal case — derives the
	// address per (org, environment): there is one gateway per environment, and
	// the derivation lives in the projects domain beside the context-path
	// builder it must agree with (projects.APIGatewayHost). Set, it WINS for
	// every environment, which only a data plane that names its gateway
	// differently wants.
	APIGatewayHost string

	// The platform IdP: its issuer and JWKS (seeded into
	// organization_idp_profiles rows on first access), its token endpoint,
	// its token dialect and the one org it serves. Loaded from
	// PLATFORM_IDP_ISSUER, PLATFORM_IDP_JWKS_URL, PLATFORM_IDP_TOKEN_URL,
	// PLATFORM_IDP_CLAIMS_* and PLATFORM_IDP_ORG_*.
	PlatformIDP PlatformIDPDefaults

	// EnvironmentIDP describes the IdP of the apps the platform builds: the
	// one their users sign in to and their API tokens come from. It is another
	// IdP than the platform IdP. Loaded from ENVIRONMENT_IDP_*.
	EnvironmentIDP EnvironmentIDPConfig

	// AEStudio configures the per-org AE Studio data-plane Resource. Every
	// field is optional at boot (AE_STUDIO_*); Missing() names what Ensure
	// needs and lacks, so an unconfigured install fails Ensure loudly instead
	// of failing boot.
	AEStudio AEStudioConfig

	Observability ObservabilityConfig
	ServiceAuth   ServiceAuthConfig
	AgentManager  AgentManagerConfig

	// SkillsDir is the on-disk platform skill library the BFF seeds + reconciles
	// into each org's skills repo (SKILLS_DIR). It is COPY'd into the image from
	// the repo-root skills/ directory (the single authored source) — no longer
	// go:embed'd. Defaults to /app/skills (the image path); tests inject their
	// own fs.FS and never read this.
	SkillsDir string

	// AgentPlatformURL is the URL the coding-agent runner pod uses to call
	// back to the BFF (MCP, validation context). In cloud this is the
	// public/internal gateway route to app-factory-api — runner pods live in
	// the dataplane and cannot reach the control-plane ClusterIP. Locally it
	// is typically http://host.k3d.internal:9090.
	AgentPlatformURL string

	// JWKS settings for /api/v1's user-JWT verification — Thunder publishes
	// the signing key at JWKSURL; verifiers refresh on kid miss. Issuer and
	// audience configure RFC 7519 claim checks; the audience is the console
	// client's, the one client that issues user tokens for this edge.
	JWKSURL                string
	JWTAllowedIssuer       string
	JWTAllowedAudience     string
	JWTResourceMetadataURL string

	// Git-service config fields.

	GitHubRepoVisibility string

	// CredentialEncryptionKey is the base64-encoded 32-byte AES-256 key of
	// the column cipher, which seals test_users.password_sealed at rest.
	CredentialEncryptionKey string

	// SecretTargetPlane is the plane OpenChoreo's Secret API stores secret
	// values on (SECRET_TARGET_PLANE_*): its secret store is where they land.
	// Every plane of an install reads the same store, so one plane serves all.
	SecretTargetPlane SecretTargetPlaneConfig

	GitHubAppSlug string // App's URL slug; names the platform bot sender (githubBotLogin)

	// CredentialValidatorInterval is the periodic credential-validator
	// sweep interval. Default 24h.
	CredentialValidatorInterval time.Duration

	// AgentRunnerImage is the docker image the runner Job uses — ONE image
	// for BOTH task kinds (implementation and validation). Pinned at deploy
	// time, no built-in default;
	// `:latest` is OK in dev but the cloud release-binding should resolve to
	// a digest. Empty ⇒ dispatch is off and fails loudly.
	AgentRunnerImage string

	// AgentRunnerImageOpenCode is the runner image for an organization whose
	// coding-agent runtime is OpenCode: the same Dockerfile's runner-opencode
	// stage, which adds the pinned OpenCode binary on top of AgentRunnerImage's
	// layers. Pinned at deploy time like AgentRunnerImage and for the same
	// reason (no built-in default; compose defaults it to aep-runner-opencode:dev,
	// Helm reads codingAgentRunner.opencodeImage). Empty ⇒ an OpenCode cycle's
	// dispatch fails naming this setting; Claude Code orgs are unaffected.
	AgentRunnerImageOpenCode string

	// CodingAgentSettleGrace is how far apart the two "no pod" reads must be
	// before a closed coding cycle's Component is deleted (the
	// ComponentSettler). An empty resource tree can be transient, so one read
	// is never enough. Default 5m (CODING_AGENT_SETTLE_GRACE).
	CodingAgentSettleGrace time.Duration

	// ObserverLogRetention is how long the observability plane keeps pod logs.
	// A coding cycle that ended longer ago than this reports its log as
	// `expired` and is not read. Default 72h (OBSERVER_LOG_RETENTION).
	ObserverLogRetention time.Duration

	// CodingAgentJobTTL is how long a finished coding-agent Job (and its pod)
	// is kept before Kubernetes deletes it, rendered per Component as the
	// ComponentType's ttlSecondsAfterFinished. Default 600s (CODING_AGENT_JOB_TTL).
	// Once a cycle is over its binding is suspended, so the Job OpenChoreo
	// re-creates after the TTL never runs the runner again.
	CodingAgentJobTTL time.Duration

	// CodingAgentDeadline is how long a coding cycle (coding, fix, conflict)
	// may run before Kubernetes kills its pod (CODING_AGENT_DEADLINE).
	// CodingAgentValidationDeadline is the same for a validation cycle
	// (CODING_AGENT_VALIDATION_DEADLINE). Each is at most
	// MaxCodingAgentDeadline; zero (unset) is the platform default
	// (delivery.AgentDeadlines: 5h and 2h). Every other bound on an agent's
	// wall clock is derived from the two.
	CodingAgentDeadline           time.Duration
	CodingAgentValidationDeadline time.Duration

	// CodingAgentCPURequest is the CPU each coding-agent Job requests, a CPU
	// quantity ("500m", "0.25", "1") no greater than CodingAgentCPUCeiling.
	// Default 500m (CODING_AGENT_CPU_REQUEST), the ComponentType's own default;
	// lower it on a CPU-starved dataplane. Memory is not configurable.
	CodingAgentCPURequest string

	// Temporal holds the workflow-engine connection settings for the devflow
	// feature. Enabled iff HostPort is set — unset leaves aep-api fully
	// functional with the workflow endpoints answering 503.
	Temporal TemporalConfig
}

// Validate checks format/consistency invariants the per-field env readers
// can't express — e.g. an AES key must decode from base64 to exactly 32 bytes.
// Called at the end of Load; kept as a method so config_test.go can drive it
// table-style without touching the environment. Accumulates all failures.
func (c Config) Validate() error {
	var errs []string
	if key, err := base64.StdEncoding.DecodeString(c.CredentialEncryptionKey); err != nil || len(key) != 32 {
		errs = append(errs, "CREDENTIAL_ENCRYPTION_KEY must be a base64-encoded 32-byte key")
	}
	// Required config — fail fast at boot instead of soft-warning and surfacing
	// the failure later at runtime. Both planes (docker-compose + Helm) always set
	// these; an empty value means a misconfigured deployment, not a valid mode.
	if c.JWKSURL == "" {
		// Without JWKS the inbound verifier rejects every /api/ request (401);
		// there is no unsigned-claim fallback.
		errs = append(errs, "JWKS_URL is required — the inbound JWT verifier cannot start without it")
	}
	errs = append(errs, c.PlatformIDP.claimsErrors()...)
	errs = append(errs, c.PlatformIDP.singleOrgErrors()...)
	errs = append(errs, c.EnvironmentIDP.errors()...)
	if len(errs) > 0 {
		return fmt.Errorf("configuration errors:\n%s", strings.Join(errs, "\n"))
	}
	return nil
}

// KubeAPIConfig is the Kubernetes API endpoint used to LIST IDPApplication
// CRs (plain net/http — not controller-runtime). Resolved at Load:
//
//	BaseURL — KUBE_API_BASE_URL when set (dataplane apiserver on a split
//	install); else https://$KUBERNETES_SERVICE_HOST:$KUBERNETES_SERVICE_PORT
//	when both are set (Helm pods on the same cluster as the CRD).
//	BearerToken — KUBE_API_BEARER static override (not a rotating SA token).
//	TokenFile — KUBE_API_TOKEN_FILE when set; else the in-cluster SA token
//	when BaseURL is not an override. The client reads the file per request
//	so a projected rotation is picked up.
//	CAFile — KUBE_API_CA_FILE when set; else the in-cluster SA ca.crt when
//	BaseURL is not an override. An override without this file uses system
//	roots, which will not verify an EKS cluster CA.
type KubeAPIConfig struct {
	BaseURL     string
	BearerToken string
	TokenFile   string
	CAFile      string
}

// AudienceRule says what the IdP of generated apps puts in the `aud` of a
// signed-in user's token, and so which audiences the gateway pins on an API
// behind sign-in. IdPs differ here and no standard decides, so it is a
// setting of the install and no code asks which IdP it is. This is the one
// spelling of its values: the deployer (projects) acts on this type.
type AudienceRule string

const (
	// AudienceRuleResource: the IdP honours the RFC 8707 `resource` parameter
	// the web app sends, so `aud` is the project's resource-server identifier.
	// A ThunderID does this.
	AudienceRuleResource AudienceRule = "resource"
	// AudienceRuleClientID: the IdP ignores `resource` and puts the OAuth
	// client's id in `aud`, so the audiences are the ids of the project's
	// sign-in clients.
	AudienceRuleClientID AudienceRule = "client-id"
)

// ScopePrefix is what the IdP of generated apps has before each permission
// scope of a project. A project's handles stay as its security.json declares
// them (`claims:read`); a scope's name on the IdP is the project's prefix
// followed by the handle. An IdP whose scope names must be unique beyond one
// project needs a prefix. A ThunderID needs none, because a scope there
// belongs to its project's own resource server.
//
// The value is a text that holds scopePrefixProject once, the place the
// project's name goes: `{project}:` gives `notes:claims:read`. The empty value
// is no prefix. Before the project's name an install can put a label of its
// own, `ae1:{project}:`, so that two installs on one IdP do not share a name.
//
// A project's name can hold letters, digits and `-`, and can start with a
// digit. So the project's name is fenced on both sides by a character it
// cannot hold (scopePrefixBoundary): the character right after it, and the
// last character of a label before it. Without the fences two prefixes meet:
// `{project}-` gives `notes-x-claims:read` for project `notes` with the handle
// `x-claims:read` and for project `notes-x` with `claims:read`, and
// `ae{project}:` with project `1x` is `ae1{project}:` with project `x`.
//
// Set it when the install is made, before any project exists. A change on a
// running install is not supported and leaves every existing project
// refusing its users: the sign-in client's scope list is written once, when
// a project's sign-in is first provisioned (a build does not provision a
// sign-in binding that is already Ready again), and a release keeps the
// gateway policy it was cut with. Building the components again does not
// restore it.
type ScopePrefix string

// scopePrefixProject is where a ScopePrefix names the project.
const scopePrefixProject = "{project}"

// scopePrefixBoundary holds the characters that may fence the project's name
// in a ScopePrefix. A project's name is a DNS label (letters, digits and `-`),
// so none of these can be part of one. Of the four, `:` is the one an
// Asgardeo organization has been seen to accept in a scope's name.
const scopePrefixBoundary = ":/._"

// For returns the prefix of one project's scopes: the text with the project's
// name in it, or nothing when the install sets no prefix. This is the one
// place the text is expanded. The name is lowercased, as the project's
// resource-server identifier does it, so a project's name in another case
// cannot give a second spelling of one scope.
func (p ScopePrefix) For(project string) string {
	if p == "" {
		return ""
	}
	return strings.ReplaceAll(string(p), scopePrefixProject, strings.ToLower(strings.TrimSpace(project)))
}

// errors refuses a prefix that does not name the project exactly once, that
// does not fence the project's name with a boundary character on each side
// that has text, or that holds a character a scope's name may not carry
// everywhere.
func (p ScopePrefix) errors() []string {
	if p == "" {
		return nil
	}
	if strings.Count(string(p), scopePrefixProject) != 1 {
		return []string{fmt.Sprintf("ENVIRONMENT_IDP_SCOPE_PREFIX must hold %s once, got %q: a prefix two projects share makes their scopes one name on the IdP",
			scopePrefixProject, string(p))}
	}
	before, after, _ := strings.Cut(string(p), scopePrefixProject)
	if after == "" || !strings.ContainsRune(scopePrefixBoundary, rune(after[0])) {
		return []string{fmt.Sprintf("ENVIRONMENT_IDP_SCOPE_PREFIX must have one of %q right after %s, got %q: without it two projects can give one scope name",
			scopePrefixBoundary, scopePrefixProject, string(p))}
	}
	if before != "" && !strings.ContainsRune(scopePrefixBoundary, rune(before[len(before)-1])) {
		return []string{fmt.Sprintf("ENVIRONMENT_IDP_SCOPE_PREFIX must have one of %q right before %s when text comes before it, got %q: without it two installs can give one scope name",
			scopePrefixBoundary, scopePrefixProject, string(p))}
	}
	// What is left is the install's own text. It is kept to the characters
	// every IdP takes in a scope's name: a space ends a scope in a token
	// (RFC 6749 section 3.3), and a brace here is a placeholder this build
	// does not know.
	for _, r := range strings.ReplaceAll(string(p), scopePrefixProject, "") {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case strings.ContainsRune("-_.:/", r):
		default:
			return []string{fmt.Sprintf("ENVIRONMENT_IDP_SCOPE_PREFIX may hold %s, letters, digits and - _ . : / only, got %q",
				scopePrefixProject, string(p))}
		}
	}
	return nil
}

// EnvironmentObjects says who creates the objects on the IdP of generated
// apps: the sign-in clients, scopes, roles and test users. It is the install's
// setting, the same one the sign-in operator reads.
type EnvironmentObjects string

const (
	// EnvironmentObjectsThunder: AE creates them on a ThunderID it
	// administers, with the admin credential the environment's binding names.
	EnvironmentObjectsThunder EnvironmentObjects = "thunder"
	// EnvironmentObjectsImported: the IdP's admin creates them by hand. AE
	// holds no admin credential for the IdP, so it has no directory to read or
	// write there.
	EnvironmentObjectsImported EnvironmentObjects = "imported"
)

// EnvironmentIDPConfig says how the IdP of generated apps behaves, where IdPs
// differ and no standard decides.
type EnvironmentIDPConfig struct {
	// Objects is read from ENVIRONMENT_IDP_OBJECTS. Unset is
	// EnvironmentObjectsThunder.
	Objects EnvironmentObjects
	// AudienceRule is read from ENVIRONMENT_IDP_AUDIENCE_RULE. Unset is
	// AudienceRuleResource, and Load is the one place that says so: Validate
	// and the deployer both refuse a value that is not one of the two.
	AudienceRule AudienceRule
	// ScopePrefix is read from ENVIRONMENT_IDP_SCOPE_PREFIX. Unset is no
	// prefix.
	ScopePrefix ScopePrefix
}

// errors refuses a scope prefix that is not well formed (ScopePrefix.errors),
// and an objects value or an audience rule this build does not know. A rule taken for another
// would pin every API behind sign-in to an audience its tokens never carry,
// and every call would be refused with nothing in the config to say why.
func (e EnvironmentIDPConfig) errors() []string {
	errs := e.ScopePrefix.errors()
	switch e.Objects {
	case EnvironmentObjectsThunder:
		// A ThunderID honours `resource` and names a scope by its resource
		// and action: it neither puts the client id in `aud` nor issues a
		// prefixed scope, so either setting would refuse every call to an API
		// behind sign-in with nothing saying why.
		if e.AudienceRule == AudienceRuleClientID {
			errs = append(errs, fmt.Sprintf("ENVIRONMENT_IDP_AUDIENCE_RULE=%s is not possible when ENVIRONMENT_IDP_OBJECTS is %s: "+
				"a ThunderID puts the project's identifier in `aud`", AudienceRuleClientID, EnvironmentObjectsThunder))
		}
		if e.ScopePrefix != "" {
			errs = append(errs, fmt.Sprintf("ENVIRONMENT_IDP_SCOPE_PREFIX is not possible when ENVIRONMENT_IDP_OBJECTS is %s: "+
				"a ThunderID cannot issue a prefixed scope", EnvironmentObjectsThunder))
		}
	case EnvironmentObjectsImported:
		// The resource rule needs an API resource on the admin's IdP with the
		// project's identifier, and Sign-in setup's list does not ask the admin
		// to create one: every call to an API behind sign-in would be refused.
		if e.AudienceRule == AudienceRuleResource {
			errs = append(errs, fmt.Sprintf("ENVIRONMENT_IDP_AUDIENCE_RULE=%s is not possible when ENVIRONMENT_IDP_OBJECTS is %s: "+
				"the list the IdP's admin works from has no API resource for it; set %s",
				AudienceRuleResource, EnvironmentObjectsImported, AudienceRuleClientID))
		}
	default:
		errs = append(errs, fmt.Sprintf("ENVIRONMENT_IDP_OBJECTS must be %q or %q, got %q",
			EnvironmentObjectsThunder, EnvironmentObjectsImported, e.Objects))
	}
	switch e.AudienceRule {
	case AudienceRuleResource, AudienceRuleClientID:
		return errs
	}
	return append(errs, fmt.Sprintf("ENVIRONMENT_IDP_AUDIENCE_RULE must be %q or %q, got %q",
		AudienceRuleResource, AudienceRuleClientID, e.AudienceRule))
}

// PlatformIDPDefaults are the issuer + JWKS URL of the cluster's
// platform IDP, seeded into every new organization_idp_profiles row, the
// IdP's token dialect and the one org it serves.
type PlatformIDPDefaults struct {
	Issuer  string
	JWKSURL string
	// TokenURL is the IdP's token endpoint (PLATFORM_IDP_TOKEN_URL), from
	// its discovery document at install; the coding-agent dispatch mints
	// the org's publisher token against it. Empty refuses every dispatch.
	TokenURL string
	// Claims are the names and values of the IdP's own claims: the token
	// dialect every verifier reads the caller's org and caller type by
	// (PLATFORM_IDP_CLAIMS_*). The four mandatory ones have no default:
	// aep-api knows no IdP, so an install that leaves one out does not boot.
	Claims dialect.Claims
	// OrgHandle and OrgNamespace name the one org the IdP serves.
	// OrgHandle (PLATFORM_IDP_ORG_HANDLE) is the handle its tokens carry;
	// OrgNamespace (PLATFORM_IDP_ORG_NAMESPACE) is the org's OpenChoreo
	// namespace, the name aep-api knows the org by. A token declaring
	// OrgHandle is that org's and any other token is no org's
	// (dialect.OrgMapping). Both are required.
	OrgHandle    string
	OrgNamespace string
	// OrgPublisherSecret and OrgStudioSecret are the client secrets of that
	// org's two pre-created clients, aep-publisher-<org> and ae-studio-<org>
	// (PLATFORM_IDP_ORG_PUBLISHER_SECRET, PLATFORM_IDP_ORG_STUDIO_SECRET),
	// stored in the vault by whoever created the clients. aep-api stores
	// them in the org's references on GitHub connect
	// (organization.OrgClients). Both are required.
	OrgPublisherSecret string
	OrgStudioSecret    string
}

// claimsErrors checks the IdP's claim settings: the four a dialect cannot
// work without. Each message names the setting.
func (p PlatformIDPDefaults) claimsErrors() []string {
	var errs []string
	for _, s := range []struct{ name, value, why string }{
		{"PLATFORM_IDP_CLAIMS_ORG_HANDLE", p.Claims.OrgHandle, "the name of the claim that carries the caller's org handle"},
		{"PLATFORM_IDP_CLAIMS_ORG_ID", p.Claims.OrgID, "the name of the claim that carries the IdP's id of the caller's org"},
		{"PLATFORM_IDP_CLAIMS_CALLER_TYPE_CLAIM", p.Claims.CallerType, "the name of the claim that says whether a token was issued to a machine or to a user"},
		{"PLATFORM_IDP_CLAIMS_CALLER_TYPE_MACHINE", p.Claims.Machine, "the value of that claim that means a machine"},
	} {
		if strings.TrimSpace(s.value) == "" {
			errs = append(errs, s.name+" is required: "+s.why)
		}
	}
	return errs
}

// singleOrgErrors checks the settings of the one org the IdP serves. All
// four are required: without the handle and the namespace no user's token
// would resolve to the org, and without the two client secrets the org's
// coding runs and pod have no identity. The messages name the setting and
// never its value.
func (p PlatformIDPDefaults) singleOrgErrors() []string {
	settings := []struct{ name, value, why string }{
		{"PLATFORM_IDP_ORG_HANDLE", p.OrgHandle, "the org's handle in the IdP's tokens maps to the org's namespace"},
		{"PLATFORM_IDP_ORG_NAMESPACE", p.OrgNamespace, "the org's handle in the IdP's tokens maps to the org's namespace"},
		{"PLATFORM_IDP_ORG_PUBLISHER_SECRET", p.OrgPublisherSecret, "the secret of the org's pre-created publisher client (vault path aep/idp-clients/org-publisher)"},
		{"PLATFORM_IDP_ORG_STUDIO_SECRET", p.OrgStudioSecret, "the secret of the org's pre-created AE Studio client (vault path aep/idp-clients/org-studio)"},
	}
	var errs []string
	for _, s := range settings {
		if s.value == "" {
			errs = append(errs, s.name+" is required: "+s.why)
		}
	}
	return errs
}

// AEStudioConfig is the deployment-supplied input of the AE Studio Resource.
// One AE_STUDIO_* env per field; only ExtraEgress is JSON.
type AEStudioConfig struct {
	Images struct{ DesignAgent, Collab, StudioTools string }

	GatewayHost      string
	PublicScheme     string
	PublicPortSuffix string
	ListenerName     string
	ConsoleOrigins   []string

	IDP struct {
		Issuer, JWKSURL, TokenURL string
		// Claims is PlatformIDP.Claims (the same PLATFORM_IDP_CLAIMS_*): the
		// token dialect the pod reads the IdP's claims by, shipped to it as
		// AE_IDP_CLAIMS_*. The pod reads the same IdP's tokens as aep-api.
		Claims dialect.Claims
		// OrgHandle is PlatformIDP.OrgHandle (the same PLATFORM_IDP_ORG_HANDLE):
		// when set, the handle the IdP's tokens name the org by, which the
		// pod is given as its org handle in place of the namespace name.
		OrgHandle     string
		UserAudiences []string
	}

	AEPAPIBaseURL string
	// InternalClientID is aep-api's own AE-only client. The secret is not
	// needed by Ensure (the converge uses it), so Missing() ignores it and boot
	// never requires it.
	InternalClientID     string
	InternalClientSecret string

	RuntimeClassName string
	Cilium           bool
	ExtraEgress      json.RawMessage // default "[]"

	Storage struct {
		SizeLimit, EphemeralRequest string
		BudgetBytes                 int64
	}
	// CPURequest are the three app containers' CPU requests, canonical
	// quantities (AE_STUDIO_CPU_REQUEST_*), defaulting to the template's.
	CPURequest struct{ DesignAgent, Collab, StudioTools string }
	PullSecret struct{ Key, Property string }

	// WebhookRelaySeed is the HMAC key of each org's smee.io relay channel
	// (aestudio.WebhookRelayURL), resolved at Load: the text of
	// AE_STUDIO_WEBHOOK_RELAY_SEED when set, else, with
	// AE_STUDIO_WEBHOOK_RELAY_ENABLED=true, a key derived from
	// CREDENTIAL_ENCRYPTION_KEY; AE_STUDIO_WEBHOOK_RELAY_ENABLED=false forces
	// it empty (resolveWebhookRelayKey). Empty = no relay, the default. A
	// secret: never logged.
	WebhookRelaySeed []byte
	// WebhookRelayImage (AE_STUDIO_WEBHOOK_RELAY_IMAGE) is the relay
	// container's image, needed whenever the relay is on.
	WebhookRelayImage string

	// Jev is the platform's report classifier for the Issues agent.
	Jev JevConfig
}

// JevConfig is the platform's one Jev (TypeSafe) key, with which aep-api
// classifies reports for every org's Issues agent (its classify_report tool).
// APIKey (AE_STUDIO_JEV_API_KEY) is a secret: never logged, and never handed
// to an org's pod. URL (AE_STUDIO_JEV_URL) is the endpoint, "" = Jev's
// default. No APIKey: off, and every report classifies as unknown (the agent
// asks the user).
type JevConfig struct{ APIKey, URL string }

// On reports whether the key is set.
func (j JevConfig) On() bool { return j.APIKey != "" }

// Missing returns the env names Ensure needs and lacks, in a stable order.
func (c AEStudioConfig) Missing() []string {
	var missing []string
	for _, f := range []struct{ env, val string }{
		{"AE_STUDIO_IMAGE_DESIGN_AGENT", c.Images.DesignAgent},
		{"AE_STUDIO_IMAGE_COLLAB", c.Images.Collab},
		{"AE_STUDIO_IMAGE_STUDIO_TOOLS", c.Images.StudioTools},
		{"AE_STUDIO_GATEWAY_HOST", c.GatewayHost},
		{"AE_STUDIO_IDP_ISSUER", c.IDP.Issuer},
		{"AE_STUDIO_IDP_JWKS_URL", c.IDP.JWKSURL},
		{"AE_STUDIO_IDP_TOKEN_URL", c.IDP.TokenURL},
		{"AE_STUDIO_AEP_API_BASE_URL", c.AEPAPIBaseURL},
		{"AE_STUDIO_INTERNAL_CLIENT_ID", c.InternalClientID},
	} {
		if f.val == "" {
			missing = append(missing, f.env)
		}
	}
	if len(c.ConsoleOrigins) == 0 {
		missing = append(missing, "AE_STUDIO_CONSOLE_ORIGINS")
	}
	if len(c.IDP.UserAudiences) == 0 {
		missing = append(missing, "AE_STUDIO_IDP_USER_AUDIENCES")
	}
	if len(c.WebhookRelaySeed) > 0 && c.WebhookRelayImage == "" {
		missing = append(missing, "AE_STUDIO_WEBHOOK_RELAY_IMAGE")
	}
	return missing
}

// ServiceAuthConfig holds OAuth2 client_credentials settings for
// service-to-service authentication (e.g. BFF → OpenChoreo API).
type ServiceAuthConfig struct {
	TokenURL     string
	ClientID     string
	ClientSecret string
	HostHeader   string // Thunder Host header for k3d routing
}

// ObservabilityConfig holds connection settings for the OpenChoreo Observer
// service. BaseURL is optional; if empty, the BFF returns 503
// progress_unavailable on the /progress/* endpoints. There are no credentials:
// every observer read forwards the calling user's bearer, so the observer
// authorizes the person who asked.
type ObservabilityConfig struct {
	BaseURL string
}

// SecretTargetPlaneConfig names an OpenChoreo plane by kind and name.
type SecretTargetPlaneConfig struct {
	Kind string // SECRET_TARGET_PLANE_KIND, default ClusterDataPlane
	Name string // SECRET_TARGET_PLANE_NAME, default default
}

// AgentManagerConfig holds the machine credentials AEP calls Agent Manager
// with.
//
// No base URL: Agent Manager's address is per ENVIRONMENT, read from that
// environment's AI gateway binding record, because two environments may be
// governed by different Agent Managers. Only the identity is configuration.
//
// The client id must match the `amp-publisher-*` wildcard in amp-api's
// KEY_MANAGER_AUDIENCE, or its tokens are rejected as "invalid jwt" whatever
// scopes they carry. Declared in
// deployments/single-cluster/thunder-resources/92-aep-amp-publisher-client.yaml.
type AgentManagerConfig struct {
	TokenURL     string
	ClientID     string
	ClientSecret string
	// Resource is the OAuth resource indicator. Agent Manager's resource server
	// is urn:wso2:amp, and a mint that omits it can come back with no scopes.
	Resource string
	// HostHeader is the vhost the token URL is routed by — see
	// agentmanager.Config.HostHeader. Defaults to the one the service's other
	// Thunder clients already use.
	HostHeader string
}

// PlatformAPIConfig holds connection settings for the OpenChoreo platform API.
type PlatformAPIConfig struct {
	BaseURL    string
	HostHeader string
	// DataPlaneGatewayTLS says whether the DATA-PLANE gateway terminates TLS —
	// not whether this API does, and not which tier this is.
	//
	// It exists because OpenChoreo advertises a ReleaseBinding's external URLs
	// from the endpoint's SHAPE, not from what its gateway serves: a local plane
	// advertises BOTH an https and an http URL while `gateway.tls.enabled: false`
	// leaves http as its only listener. A consumer that prefers https then hands
	// out a URL nothing answers.
	//
	// It is stated rather than inferred on purpose. The tier was the obvious
	// proxy and is the wrong fact: a dev-tier plane WITH TLS would be told to
	// prefer plain http, which is the same bug mirrored. The single-cluster
	// values file (deployments/single-cluster/values-dp.yaml) is what this must
	// agree with, so the two are one edit apart.
	//
	// Defaults TRUE — every plane whose gateway fronts TLS, which is every one
	// but local dev.
	DataPlaneGatewayTLS bool
}

// TemporalConfig holds connection settings for the Temporal server that runs
// the milestone run supervisor (internal/delivery/run). HostPort empty ⇒ no
// worker starts, so a claimed version's run settles itself with a plan-failed
// reason rather than waiting for a supervisor that will never arrive.
type TemporalConfig struct {
	HostPort  string // TEMPORAL_HOSTPORT, e.g. host.docker.internal:7233
	Namespace string // TEMPORAL_NAMESPACE, default "default"
	TaskQueue string // TEMPORAL_TASKQUEUE, default "aep-devflow"
}

// Enabled reports whether the Temporal integration is configured.
func (t TemporalConfig) Enabled() bool { return t.HostPort != "" }

// SREHandoffConfig is the SRE handoff's key. It is never logged.
type SREHandoffConfig struct {
	Token string
}

// Enabled reports whether the SRE handoff is configured.
func (c SREHandoffConfig) Enabled() bool { return c.Token != "" }

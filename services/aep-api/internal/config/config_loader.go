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
	"bufio"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/wso2/aep/aep-api/internal/platform/auth/dialect"
)

type configReader struct {
	errors []error
	// webhookRelay holds the relay env Load resolves into
	// AEStudioConfig.WebhookRelaySeed once CREDENTIAL_ENCRYPTION_KEY is known
	// good; it is not configuration in its own right.
	webhookRelay struct{ flag, seed string }
}

// Load reads configuration from environment variables.
// If ENV_FILE_PATH is set, variables are loaded from that file first.
func Load() (Config, error) {
	if envFile := os.Getenv("ENV_FILE_PATH"); envFile != "" {
		if err := loadEnvFile(envFile); err != nil {
			fmt.Fprintf(os.Stderr, "warning: failed to load env file %s: %v\n", envFile, err)
		}
	}

	r := &configReader{}
	cfg := Config{
		ServerHost: r.readOptionalString("SERVER_HOST", "0.0.0.0"),
		ServerPort: r.readOptionalInt("SERVER_PORT", 8080),
		LogLevel:   r.readOptionalString("LOG_LEVEL", "info"),
		PlatformAPI: PlatformAPIConfig{
			BaseURL:    r.readRequiredString("PLATFORM_API_SERVICE_BASE_URL"),
			HostHeader: r.readOptionalString("PLATFORM_API_SERVICE_HOST", ""),
			// True unless a deployment says otherwise: preferring https is right
			// wherever the gateway actually terminates it, and a plane that does
			// not must say so (see the field's doc).
			DataPlaneGatewayTLS: r.readOptionalBool("DATA_PLANE_GATEWAY_TLS", true),
		},
		DatabaseURL:    r.databaseURL(),
		DeploymentTier: r.readOptionalString("DEPLOYMENT_TIER", "dev"),
		// Default true: core capability, opt-out (unlike other booleans here which are opt-in extras).
		PlatformResourcesEnabled: r.readOptionalBool("PLATFORM_RESOURCES_ENABLED", true),
		AutoMergeCodingPRs:       r.readOptionalBool("AUTO_MERGE_CODING_PRS", false),
		TenantGateMode:           r.readOptionalString("TENANT_GATE_MODE", "enforce"),
		SREHandoff:               r.sreHandoff(),
		TryItCallbackURL:         r.readOptionalString("TRY_IT_CALLBACK_URL", ""),
		BuildAuthRetryBudget:     r.readOptionalInt("BUILD_AUTH_RETRY_BUDGET", 3),
		SkillsDir:                r.readOptionalString("SKILLS_DIR", "/app/skills"),
		ThunderEnvAdminRoute:     r.thunderEnvAdminRoute(),
		KubeAPI:                  r.kubeAPI(),
		APIGatewayHost:           r.readOptionalString("API_GATEWAY_HOST", ""),
		EnvironmentIDP: EnvironmentIDPConfig{
			// Trimmed, and an empty value is the default: a chart value left
			// blank must not read as a third value.
			Objects: environmentObjectsOrDefault(r.readOptionalString("ENVIRONMENT_IDP_OBJECTS", "")),
			// Trimmed, and an empty value is the default too: a chart value
			// left blank must not read as a third rule.
			AudienceRule: audienceRuleOrDefault(r.readOptionalString("ENVIRONMENT_IDP_AUDIENCE_RULE", "")),
			// Trimmed: a chart value left blank is no prefix, not a prefix of
			// spaces.
			ScopePrefix: ScopePrefix(strings.TrimSpace(r.readOptionalString("ENVIRONMENT_IDP_SCOPE_PREFIX", ""))),
		},
		PlatformIDP: PlatformIDPDefaults{
			Issuer: r.readOptionalString("PLATFORM_IDP_ISSUER", "http://thunder.openchoreo.localhost:8080"),
			// The platform IdP's in-cluster JWKS. deployments/scripts/env.sh
			// (THUNDER_INTERNAL_JWKS_URL) is the source of truth for the IdP's
			// name; this default must agree with it.
			JWKSURL:  r.readOptionalString("PLATFORM_IDP_JWKS_URL", "http://platform-idp-service.platform-idp.svc.cluster.local:8090/oauth2/jwks"),
			TokenURL: r.readOptionalString("PLATFORM_IDP_TOKEN_URL", ""),
			Claims:   r.idpClaims(),
			// Trimmed: a stray space would make the handle match no token.
			OrgHandle:    strings.TrimSpace(r.readOptionalString("PLATFORM_IDP_ORG_HANDLE", "")),
			OrgNamespace: strings.TrimSpace(r.readOptionalString("PLATFORM_IDP_ORG_NAMESPACE", "")),
			// Secrets: read as given, never trimmed or logged.
			OrgPublisherSecret: r.readOptionalString("PLATFORM_IDP_ORG_PUBLISHER_SECRET", ""),
			OrgStudioSecret:    r.readOptionalString("PLATFORM_IDP_ORG_STUDIO_SECRET", ""),
		},
		AEStudio:               r.aeStudio(),
		JWKSURL:                r.readOptionalString("JWKS_URL", ""),
		JWTAllowedIssuer:       r.readOptionalString("JWT_ISSUER", ""),
		JWTAllowedAudience:     r.readOptionalString("JWT_AUDIENCE", "aep-console-client"),
		JWTResourceMetadataURL: r.readOptionalString("JWT_RESOURCE_METADATA_URL", ""),
		Observability: ObservabilityConfig{
			BaseURL: r.readOptionalString("OBSERVER_URL", r.readOptionalString("OBSERVABILITY_SERVICE_BASE_URL", "")),
		},
		AgentPlatformURL: r.readOptionalString("AGENT_PLATFORM_URL", ""),
		ServiceAuth: ServiceAuthConfig{
			TokenURL:     r.readOptionalString("SERVICE_AUTH_TOKEN_URL", ""),
			ClientID:     r.readOptionalString("SERVICE_AUTH_CLIENT_ID", ""),
			ClientSecret: r.readOptionalString("SERVICE_AUTH_CLIENT_SECRET", ""),
			HostHeader:   r.readOptionalString("SERVICE_AUTH_HOST_HEADER", ""),
		},

		// Agent Manager. Defaults match the client AEP publishes into the
		// platform IdP's bootstrap, so a local stack governs agents without any
		// .env entry; the token URL falls back to the one the rest of the
		// service already uses.
		AgentManager: AgentManagerConfig{
			TokenURL:     r.readOptionalString("AMP_TOKEN_URL", r.readOptionalString("SERVICE_AUTH_TOKEN_URL", "")),
			ClientID:     r.readOptionalString("AMP_CLIENT_ID", "amp-publisher-aep"),
			ClientSecret: r.readOptionalString("AMP_CLIENT_SECRET", "amp-publisher-aep-secret"),
			Resource:     r.readOptionalString("AMP_RESOURCE", "urn:wso2:amp"),
			HostHeader:   r.readOptionalString("AMP_TOKEN_HOST_HEADER", r.readOptionalString("SERVICE_AUTH_HOST_HEADER", "")),
		},

		// Git-service config. Uses the same env-var names git-service used so
		// existing local .env files / release-bindings keep working.
		GitHubRepoVisibility:    r.readOptionalString("GITHUB_REPO_VISIBILITY", "public"),
		CredentialEncryptionKey: r.readOptionalString("CREDENTIAL_ENCRYPTION_KEY", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="),
		SecretTargetPlane: SecretTargetPlaneConfig{
			Kind: r.readOptionalString("SECRET_TARGET_PLANE_KIND", "ClusterDataPlane"),
			Name: r.readOptionalString("SECRET_TARGET_PLANE_NAME", "default"),
		},
		GitHubAppSlug:               r.readOptionalString("GITHUB_APP_SLUG", "aep-platform"),
		CredentialValidatorInterval: r.readOptionalDuration("CREDENTIAL_VALIDATOR_INTERVAL", 24*time.Hour),

		// Temporal (devflow workflows). Enabled iff TEMPORAL_HOSTPORT is set.
		Temporal: TemporalConfig{
			HostPort:  r.readOptionalString("TEMPORAL_HOSTPORT", ""),
			Namespace: r.readOptionalString("TEMPORAL_NAMESPACE", "default"),
			TaskQueue: r.readOptionalString("TEMPORAL_TASKQUEUE", "aep-devflow"),
		},

		// Runner image + ESO CSS for per-run ExternalSecrets. There is
		// deliberately NO built-in default: the image must be pinned by the
		// deployment (Helm codingAgentRunner.image / compose AGENT_RUNNER_IMAGE)
		// so a BFF release and the runner image that serves its /internal/v1
		// callbacks deploy as a matched pair. Empty disables dispatch, which
		// fails loudly, rather than silently running an unpinned image.
		AgentRunnerImage: r.readOptionalString("AGENT_RUNNER_IMAGE", ""),
		// The OpenCode variant of the same image, pinned the same way (Helm
		// codingAgentRunner.opencodeImage / compose AGENT_RUNNER_IMAGE_OPENCODE).
		AgentRunnerImageOpenCode: r.readOptionalString("AGENT_RUNNER_IMAGE_OPENCODE", ""),
		// See Config.CodingAgentSettleGrace.
		CodingAgentSettleGrace: r.readOptionalDuration("CODING_AGENT_SETTLE_GRACE", 5*time.Minute),
		// The observability plane's log retention (3 days on Cloud).
		ObserverLogRetention: r.readOptionalDuration("OBSERVER_LOG_RETENTION", 72*time.Hour),
		// Finished cycle Jobs are deleted after this; see Config.CodingAgentJobTTL.
		CodingAgentJobTTL: r.readBoundedDuration("CODING_AGENT_JOB_TTL", 600*time.Second, MaxCodingAgentJobTTL),
		// See Config.CodingAgentDeadline. Unset is zero: the default is the
		// delivery domain's, not this loader's.
		CodingAgentDeadline:           r.readOptionalDeadline("CODING_AGENT_DEADLINE", MaxCodingAgentDeadline),
		CodingAgentValidationDeadline: r.readOptionalDeadline("CODING_AGENT_VALIDATION_DEADLINE", MaxCodingAgentDeadline),
		// See Config.CodingAgentCPURequest.
		CodingAgentCPURequest: r.readOptionalCPU("CODING_AGENT_CPU_REQUEST", "500m", CodingAgentCPUCeilingMillicores),
	}

	if len(r.errors) > 0 {
		msgs := make([]string, len(r.errors))
		for i, e := range r.errors {
			msgs[i] = e.Error()
		}
		return Config{}, fmt.Errorf("configuration errors:\n%s", strings.Join(msgs, "\n"))
	}

	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}

	// Validate proved the key decodes to 32 bytes.
	credKey, _ := base64.StdEncoding.DecodeString(cfg.CredentialEncryptionKey)
	relayKey, err := resolveWebhookRelayKey(r.webhookRelay.flag, r.webhookRelay.seed, credKey)
	if err != nil {
		return Config{}, fmt.Errorf("configuration errors:\n%w", err)
	}
	cfg.AEStudio.WebhookRelaySeed = relayKey

	return cfg, nil
}

// databaseURL builds the Postgres DSN. When DATABASE_URL is set it is used
// verbatim — convenient for local dev with a hand-written URL. Otherwise the
// URL is assembled from DB_HOST / DB_PORT / DB_USER / DB_PASSWORD / DB_NAME,
// which is the shape the platform release-binding provides. Mirrors the
// approach used by agent-manager-service.
func (r *configReader) databaseURL() string {
	if v := os.Getenv("DATABASE_URL"); v != "" {
		return v
	}
	host := r.readRequiredString("DB_HOST")
	port := r.readOptionalInt("DB_PORT", 5432)
	user := r.readRequiredString("DB_USER")
	password := r.readRequiredString("DB_PASSWORD")
	name := r.readRequiredString("DB_NAME")
	params := url.Values{}
	if mode := os.Getenv("DB_SSLMODE"); mode != "" {
		params.Set("sslmode", mode)
	}
	u := &url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(user, password),
		Host:     fmt.Sprintf("%s:%d", host, port),
		Path:     "/" + name,
		RawQuery: params.Encode(),
	}
	return u.String()
}

const (
	kubeSATokenPath = "/var/run/secrets/kubernetes.io/serviceaccount/token"
	kubeSACAPath    = "/var/run/secrets/kubernetes.io/serviceaccount/ca.crt"
)

// thunderEnvAdminRoute picks which address admin calls to an ENVIRONMENT's
// Thunder go to. The two are not interchangeable and neither works from where
// the other is right, so the wrong default is a total failure rather than a
// slower path:
//
//	outside the cluster  the binding's `*.svc.cluster.local` admin URL resolves
//	                     to nothing; only the public issuer reaches the instance
//	inside the cluster   the public `*.amp.localhost` issuers resolve to nothing
//	                     from a pod; only the in-cluster Service address does
//
// So the default follows where this process is RUNNING, read from the same
// signal kubeAPI below already trusts for that question — the API server
// coordinates the kubelet injects into every pod. An explicit
// THUNDER_ENV_ADMIN_ROUTE always wins, for a deployment that sits on neither
// side of that line.
func (r *configReader) thunderEnvAdminRoute() string {
	inCluster := os.Getenv("KUBERNETES_SERVICE_HOST") != ""
	if inCluster {
		return r.readOptionalString("THUNDER_ENV_ADMIN_ROUTE", "binding")
	}
	return r.readOptionalString("THUNDER_ENV_ADMIN_ROUTE", "issuer")
}

// kubeAPI resolves the Kubernetes API endpoint for IDPApplication CR LISTs.
// Empty BaseURL is valid (local compose) — Assemble leaves the thunder reader nil.
//
// KUBE_API_BASE_URL wins over the in-cluster apiserver. Split-plane installs
// render IDPApplication on the data-plane cluster; aep-api runs on the
// control-plane cluster, so the in-cluster host 404s the CRD. When the
// override is set, in-cluster SA token/CA are NOT used — they belong to the
// other cluster. Pair the override with KUBE_API_BEARER or KUBE_API_TOKEN_FILE
// and KUBE_API_CA_FILE.
func (r *configReader) kubeAPI() KubeAPIConfig {
	cfg := KubeAPIConfig{}
	override := os.Getenv("KUBE_API_BASE_URL")
	host := os.Getenv("KUBERNETES_SERVICE_HOST")
	port := os.Getenv("KUBERNETES_SERVICE_PORT")
	switch {
	case override != "":
		cfg.BaseURL = override
	case host != "" && port != "":
		cfg.BaseURL = "https://" + net.JoinHostPort(host, port)
	}

	if v := os.Getenv("KUBE_API_BEARER"); v != "" {
		cfg.BearerToken = v
	} else if v := os.Getenv("KUBE_API_TOKEN_FILE"); v != "" {
		cfg.TokenFile = v
	} else if override == "" {
		if _, err := os.Stat(kubeSATokenPath); err == nil {
			cfg.TokenFile = kubeSATokenPath
		}
	}

	if v := os.Getenv("KUBE_API_CA_FILE"); v != "" {
		cfg.CAFile = v
	} else if override == "" {
		if _, err := os.Stat(kubeSACAPath); err == nil {
			cfg.CAFile = kubeSACAPath
		}
	}
	return cfg
}

// aeStudio reads the optional AE_STUDIO_* set. Nothing here is required: an
// absent value is reported by AEStudioConfig.Missing at Ensure time. A
// malformed AE_STUDIO_EXTRA_EGRESS or AE_STUDIO_WEBHOOK_RELAY_ENABLED is a
// deployment typo and fails boot (the error names the key, never the value).
// The relay flag and seed are kept on the reader; Load resolves them into
// WebhookRelaySeed.
func (r *configReader) aeStudio() AEStudioConfig {
	var c AEStudioConfig
	c.Images.DesignAgent = r.readOptionalString("AE_STUDIO_IMAGE_DESIGN_AGENT", "")
	c.Images.Collab = r.readOptionalString("AE_STUDIO_IMAGE_COLLAB", "")
	c.Images.StudioTools = r.readOptionalString("AE_STUDIO_IMAGE_STUDIO_TOOLS", "")
	c.GatewayHost = r.readOptionalString("AE_STUDIO_GATEWAY_HOST", "")
	c.PublicScheme = r.readOptionalString("AE_STUDIO_PUBLIC_SCHEME", "https")
	c.PublicPortSuffix = r.readOptionalString("AE_STUDIO_PUBLIC_PORT_SUFFIX", "")
	c.ListenerName = r.readOptionalString("AE_STUDIO_LISTENER_NAME", "https")
	c.ConsoleOrigins = splitCSV(os.Getenv("AE_STUDIO_CONSOLE_ORIGINS"))
	c.IDP.Issuer = r.readOptionalString("AE_STUDIO_IDP_ISSUER", "")
	c.IDP.JWKSURL = r.readOptionalString("AE_STUDIO_IDP_JWKS_URL", "")
	c.IDP.TokenURL = r.readOptionalString("AE_STUDIO_IDP_TOKEN_URL", "")
	// The pod reads the platform IdP's tokens, by the same claims as aep-api.
	c.IDP.Claims = r.idpClaims()
	c.IDP.OrgHandle = strings.TrimSpace(r.readOptionalString("PLATFORM_IDP_ORG_HANDLE", ""))
	c.IDP.UserAudiences = splitCSV(os.Getenv("AE_STUDIO_IDP_USER_AUDIENCES"))
	c.AEPAPIBaseURL = r.readOptionalString("AE_STUDIO_AEP_API_BASE_URL", "")
	c.InternalClientID = r.readOptionalString("AE_STUDIO_INTERNAL_CLIENT_ID", "")
	c.InternalClientSecret = r.readOptionalString("AE_STUDIO_INTERNAL_CLIENT_SECRET", "")
	c.RuntimeClassName = r.readOptionalString("AE_STUDIO_RUNTIME_CLASS_NAME", "")
	c.Cilium = r.readOptionalBool("AE_STUDIO_CILIUM", false)
	c.Storage.SizeLimit = r.readOptionalString("AE_STUDIO_STORAGE_SIZE_LIMIT", "3Gi")
	c.Storage.EphemeralRequest = r.readOptionalString("AE_STUDIO_STORAGE_EPHEMERAL_REQUEST", "1Gi")
	c.Storage.BudgetBytes = r.readOptionalInt64("AE_STUDIO_STORAGE_BUDGET_BYTES", 2147483648)
	c.CPURequest.DesignAgent = r.readOptionalCPU("AE_STUDIO_CPU_REQUEST_DESIGN_AGENT", "100m", AEStudioCPURequestCeilingMillicores)
	c.CPURequest.Collab = r.readOptionalCPU("AE_STUDIO_CPU_REQUEST_COLLAB", "50m", AEStudioCPURequestCeilingMillicores)
	c.CPURequest.StudioTools = r.readOptionalCPU("AE_STUDIO_CPU_REQUEST_STUDIO_TOOLS", "100m", AEStudioCPURequestCeilingMillicores)
	c.PullSecret.Key = r.readOptionalString("AE_STUDIO_PULL_SECRET_KEY", "")
	c.PullSecret.Property = r.readOptionalString("AE_STUDIO_PULL_SECRET_PROPERTY", "")
	r.webhookRelay.flag = r.readWebhookRelayFlag()
	r.webhookRelay.seed = r.readOptionalString("AE_STUDIO_WEBHOOK_RELAY_SEED", "")
	c.WebhookRelayImage = r.readOptionalString("AE_STUDIO_WEBHOOK_RELAY_IMAGE", "")
	c.Jev.APIKey = r.readOptionalString("AE_STUDIO_JEV_API_KEY", "")
	c.Jev.URL = r.readOptionalString("AE_STUDIO_JEV_URL", "")

	egress := r.readOptionalString("AE_STUDIO_EXTRA_EGRESS", "[]")
	if !json.Valid([]byte(egress)) {
		r.errors = append(r.errors, fmt.Errorf("AE_STUDIO_EXTRA_EGRESS must be valid JSON"))
		egress = "[]"
	}
	c.ExtraEgress = json.RawMessage(egress)
	return c
}

// readWebhookRelayFlag reads AE_STUDIO_WEBHOOK_RELAY_ENABLED strictly: "",
// "true" or "false", exactly. Anything else ("True", "1", " true") is a
// typo that the lenient readOptionalBool would silently read as off, so it
// fails boot instead.
func (r *configReader) readWebhookRelayFlag() string {
	switch v := os.Getenv("AE_STUDIO_WEBHOOK_RELAY_ENABLED"); v {
	case "", webhookRelayOn, webhookRelayOff:
		return v
	default:
		r.errors = append(r.errors, fmt.Errorf(`AE_STUDIO_WEBHOOK_RELAY_ENABLED must be "true" or "false"`))
		return ""
	}
}

// splitCSV splits a comma list, trimming blanks and dropping empty items.
func splitCSV(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// minSREHandoffTokenLen is the shortest handoff key accepted. aectl generates
// 32 random bytes, hex-encoded; anything far shorter was not made by it.
const minSREHandoffTokenLen = 32

// sreHandoff reads SRE_HANDOFF_TOKEN, refusing a key too short to be one
// aectl generated.
func (r *configReader) sreHandoff() SREHandoffConfig {
	c := SREHandoffConfig{Token: r.readOptionalString("SRE_HANDOFF_TOKEN", "")}
	if c.Token != "" && len(c.Token) < minSREHandoffTokenLen {
		r.errors = append(r.errors, fmt.Errorf("SRE_HANDOFF_TOKEN must be at least %d characters", minSREHandoffTokenLen))
	}
	return c
}

func (r *configReader) readRequiredString(key string) string {
	val := os.Getenv(key)
	if val == "" {
		r.errors = append(r.errors, fmt.Errorf("%s is required", key))
	}
	return val
}

func (r *configReader) readOptionalString(key, defaultVal string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return defaultVal
}

func (r *configReader) readOptionalInt(key string, defaultVal int) int {
	val := os.Getenv(key)
	if val == "" {
		return defaultVal
	}
	n, err := strconv.Atoi(val)
	if err != nil {
		r.errors = append(r.errors, fmt.Errorf("%s must be an integer: %w", key, err))
		return defaultVal
	}
	return n
}

// readOptionalInt64 parses base-10 int64 values (byte sizes); falls back to
// defaultVal on empty input, records an error on unparseable input.
func (r *configReader) readOptionalInt64(key string, defaultVal int64) int64 {
	val := os.Getenv(key)
	if val == "" {
		return defaultVal
	}
	n, err := strconv.ParseInt(val, 10, 64)
	if err != nil {
		r.errors = append(r.errors, fmt.Errorf("%s must be an integer: %w", key, err))
		return defaultVal
	}
	return n
}

// readOptionalDuration parses time.ParseDuration values; falls back to
// defaultVal on empty input, records an error on unparseable input.
func (r *configReader) readOptionalDuration(key string, defaultVal time.Duration) time.Duration {
	val := os.Getenv(key)
	if val == "" {
		return defaultVal
	}
	d, err := time.ParseDuration(val)
	if err != nil {
		r.errors = append(r.errors, fmt.Errorf("%s: %w", key, err))
		return defaultVal
	}
	return d
}

// readBoundedDuration is readOptionalDuration with an upper bound: a longer
// duration records an error naming the key only, never the value.
func (r *configReader) readBoundedDuration(key string, defaultVal, max time.Duration) time.Duration {
	d := r.readOptionalDuration(key, defaultVal)
	if d > max {
		r.errors = append(r.errors, fmt.Errorf("%s: above the maximum of %s", key, max))
		return defaultVal
	}
	return d
}

// readOptionalDeadline returns the env's duration, zero when unset. A value
// that does not parse, is not positive, or exceeds max records an error naming
// the key only.
func (r *configReader) readOptionalDeadline(key string, max time.Duration) time.Duration {
	failed := len(r.errors)
	d := r.readBoundedDuration(key, 0, max)
	if len(r.errors) == failed && (d < 0 || (d == 0 && os.Getenv(key) != "")) {
		r.errors = append(r.errors, fmt.Errorf("%s: must be a positive duration", key))
		return 0
	}
	return d
}

// readOptionalCPU returns the env's CPU quantity in canonical form
// (CanonicalCPU), defaultVal when empty. A quantity that does not parse or exceeds maxMillicores records an
// error naming the key only, never the value.
func (r *configReader) readOptionalCPU(key, defaultVal string, maxMillicores int) string {
	val := os.Getenv(key)
	if val == "" {
		return defaultVal
	}
	m, err := ParseCPUMillicores(val)
	switch {
	case err != nil:
		r.errors = append(r.errors, fmt.Errorf("%s: %w", key, err))
		return defaultVal
	case m > maxMillicores:
		r.errors = append(r.errors, fmt.Errorf("%s: above the maximum of %dm", key, maxMillicores))
		return defaultVal
	}
	return CanonicalCPU(m)
}

func (r *configReader) readOptionalBool(key string, defaultVal bool) bool {
	val := os.Getenv(key)
	if val == "" {
		return defaultVal
	}
	return strings.EqualFold(val, "true") || val == "1"
}

func loadEnvFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.TrimSpace(parts[0])
		value := strings.Trim(strings.TrimSpace(parts[1]), `"'`)
		if os.Getenv(key) == "" {
			os.Setenv(key, value) //nolint:errcheck
		}
	}
	return scanner.Err()
}

// environmentObjectsOrDefault is the objects setting as configured, or
// EnvironmentObjectsThunder when none is. It is the only place the default is
// decided; Validate refuses any value that is not one of the two.
func environmentObjectsOrDefault(raw string) EnvironmentObjects {
	if objects := strings.TrimSpace(raw); objects != "" {
		return EnvironmentObjects(objects)
	}
	return EnvironmentObjectsThunder
}

// audienceRuleOrDefault is the audience rule as configured, or
// AudienceRuleResource when none is. It is the only place the default is
// decided; Validate refuses any value that is not a rule.
func audienceRuleOrDefault(raw string) AudienceRule {
	if rule := strings.TrimSpace(raw); rule != "" {
		return AudienceRule(rule)
	}
	return AudienceRuleResource
}

// idpClaims reads the platform IdP's claim names and values
// (PLATFORM_IDP_CLAIMS_*). Trimmed: a stray space would make a name match no
// claim. There are no defaults: Validate requires the four mandatory ones.
func (r *configReader) idpClaims() dialect.Claims {
	get := func(key string) string { return strings.TrimSpace(r.readOptionalString(key, "")) }
	return dialect.Claims{
		OrgHandle:  get("PLATFORM_IDP_CLAIMS_ORG_HANDLE"),
		OrgID:      get("PLATFORM_IDP_CLAIMS_ORG_ID"),
		OrgName:    get("PLATFORM_IDP_CLAIMS_ORG_NAME"),
		CallerType: get("PLATFORM_IDP_CLAIMS_CALLER_TYPE_CLAIM"),
		Machine:    get("PLATFORM_IDP_CLAIMS_CALLER_TYPE_MACHINE"),
		User:       get("PLATFORM_IDP_CLAIMS_CALLER_TYPE_USER"),
	}
}

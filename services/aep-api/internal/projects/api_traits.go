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

package projects

import (
	"strings"

	"github.com/wso2/aep/aep-api/internal/clients/openchoreo"
	"github.com/wso2/aep/aep-api/internal/identity"
	"github.com/wso2/aep/aep-api/internal/platform/securityspec"
	"github.com/wso2/aep/aep-api/internal/platform/validate"
	"github.com/wso2/aep/aep-api/internal/spec"
)

// The `api-configuration` trait's DESIRED STATE, as pure functions over design
// facts. Composed into a whole deployment by DesiredDeploymentFor
// (deployment_spec.go) and written by DeploymentService — this file decides
// what the trait should say, never when or whether to write it.

// -- Pure helpers ------------------------------------------------------------

// APIConfigurationInstanceName returns the canonical trait instance name for
// the component's managed endpoint. Mirrors the POC manifests' naming
// (`<componentName>-<endpointName>`) so on-cluster resources are predictable.
// The trait template uses this as the prefix for the generated Backend and
// RestApi resources (`<instanceName>-api-gw-backend`, `<instanceName>`).
//
// `endpointName` is the design.json-declared workload endpoint name; an empty
// value defaults to spec.DefaultEndpointName ("http"), preserving the prior
// `<componentName>-http` naming for components that declare no endpoint.
func APIConfigurationInstanceName(componentName, endpointName string) string {
	componentName = strings.TrimSpace(componentName)
	if componentName == "" {
		componentName = "component"
	}
	endpointName = strings.TrimSpace(endpointName)
	if endpointName == "" {
		endpointName = spec.DefaultEndpointName
	}
	return componentName + "-" + endpointName
}

// ProjectAudience is the token audience a project's sign-in APIs accept under
// the audience rule `resource`, which is every install's unless it says
// otherwise: the project's resource-server identifier, derived rather than
// read, so the deployment projection needs no directory round trip and stays
// pure. Under the rule `client-id` the audiences are read instead
// (signInAudiences).
//
// identity.ResourceServerIdentifier is the ONE authority for the string; this
// wrapper only decides when to ask for it. It PANICS on a handle that is not a
// slug — deliberately, since the result is a token audience nobody can correct
// afterwards — so a handle that has not been through the platform's boundary
// check yields no audience instead. An empty audience leaves the gateway's
// `aud` check off; it never widens one.
func ProjectAudience(orgHandle, projectHandle string) string {
	orgHandle = strings.TrimSpace(orgHandle)
	projectHandle = strings.TrimSpace(projectHandle)
	if validate.Slug(orgHandle) != nil || validate.Slug(projectHandle) != nil {
		return ""
	}
	return identity.ResourceServerIdentifier(orgHandle, projectHandle)
}

// APIConfigurationDesired is everything the `api-configuration` trait's two
// halves are rendered from. A struct rather than a parameter list because the
// halves land on different objects at different times (see DesiredDeployment)
// and a caller that gets one fact right and another wrong should read as a
// named field, not as the fourth positional bool.
type APIConfigurationDesired struct {
	// ComponentName is the k8s-shaped component name.
	ComponentName string
	// EndpointName is the design.json-declared workload endpoint the trait
	// binds to; empty defaults to spec.DefaultEndpointName.
	EndpointName string
	// Enabled is spec.ResolveAPISecurityEnabled — whether the managed API is
	// fronted by the gateway at all.
	Enabled bool
	// Pin is whose tokens this API accepts: the gateway key manager that must
	// have issued them and the audiences they may carry. The zero value pins
	// neither, which is what an API not behind end-user sign-in gets.
	Pin SignInPin
	// Operations is the projected operation table. Empty leaves the trait's own
	// default (six methods on `/*`) in place: one API-level jwt-auth and no
	// per-operation scope.
	Operations []Operation
	// ProjectScopePrefix is what the IdP of generated apps has before each of
	// this project's permission scopes (config.ScopePrefix.For), empty for
	// none. Every scope an operation asks for is written under its name on the
	// IdP, and the service is told the prefix so that the caller's scopes read
	// as the handles its contract declares.
	ProjectScopePrefix string
	// Assertion is the environment gateway's signed-assertion contract — the
	// certificate a service verifies against, the issuer it pins and the header
	// it reads. An unconfigured one turns the whole feature off for this
	// component: the gateway mints no assertion and the container is handed no
	// certificate, which is the only honest pair of answers. Handing over a
	// certificate with no assertion, or an assertion with no certificate, both
	// end as a service that believes something it cannot check.
	Assertion openchoreo.GatewayAssertion
}

// DesiredAPIConfigurationTrait returns the BFF-internal desired state for the
// `api-configuration` trait. When `Enabled` is true, the trait is attached +
// jwtAuth is enabled in the per-env config with `issuers` pinned to the pin's
// key manager (none ⇒ accept any key manager of the gateway). When `Enabled` is
// false, the function returns nil + a tombstone entry to strip any
// previously-set config.
//
// CORS omits `allowedOrigins` so the trait schema default `["*"]` applies.
//
// `configs` is keyed by trait instance name; the value is the parameters
// block that lands at `ReleaseBinding.spec.traitEnvironmentConfigs[<inst>]`.
// The shape (cors / jwtAuth) matches the trait's environmentConfigSchema.
//
// The split between the two halves is the design's, not an accident of the
// code: the OPERATION names the scope it needs (a property of the component's
// contract — one value for every environment, so a trait PARAMETER), while the
// key manager and the audiences name whose tokens count (a property of the
// environment, so a traitEnvironmentConfig). The trait template composes them.
//
// `EndpointName` is the design.json-declared workload endpoint name the trait
// binds to (it must match a key in the component's workload.yaml
// `spec.endpoints`). An empty value defaults to spec.DefaultEndpointName
// ("http"). This is the SINGLE point that decides the bound endpoint name: the
// value must match a key in the component's workload.yaml, or deploy rendering
// fails with `workload.endpoints[…]: no such key`.
func DesiredAPIConfigurationTrait(in APIConfigurationDesired) (traits []openchoreo.ComponentTrait, configs map[string]map[string]interface{}) {
	endpointName := strings.TrimSpace(in.EndpointName)
	if endpointName == "" {
		endpointName = spec.DefaultEndpointName
	}
	inst := APIConfigurationInstanceName(in.ComponentName, endpointName)
	if !in.Enabled {
		// Clear both: empty traits + empty config marks the instance for
		// removal in the OC client's merge logic.
		return nil, map[string]map[string]interface{}{
			inst: nil,
		}
	}
	parameters := map[string]interface{}{
		"endpointName": endpointName,
	}
	// The key is omitted, never emitted empty: an empty list is a RestApi that
	// declares no operation at all — every path 404s — while an absent one
	// takes the trait's `/*` default.
	if len(in.Operations) > 0 {
		parameters["operations"] = renderOperations(in.Operations, in.ProjectScopePrefix)
	}
	traits = []openchoreo.ComponentTrait{{
		InstanceName: inst,
		Kind:         "ClusterTrait",
		Name:         "api-configuration",
		Parameters:   parameters,
	}}
	keyManagers := make([]interface{}, 0, 1)
	if keyManager := strings.TrimSpace(in.Pin.KeyManager); keyManager != "" {
		keyManagers = append(keyManagers, keyManager)
	}
	audience := make([]interface{}, 0, len(in.Pin.Audiences))
	for _, aud := range in.Pin.Audiences {
		if aud = strings.TrimSpace(aud); aud != "" {
			audience = append(audience, aud)
		}
	}
	cors := map[string]interface{}{
		"enabled": true,
	}
	jwtAuth := map[string]interface{}{
		"enabled": true,
		// jwt-auth v1 takes `issuers` as the NAMES of gateway key
		// managers, not issuer URLs. Empty means "no per-RestApi
		// filter; accept a token of any key manager the gateway
		// has". An API behind end-user sign-in names the one key
		// manager of the environment's IdP.
		"issuers": keyManagers,
		// The accepted `aud` values; a token passes with any one. It
		// is the DEFAULT for every operation on this API; the trait
		// falls back to it whenever an operation names no `audiences`
		// of its own, which is every operation the projection renders
		// — one component belongs to one project, so per-operation
		// pinning would be the same list repeated on every row. The
		// per-operation override exists for a component that must mix
		// audiences; the projection renders none.
		"audience": audience,
	}
	// The caller's scopes reach the service as the IdP named them. The key is
	// left out for no prefix and never emitted empty: the trait hands the
	// service the variable only for a value that is set. It rides this block,
	// with the rest of what the environment says about a signed-in user's
	// token, and not the assertion's: a service reads the caller's scopes with
	// or without one.
	if in.ProjectScopePrefix != "" {
		jwtAuth["scopePrefix"] = in.ProjectScopePrefix
	}
	configs = map[string]map[string]interface{}{
		inst: {
			"cors":    cors,
			"jwtAuth": jwtAuth,
		},
	}
	// The gateway-signed assertion, and with it the verification half the trait
	// puts in the container's environment. Omitted rather than emitted disabled
	// when the environment publishes none: the whole config map is replaced on
	// every write, so an absent block reverts to the trait's `enabled: false`
	// default — and an explicitly disabled block carrying an empty certificate
	// would read as "configured with nothing", which is the one state the
	// trait's gate is written to keep out of a container.
	if in.Assertion.Configured() {
		backendJwt := map[string]interface{}{
			"enabled":     true,
			"certificate": in.Assertion.Certificate,
			"issuer":      in.Assertion.Issuer,
		}
		// The header is the policy's own default; emitted only when the
		// environment names one, so the trait schema stays the single place
		// that spells `x-jwt-assertion`.
		if h := strings.TrimSpace(in.Assertion.Header); h != "" {
			backendJwt["header"] = h
		}
		configs[inst]["backendJwt"] = backendJwt
	}
	return traits, configs
}

// jwtAuthPolicyName / jwtAuthPolicyVersion are the RestApi CRD's spelling, not
// the policy's own semantic version: the CRD's `version` matches `^v\d+$`, so
// `v1` is the only legal spelling even though the jwt-auth policy is 1.3.0.
const (
	jwtAuthPolicyName    = "jwt-auth"
	jwtAuthPolicyVersion = "v1"
)

// renderOperations renders the operation table into the trait's `operations`
// parameter shape.
//
// Every key below is declared in the trait's parameter schema, and that is a
// hard requirement rather than tidiness: OpenChoreo PRUNES undeclared keys
// against the schema before the template runs, silently, so a key this function
// invents does not fail — it vanishes, and the operation is served without the
// policy it was supposed to carry (api_operations_test.go asserts the rendered
// keys against the trait yaml for exactly this reason).
//
// A scope is written as the IdP names it (securityspec.ScopeName), because the
// gateway compares it with the token's own scope as a whole string.
func renderOperations(ops []Operation, projectScopePrefix string) []interface{} {
	out := make([]interface{}, 0, len(ops))
	for _, op := range ops {
		row := map[string]interface{}{
			"method": op.Method,
			"path":   op.Path,
		}
		switch op.Requirement.Kind {
		case RequirementPublic:
			// `public` suppresses jwt-auth here AND — because per-operation
			// policies only ADD to API-level ones — the API-level jwt-auth for
			// the whole API. No `policies` key: the trait omits the rendered
			// list for a public operation anyway, and an empty list here would
			// read as "policies were considered and none applied".
			row["public"] = true
		case RequirementScope:
			row["policies"] = []interface{}{jwtAuthPolicy(map[string]interface{}{
				// Exactly one handle, and `anyOf` rather than `allOf`: the
				// gateway compares scopes as WHOLE STRINGS (`claims:read-all`
				// does not imply `claims:read`), and the contract fixes one
				// handle per operation. `allOf` is left to the trait's schema
				// default — emitting an empty list would be a second way to
				// say the same nothing.
				"scopes": map[string]interface{}{
					"anyOf": []interface{}{securityspec.ScopeName(projectScopePrefix, op.Requirement.Scope)},
				},
			})}
		default:
			// Signed-in, no particular permission: a jwt-auth policy with NO
			// `scopes` param. NEVER `anyOf: [openid]` — OIDC scopes ride every
			// access token the IDP issues, so that spelling admits every
			// signed-in account in the org while looking guarded.
			row["policies"] = []interface{}{jwtAuthPolicy(nil)}
		}
		out = append(out, row)
	}
	return out
}

// jwtAuthPolicy is one per-operation policy entry. `params` carries only what
// the OPERATION knows; the trait composes the issuers, the audience and the
// fixed claimMappings around it from the environment's config.
func jwtAuthPolicy(params map[string]interface{}) map[string]interface{} {
	policy := map[string]interface{}{
		"name":    jwtAuthPolicyName,
		"version": jwtAuthPolicyVersion,
	}
	if len(params) > 0 {
		policy["params"] = params
	}
	return policy
}

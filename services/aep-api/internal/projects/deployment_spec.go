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
	"github.com/wso2/aep/aep-api/internal/clients/openchoreo"
	"github.com/wso2/aep/aep-api/internal/spec"
)

// The desired-state PROJECTION for one component's deployment: design facts in,
// the two OpenChoreo objects the platform owns out. Pure — no I/O, no clock, no
// cluster — so the whole matrix (protected / unprotected, browser / service
// caller, auto-RCA on / off, siblings present / absent) is a table test rather
// than a cluster round trip.
//
// It replaced a reconcile SERVICE. The difference is not the code, which is
// largely the same rules; it is when they run. A sync answered "what has
// drifted, and how do I repair it" AFTER OpenChoreo had already rendered and
// served the component. This answers "what should be true" BEFORE the binding
// is written at all, which is what makes the trait config and the release pin
// land in one object write — and therefore what removes the window where a
// protected API served unauthenticated because its jwtAuth config had not been
// written yet.

// DesiredDeployment is everything the platform wants true of one component,
// split by the object it lands on and therefore by WHEN it can be written.
//
// The split is forced by OpenChoreo, not chosen: a ComponentRelease freezes the
// Component's trait list at release time, so the SHAPE has to be on the
// Component CR before the build cuts the release, while the per-environment
// CONFIG can only be written once a release exists to bind. Both halves come
// out of this one function precisely because they must agree — a trait attached
// without its config does not degrade, it fails the whole ReleaseBinding
// render.
type DesiredDeployment struct {
	// Traits is the Component CR's `spec.traits` — asserted pre-build by
	// EnsureComponent.
	Traits []openchoreo.ComponentTrait
	// Binding is the ReleaseBinding — written post-build by the deploy stage.
	Binding openchoreo.ReleaseBindingDesired
	// APIOperationsProblem is why the component's OpenAPI contract could NOT be
	// projected onto the gateway's operation table, when it could not. The
	// projection then leaves the trait's `/*` default in place — every
	// operation needs a token, none needs a permission — which is the
	// pre-scopes behaviour and never wide open. It is carried out rather than
	// swallowed because the symptom (a public health check answering 401) is
	// otherwise a 401 with nothing in any log to explain it; the callers log
	// it.
	APIOperationsProblem string
	// APIOperationsNotes are the rows the projection left OUT of a table it did
	// render — today only HEAD and TRACE, which no gateway route can reach. The
	// trait is still written from the contract; these say which declared
	// operations are not in it, so a 404 for `HEAD /claims` has an explanation
	// somewhere. Empty is the normal case.
	APIOperationsNotes []string
}

// DeploymentInputs is every fact the projection needs, gathered by the caller.
// Passing them in rather than fetching them is what keeps this function pure;
// DeploymentService owns the gathering.
type DeploymentInputs struct {
	// Component is the design's own record of this component.
	Component spec.DesignComponent
	// ComponentName is the k8s-shaped name (what OpenChoreo is addressed by).
	ComponentName string
	Environment   string
	// ReleaseName is the release this deployment pins. Empty composes the
	// wiring without a pin — the shape a caller wants when it is converging an
	// already-deployed component rather than promoting a new release.
	ReleaseName string
	// SignInPin is whose tokens the pass's sign-in APIs accept: the gateway key
	// manager of the environment's IdP, and the audiences a token minted for
	// this project carries. It is the PASS's pin, resolved once; the projection
	// applies it only to a component whose API sits behind end-user sign-in,
	// and every other component is composed with no pin whatever this holds.
	// The zero value composes no pin at all, which is what a caller that
	// writes only the trait's shape passes.
	SignInPin SignInPin
	// ProjectScopePrefix is what the IdP of generated apps has before each of
	// this project's permission scopes (config.ScopePrefix.For), empty for
	// none. Like the pin, the projection applies it only to a component whose
	// API sits behind end-user sign-in. Both callers of this function pass
	// it: the operation table is written with the trait's shape, before a
	// build, and the service's copy with the binding, at deploy.
	ProjectScopePrefix string
	// GatewayAssertion is the environment gateway's signed-assertion contract,
	// read off the Environment's annotations. The zero value — an environment
	// whose gateway publishes no verification half — leaves the assertion off
	// for every component in the pass.
	GatewayAssertion openchoreo.GatewayAssertion
	// EnvVars are the user's component config (the DB is their canonical
	// record). Nil means "not managed by this write" — see
	// openchoreo.ReleaseBindingDesired.
	EnvVars []openchoreo.WorkflowEnvVarRef
	// Files are the literal files the runtime-config projection wants mounted
	// (env-config.js for a web app). Nil means "not managed by this write".
	Files []openchoreo.WorkflowFileVar
	// ComponentNamespace is the OC namespace the component's CR lives in — a
	// segment of every managed API's gateway context path.
	ComponentNamespace string
	// GatewayHostOverride pins host:port of the API gateway runtime instead of
	// deriving it from (ComponentNamespace, Environment). Empty is the normal
	// case — see APIGatewayHost in gateway_address.go.
	GatewayHostOverride string
	// ProtectedSiblings are the component-kind dependencies whose provider sits
	// behind the gateway. Each becomes a `<DEP>_GATEWAY_URL` env var so the
	// consumer can choose the authenticated lane (see gateway_address.go).
	ProtectedSiblings []ProtectedSibling
	// AutoRCADisabled turns the default "error → RCA" alert rule off for the
	// whole deployment (no SRE handoff configured), on top of a component's
	// own design opt-out. Negative so the zero value keeps the default on.
	AutoRCADisabled bool
}

// DesiredDeploymentFor projects one component's design facts onto the two
// objects the platform owns.
//
// Trait REMOVAL needs no tombstone here, unlike the emitter this replaced. The
// binding's whole `traitEnvironmentConfigs` map is authoritative when non-nil,
// so an instance the projection stops emitting is simply absent from the next
// write — where the old read-merge-write path had to carry an explicit empty
// value to mean "delete this key", and had to order that write against the
// trait-shape write to avoid leaving a trait without its config.
func DesiredDeploymentFor(in DeploymentInputs) DesiredDeployment {
	apiEnabled := spec.ResolveAPISecurityEnabled(in.Component)
	endUserSignIn := spec.ResolveEndUserSignIn(in.Component)

	// The operation table is projected ONLY for a component behind end-user
	// sign-in. A `service-required` API is called by a sibling with a token of
	// its own and its contract declares no per-operation security, so there is
	// nothing to project and the trait's `/*` default (one API-level jwt-auth)
	// stays — which is what it has always had.
	var operations []Operation
	var operationsProblem string
	var operationsNotes []string
	if apiEnabled && endUserSignIn {
		projected, err := OperationsFromSpec([]byte(in.Component.OpenAPISpec))
		if err != nil {
			operationsProblem = err.Error()
		} else {
			operations = projected.Operations
			operationsNotes = projected.Notes
		}
	}

	// CORS: omit allowedOrigins so the api-configuration trait schema default
	// ["*"] applies. Do not set cors.enabled false — that would deny all
	// origins, including curl-from-the-gateway clients.
	signIn := signInFactsFor(in, apiEnabled, endUserSignIn)
	traits, configs := DesiredAPIConfigurationTrait(APIConfigurationDesired{
		ComponentName: in.ComponentName,
		EndpointName:  in.Component.EndpointName(),
		Enabled:       apiEnabled,
		// Pinned for a sign-in component whatever the operation table does: the
		// key manager and the audience are facts about the TOKEN (the web app
		// signs in at the environment's IdP and asks for this project), not
		// about the rows.
		Pin:                signIn.pin,
		Operations:         operations,
		ProjectScopePrefix: signIn.projectScopePrefix,
		Assertion:          in.GatewayAssertion,
	})

	// Appended to the SAME slice/map: `spec.traits` is replaced wholesale on
	// write, so emitting the alert rule separately would clobber the
	// api-configuration trait rather than join it.
	if !in.AutoRCADisabled && spec.ResolveAutoRCAEnabled(in.Component) {
		rcaTraits, rcaConfigs := DesiredObservabilityAlertRuleTraits(in.ComponentName)
		traits = append(traits, rcaTraits...)
		if configs == nil {
			configs = map[string]map[string]interface{}{}
		}
		for inst, cfg := range rcaConfigs {
			configs[inst] = cfg
		}
	}

	// The gateway address for each protected sibling rides the same env field as
	// the user's own config, so it is overlaid rather than written separately.
	//
	// Only when that field is already MANAGED (non-nil). Nil means the user's env
	// could not be read on this pass, and replacing it with the platform's two
	// variables would drop configuration the platform does not own — a
	// component that loses its env is worse off than one still on the direct
	// lane, and the next converge re-attempts the overlay anyway.
	envVars := in.EnvVars
	if envVars != nil {
		envVars = mergeEnvVars(envVars,
			GatewayEnvVars(in.GatewayHostOverride, in.Environment, in.ComponentNamespace, in.ProtectedSiblings))
	}

	return DesiredDeployment{
		Traits:               traits,
		APIOperationsProblem: operationsProblem,
		APIOperationsNotes:   operationsNotes,
		Binding: openchoreo.ReleaseBindingDesired{
			ComponentName: in.ComponentName,
			Environment:   in.Environment,
			ReleaseName:   in.ReleaseName,
			State:         openchoreo.ReleaseBindingStateActive,
			// Authoritative, and non-nil even when empty: a component with no
			// traits wants an EMPTY config map, not an untouched one, or a trait
			// turned off in the design would keep its config forever.
			TraitEnvironmentConfigs: liveTraitConfigs(configs),
			Env:                     envVars,
			Files:                   in.Files,
		},
	}
}

// signInFacts are the facts about a web app's sign-in that a component's API
// carries: whose tokens it accepts (the pin) and how the IdP names the
// project's scopes (the prefix).
type signInFacts struct {
	pin                SignInPin
	projectScopePrefix string
}

// signInFactsFor decides whether the pass's sign-in facts are this
// component's.
//
// Only for a managed API behind END-USER sign-in. Those are the tokens the web
// app gets at the environment's IdP for this project, so pinning rejects a
// token of any other key manager and one minted for any other audience — the
// platform's own included — and the scopes on them carry the project's
// prefix. A `service-required` API's callers present tokens the platform does
// not mint, whose issuer, audience and scope names it therefore cannot
// assert, and pinning there would 401 every call it serves.
func signInFactsFor(in DeploymentInputs, apiEnabled, endUserSignIn bool) signInFacts {
	if !apiEnabled || !endUserSignIn {
		return signInFacts{}
	}
	return signInFacts{pin: in.SignInPin, projectScopePrefix: in.ProjectScopePrefix}
}

// liveTraitConfigs drops the instances whose parameters are empty and
// guarantees a non-nil map.
//
// The empty-value entries are how DesiredAPIConfigurationTraitWithIssuers
// signals "this instance is off" to the read-merge-write emitter that used to
// consume it. Under authoritative-replace semantics that signal is the absence
// of the key, so the entries are dropped here rather than at their source —
// which keeps that function's contract (and its tests) untouched.
func liveTraitConfigs(configs map[string]map[string]interface{}) map[string]map[string]interface{} {
	out := make(map[string]map[string]interface{}, len(configs))
	for inst, params := range configs {
		if len(params) == 0 {
			continue
		}
		out[inst] = params
	}
	return out
}

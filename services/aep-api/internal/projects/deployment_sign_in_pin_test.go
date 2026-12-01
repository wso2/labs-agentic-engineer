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

// The sign-in pin: an API behind end-user sign-in accepts a token only of the
// gateway key manager the Environment names for its IdP. The name is read per
// deploy pass, and a pass that cannot read it writes nothing.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/wso2/aep/aep-api/internal/clients/openchoreo"
	"github.com/wso2/aep/aep-api/internal/clients/openchoreo/mocks"
	"github.com/wso2/aep/aep-api/internal/config"
	"github.com/wso2/aep/aep-api/internal/delivery"
	"github.com/wso2/aep/aep-api/internal/spec"
)

// testIDPKeyManager is the key manager name the default test Environment
// publishes.
const testIDPKeyManager = "EnvIDPKeyManager"

// staticKeyManagers answers every Environment with one key manager name, or
// one error, and records which environments were asked for.
type staticKeyManagers struct {
	name  string
	err   error
	asked []string
}

func (s *staticKeyManagers) GetGatewayIDPKeyManager(_ context.Context, _, environment string) (string, error) {
	s.asked = append(s.asked, environment)
	return s.name, s.err
}

// jwtAuthOf returns the jwtAuth block a deploy wrote on a component's binding.
func jwtAuthOf(t *testing.T, binding openchoreo.ReleaseBindingDesired, component string) map[string]interface{} {
	t.Helper()
	cfg, ok := binding.TraitEnvironmentConfigs[APIConfigurationInstanceName(component, "http")]
	if !ok {
		t.Fatalf("%s's binding carries no api-configuration config: %+v", component, binding.TraitEnvironmentConfigs)
	}
	jwt, ok := cfg["jwtAuth"].(map[string]interface{})
	if !ok {
		t.Fatalf("%s's trait config carries no jwtAuth: %+v", component, cfg)
	}
	return jwt
}

func stringsOf(t *testing.T, v interface{}) []string {
	t.Helper()
	list, ok := v.([]interface{})
	if !ok {
		t.Fatalf("want a list, got %T (%v)", v, v)
	}
	out := make([]string, 0, len(list))
	for _, e := range list {
		out = append(out, fmt.Sprint(e))
	}
	return out
}

// A sign-in API is pinned to the key manager the Environment names, read for
// the environment the deploy writes into, and to the project's audience.
func TestDeploy_SignInAPIIsPinnedToTheEnvironmentsKeyManager(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		spec.DesignRootFile:          traitRootMd(),
		"components/api/design.json": endUserServiceMd("api"),
	}
	oc := ocDeployments(map[string]string{})
	svc := newTestDeploymentService(oc, traitStoreWith(files))
	keyManagers := &staticKeyManagers{name: "  ThunderKeyManager "}
	svc.SetGatewayIDPKeyManagers(keyManagers)

	if _, err := svc.Deploy(context.Background(), "acme", "proj", promoting("abc123def456", "api")); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	if len(keyManagers.asked) != 1 || keyManagers.asked[0] != testWriteTarget {
		t.Fatalf("key manager read for %v; want one read, for the write target %q", keyManagers.asked, testWriteTarget)
	}
	calls := oc.ApplyReleaseBindingCalls()
	if len(calls) != 1 {
		t.Fatalf("want one binding write, got %d", len(calls))
	}
	jwt := jwtAuthOf(t, calls[0].In, "api")
	if got := stringsOf(t, jwt["issuers"]); len(got) != 1 || got[0] != "ThunderKeyManager" {
		t.Errorf("jwtAuth.issuers = %v, want the one key manager the Environment names", got)
	}
	if got := stringsOf(t, jwt["audience"]); len(got) != 1 || got[0] != ProjectAudience("acme", "proj") {
		t.Errorf("jwtAuth.audience = %v, want the project's audience", got)
	}
}

// An API called by services carries no pin, and a design with only such APIs
// never reads the key manager: the platform does not mint those callers'
// tokens, so it can assert neither their issuer nor their audience. A broken
// read must therefore not refuse that deploy.
func TestDeploy_ServiceCalledAPIIsNotPinnedAndReadsNoKeyManager(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		spec.DesignRootFile:          traitRootMd(),
		"components/api/design.json": serviceToServiceMd("api"),
	}
	oc := ocDeployments(map[string]string{})
	svc := newTestDeploymentService(oc, traitStoreWith(files))
	keyManagers := &staticKeyManagers{err: errors.New("connection refused")}
	svc.SetGatewayIDPKeyManagers(keyManagers)

	if _, err := svc.Deploy(context.Background(), "acme", "proj", promoting("abc123def456", "api")); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	if len(keyManagers.asked) != 0 {
		t.Fatalf("key manager read %d times for a design with no sign-in API", len(keyManagers.asked))
	}
	calls := oc.ApplyReleaseBindingCalls()
	if len(calls) != 1 {
		t.Fatalf("want one binding write, got %d", len(calls))
	}
	jwt := jwtAuthOf(t, calls[0].In, "api")
	if got := stringsOf(t, jwt["issuers"]); len(got) != 0 {
		t.Errorf("jwtAuth.issuers = %v, want none on an API called by services", got)
	}
	if got := stringsOf(t, jwt["audience"]); len(got) != 0 {
		t.Errorf("jwtAuth.audience = %v, want none on an API called by services", got)
	}
}

// In a design that has both kinds, the pass's pin lands on the sign-in API
// only.
func TestDeploy_PinLandsOnTheSignInAPIOnly(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		spec.DesignRootFile:               traitRootMd(),
		"components/api/design.json":      endUserServiceMd("api"),
		"components/internal/design.json": serviceToServiceMd("internal"),
	}
	oc := ocDeployments(map[string]string{})
	svc := newTestDeploymentService(oc, traitStoreWith(files))

	if _, err := svc.Deploy(context.Background(), "acme", "proj", promoting("abc123def456", "api", "internal")); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	issuers := map[string][]string{}
	for _, call := range oc.ApplyReleaseBindingCalls() {
		for _, component := range []string{"api", "internal"} {
			if _, ok := call.In.TraitEnvironmentConfigs[APIConfigurationInstanceName(component, "http")]; ok {
				issuers[component] = stringsOf(t, jwtAuthOf(t, call.In, component)["issuers"])
			}
		}
	}
	if got := issuers["api"]; len(got) != 1 || got[0] != testIDPKeyManager {
		t.Errorf("sign-in API issuers = %v, want [%s]", got, testIDPKeyManager)
	}
	if got, ok := issuers["internal"]; !ok || len(got) != 0 {
		t.Errorf("service-called API issuers = %v (written: %v), want an empty list", got, ok)
	}
}

// A key manager that cannot be read fails the deploy closed: an unpinned API
// accepts a token of every key manager the gateway has. The error is a plain
// one, so the promote activity retries, and nothing is written in the
// meantime.
func TestDeploy_UnreadableKeyManagerFailsRetryablyAndWritesNothing(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		reader GatewayIDPKeyManagerReader
		want   string
	}{
		"the read fails":              {&staticKeyManagers{err: errors.New("connection refused")}, "connection refused"},
		"the environment names none":  {&staticKeyManagers{err: fmt.Errorf("%w: acme/default", openchoreo.ErrNoGatewayIDPKeyManager)}, "aectl platform install"},
		"the environment names blank": {&staticKeyManagers{name: "   "}, "empty"},
		"no reader is wired":          {nil, "cannot be read"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			files := map[string]string{
				spec.DesignRootFile:          traitRootMd(),
				"components/api/design.json": endUserServiceMd("api"),
			}
			oc := ocDeployments(map[string]string{})
			svc := newTestDeploymentService(oc, traitStoreWith(files))
			svc.SetGatewayIDPKeyManagers(tc.reader)

			_, err := svc.Deploy(context.Background(), "acme", "proj", promoting("abc123def456", "api"))
			if err == nil {
				t.Fatal("Deploy succeeded with no key manager to pin; want the deploy refused")
			}
			if errors.Is(err, delivery.ErrDeployPermanent) {
				t.Fatalf("Deploy error is permanent (%v); the read must be retried", err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not say %q", err, tc.want)
			}
			if n := len(oc.EnsureReleaseCalls()); n != 0 {
				t.Fatalf("%d releases cut; want none before the pin is known", n)
			}
			if n := len(oc.ApplyReleaseBindingCalls()); n != 0 {
				t.Fatalf("%d bindings written; want none (an unpinned API accepts every key manager)", n)
			}
			if n := len(oc.ApplyComponentSpecCalls()); n != 0 {
				t.Fatalf("%d component specs written; want none", n)
			}
		})
	}
}

// The pin is read before governance, so a deploy refused on it does not
// re-register the wave's agents with Agent Manager on every retry.
func TestDeploy_UnreadableKeyManagerRefusesBeforeGovernance(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		spec.DesignRootFile:          traitRootMd(),
		"components/api/design.json": endUserServiceMd("api"),
	}
	svc := newTestDeploymentService(ocDeployments(map[string]string{}), traitStoreWith(files))
	g := &stubGovernor{}
	svc.SetGovernor(g)
	svc.SetGatewayIDPKeyManagers(&staticKeyManagers{err: errors.New("connection refused")})

	if _, err := svc.Deploy(context.Background(), "acme", "proj", promoting("abc123def456", "api")); err == nil {
		t.Fatal("Deploy succeeded with an unreadable key manager; want the deploy refused")
	}
	if len(g.seen) != 0 {
		t.Fatalf("governor saw %d targets; the pin must refuse the deploy first", len(g.seen))
	}
}

// staticSignInClients answers every project with one list of client ids, or
// one error, and records which environments were asked for and which
// components it was handed.
type staticSignInClients struct {
	ids        []string
	err        error
	asked      []string
	components [][]string
}

func (s *staticSignInClients) SignInClientIDs(_ context.Context, _, _, environment string, components []spec.DesignComponent) ([]string, error) {
	s.asked = append(s.asked, environment)
	names := make([]string, 0, len(components))
	for _, c := range components {
		names = append(names, c.Name)
	}
	s.components = append(s.components, names)
	return s.ids, s.err
}

// Under the `client-id` rule the IdP puts the OAuth client's id in `aud`, so a
// sign-in API accepts the ids of the project's sign-in clients, read for the
// environment the deploy writes into, and not the project's identifier, which
// no token of that IdP carries.
func TestDeploy_ClientIDRulePinsTheSignInClients(t *testing.T) {
	t.Parallel()
	for name, ids := range map[string][]string{
		"one client":  {"aep-ns-web"},
		"two clients": {"aep-ns-admin", "aep-ns-web"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			files := map[string]string{
				spec.DesignRootFile:          traitRootMd(),
				"components/api/design.json": endUserServiceMd("api"),
			}
			oc := ocDeployments(map[string]string{})
			svc := newTestDeploymentService(oc, traitStoreWith(files))
			clients := &staticSignInClients{ids: ids}
			svc.SetSignInAudience(config.AudienceRuleClientID, clients)

			if _, err := svc.Deploy(context.Background(), "acme", "proj", promoting("abc123def456", "api")); err != nil {
				t.Fatalf("Deploy: %v", err)
			}
			if len(clients.asked) != 1 || clients.asked[0] != testWriteTarget {
				t.Fatalf("sign-in clients read for %v; want one read, for the write target %q", clients.asked, testWriteTarget)
			}
			// Handed the components of the pass's own design read, not left
			// to read the design again.
			if got := clients.components[0]; len(got) != 1 || got[0] != "api" {
				t.Fatalf("sign-in clients read over components %v; want the pass's design, [api]", got)
			}
			calls := oc.ApplyReleaseBindingCalls()
			if len(calls) != 1 {
				t.Fatalf("want one binding write, got %d", len(calls))
			}
			jwt := jwtAuthOf(t, calls[0].In, "api")
			if got := stringsOf(t, jwt["audience"]); strings.Join(got, ",") != strings.Join(ids, ",") {
				t.Errorf("jwtAuth.audience = %v, want the sign-in clients %v", got, ids)
			}
			if got := stringsOf(t, jwt["issuers"]); len(got) != 1 || got[0] != testIDPKeyManager {
				t.Errorf("jwtAuth.issuers = %v, want the key manager whatever the rule", got)
			}
		})
	}
}

// Under `client-id` the audience is READ, so it can be missing, and a sign-in
// API with no audience would accept a token minted for any client of the IdP,
// another project's included. The deploy is refused, retryably, and writes
// nothing.
func TestDeploy_ClientIDRuleWithoutAClientFailsRetryablyAndWritesNothing(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		rule    config.AudienceRule
		clients SignInClientReader
		want    string
	}{
		"the read fails":       {config.AudienceRuleClientID, &staticSignInClients{err: errors.New("binding has not resolved yet")}, "has not resolved yet"},
		"the project has none": {config.AudienceRuleClientID, &staticSignInClients{}, "no sign-in client"},
		"only blank ids":       {config.AudienceRuleClientID, &staticSignInClients{ids: []string{"", "  "}}, "no sign-in client"},
		"no reader is wired":   {config.AudienceRuleClientID, nil, "cannot be read"},
		// A deployer nobody gave a rule to, or one given a value the config
		// would have refused, must not guess: both refuse.
		"no rule is set":      {"", &staticSignInClients{ids: []string{"x"}}, "no known audience rule"},
		"the rule is unknown": {config.AudienceRule("client_id"), &staticSignInClients{ids: []string{"x"}}, "no known audience rule"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			files := map[string]string{
				spec.DesignRootFile:          traitRootMd(),
				"components/api/design.json": endUserServiceMd("api"),
			}
			oc := ocDeployments(map[string]string{})
			svc := newTestDeploymentService(oc, traitStoreWith(files))
			svc.SetSignInAudience(tc.rule, tc.clients)

			_, err := svc.Deploy(context.Background(), "acme", "proj", promoting("abc123def456", "api"))
			if err == nil {
				t.Fatal("Deploy succeeded with no audience to pin; want the deploy refused")
			}
			if errors.Is(err, delivery.ErrDeployPermanent) {
				t.Fatalf("Deploy error is permanent (%v); the read must be retried", err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not say %q", err, tc.want)
			}
			if n := len(oc.EnsureReleaseCalls()) + len(oc.ApplyReleaseBindingCalls()) + len(oc.ApplyComponentSpecCalls()); n != 0 {
				t.Fatalf("%d OpenChoreo writes; want none", n)
			}
		})
	}
}

// The default rule reads no client: the audience is the project's own
// identifier, derived, so a reader that cannot answer does not matter.
func TestDeploy_ResourceRuleReadsNoSignInClient(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		spec.DesignRootFile:          traitRootMd(),
		"components/api/design.json": endUserServiceMd("api"),
	}
	oc := ocDeployments(map[string]string{})
	svc := newTestDeploymentService(oc, traitStoreWith(files))
	clients := &staticSignInClients{err: errors.New("connection refused")}
	svc.SetSignInAudience(config.AudienceRuleResource, clients)

	if _, err := svc.Deploy(context.Background(), "acme", "proj", promoting("abc123def456", "api")); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	if len(clients.asked) != 0 {
		t.Fatalf("sign-in clients read %d times under the resource rule", len(clients.asked))
	}
	jwt := jwtAuthOf(t, oc.ApplyReleaseBindingCalls()[0].In, "api")
	if got := stringsOf(t, jwt["audience"]); len(got) != 1 || got[0] != ProjectAudience("acme", "proj") {
		t.Errorf("jwtAuth.audience = %v, want the project's audience", got)
	}
}

// convergingOC is an OpenChoreo whose one component already has a live
// binding, which is the only kind a converge pass writes.
func convergingOC() *mocks.ComponentClientMock {
	oc := ocDeployments(map[string]string{})
	oc.GetReleaseBindingStatusFunc = func(context.Context, string, string, string, string) (*openchoreo.ReleaseBindingSummary, error) {
		return &openchoreo.ReleaseBindingSummary{ReadyStatus: "True"}, nil
	}
	return oc
}

// The pin reaches an app that is already deployed with no new build: a
// converge pass composes the live binding again, through the same pin.
func TestConverge_PinsALiveSignInAPI(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		spec.DesignRootFile:          traitRootMd(),
		"components/api/design.json": endUserServiceMd("api"),
	}
	oc := convergingOC()
	svc := newTestDeploymentService(oc, traitStoreWith(files))
	keyManagers := &staticKeyManagers{name: "ThunderKeyManager"}
	svc.SetGatewayIDPKeyManagers(keyManagers)

	if err := svc.Converge(context.Background(), "acme", "proj", []string{"api"}); err != nil {
		t.Fatalf("Converge: %v", err)
	}
	calls := oc.ApplyReleaseBindingCalls()
	if len(calls) != 1 {
		t.Fatalf("want one binding write, got %d", len(calls))
	}
	jwt := jwtAuthOf(t, calls[0].In, "api")
	if got := stringsOf(t, jwt["issuers"]); len(got) != 1 || got[0] != "ThunderKeyManager" {
		t.Errorf("jwtAuth.issuers = %v, want the key manager on the converged binding", got)
	}
	if got := stringsOf(t, jwt["audience"]); len(got) != 1 || got[0] != ProjectAudience("acme", "proj") {
		t.Errorf("jwtAuth.audience = %v, want the project's audience", got)
	}
}

// A converge pass that cannot read the pin writes nothing either: it must not
// replace a pinned live binding with an unpinned one.
func TestConverge_UnreadableKeyManagerWritesNothing(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		spec.DesignRootFile:          traitRootMd(),
		"components/api/design.json": endUserServiceMd("api"),
	}
	oc := convergingOC()
	svc := newTestDeploymentService(oc, traitStoreWith(files))
	svc.SetGatewayIDPKeyManagers(&staticKeyManagers{err: errors.New("connection refused")})

	if err := svc.Converge(context.Background(), "acme", "proj", []string{"api"}); err == nil {
		t.Fatal("Converge succeeded with an unreadable key manager; want it refused")
	}
	if n := len(oc.ApplyReleaseBindingCalls()); n != 0 {
		t.Fatalf("%d bindings written; want none", n)
	}
}

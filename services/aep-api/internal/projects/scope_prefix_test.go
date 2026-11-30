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

// The scope prefix: on an IdP that needs scope names unique beyond one
// project, a scope is named there as the project's prefix followed by its
// handle. The install's one value has two writers in this package, and they
// must agree: the component service writes each operation's scope with the
// trait's shape, and the deployer tells the service the prefix on the binding.

import (
	"context"
	"testing"

	"github.com/wso2/aep/aep-api/internal/clients/openchoreo"
	ocmocks "github.com/wso2/aep/aep-api/internal/clients/openchoreo/mocks"
	"github.com/wso2/aep/aep-api/internal/config"
	"github.com/wso2/aep/aep-api/internal/gen"
	"github.com/wso2/aep/aep-api/internal/sourcecontrol"
	"github.com/wso2/aep/aep-api/internal/spec"
	"github.com/wso2/aep/aep-api/internal/spec/artifactstest"
)

// A deploy tells a service behind sign-in the project's prefix, with the
// project's name in it, and tells a service called by services nothing. The
// test Environment publishes no gateway assertion: the prefix does not depend
// on one.
func TestDeploy_ScopePrefixIsToldToTheSignInServiceOnly(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		spec.DesignRootFile:             traitRootMd(),
		"components/api/design.json":    endUserServiceMd("api"),
		"components/worker/design.json": serviceToServiceMd("worker"),
	}
	oc := ocDeployments(map[string]string{})
	svc := newTestDeploymentService(oc, traitStoreWith(files))
	svc.SetScopePrefix(config.ScopePrefix("ae1:{project}:"))

	if _, err := svc.Deploy(context.Background(), "acme", "proj", promoting("abc123def456", "api", "worker")); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	byComponent := map[string]openchoreo.ReleaseBindingDesired{}
	for _, call := range oc.ApplyReleaseBindingCalls() {
		byComponent[call.In.ComponentName] = call.In
	}
	if len(byComponent) != 2 {
		t.Fatalf("want a binding write per component, got %d", len(byComponent))
	}
	if got := jwtAuthOf(t, byComponent["api"], "api")["scopePrefix"]; got != "ae1:proj:" {
		t.Errorf("api: jwtAuth.scopePrefix = %#v, want %q", got, "ae1:proj:")
	}
	if got, set := jwtAuthOf(t, byComponent["worker"], "worker")["scopePrefix"]; set {
		t.Errorf("worker: jwtAuth.scopePrefix = %#v, want none for an API called by services", got)
	}
}

// An install with no prefix writes no key for it.
func TestDeploy_NoScopePrefixWritesNoKey(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		spec.DesignRootFile:          traitRootMd(),
		"components/api/design.json": endUserServiceMd("api"),
	}
	oc := ocDeployments(map[string]string{})
	svc := newTestDeploymentService(oc, traitStoreWith(files))

	if _, err := svc.Deploy(context.Background(), "acme", "proj", promoting("abc123def456", "api")); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	calls := oc.ApplyReleaseBindingCalls()
	if len(calls) != 1 {
		t.Fatalf("want one binding write, got %d", len(calls))
	}
	if got, set := jwtAuthOf(t, calls[0].In, "api")["scopePrefix"]; set {
		t.Fatalf("jwtAuth.scopePrefix = %#v, want the key left out", got)
	}
}

// The Component's operation table names each scope as the IdP does. It is
// written here, before a build cuts the release that freezes it, so a prefix
// that reached only the deployer would leave the gateway asking for a scope
// no token carries.
func TestEnsureComponent_OperationScopesCarryTheScopePrefix(t *testing.T) {
	contract := fixtureSpec(t, "expense-tracker/expense-api.openapi.yaml")
	for name, tc := range map[string]struct {
		prefix config.ScopePrefix
		want   string
	}{
		"a prefix with the project in it": {"ae1:{project}:", "ae1:widgets:"},
		"no prefix":                       {"", ""},
	} {
		t.Run(name, func(t *testing.T) {
			var captured *openchoreo.ComponentSpecDesired
			oc := &ocmocks.ComponentClientMock{
				CreateComponentFunc: func(_ context.Context, _, _ string, req *openchoreo.CreateComponentRequest) (*gen.Component, error) {
					return &gen.Component{Name: req.Name}, nil
				},
				ApplyComponentSpecFunc: func(_ context.Context, _, _, _ string, d openchoreo.ComponentSpecDesired) error {
					captured = &d
					return nil
				},
			}
			files := map[string]string{
				spec.DesignRootFile:                   "# Overview\n",
				"components/expense-api/design.json":  endUserServiceMd("expense-api"),
				"components/expense-api/openapi.yaml": string(contract),
			}
			store := spec.NewArtifactStore(&artifactstest.FakeArtifactService{
				ListDesignFilesFunc: func(context.Context, string, string) (map[string]string, error) { return files, nil },
			})
			repo := &sourcecontrol.GitRepository{RepoURL: "https://github.com/acme/widgets", DefaultBranch: "main"}
			svc := NewComponentService(oc, store, ensureRepoSvc{repo: repo}, nil, nil, nil)
			setter, ok := svc.(ScopePrefixSetter)
			if !ok {
				t.Fatal("the component service must take the install's scope prefix (ScopePrefixSetter)")
			}
			setter.SetScopePrefix(tc.prefix)

			if err := svc.EnsureComponent(context.Background(), "acme", "widgets", "expense-api"); err != nil {
				t.Fatalf("EnsureComponent: %v", err)
			}
			var ops []interface{}
			for _, tr := range captured.Traits {
				if tr.Name == "api-configuration" {
					ops, _ = tr.Parameters["operations"].([]interface{})
				}
			}
			bare := scopesRequired(t, renderedOperations(t, "expense-tracker/expense-api.openapi.yaml"))
			got := scopesRequired(t, ops)
			if len(bare) == 0 || len(got) != len(bare) {
				t.Fatalf("%d scoped operations written, the contract has %d", len(got), len(bare))
			}
			for i, handle := range bare {
				if got[i] != tc.want+handle {
					t.Fatalf("operation scope = %q, want %q", got[i], tc.want+handle)
				}
			}
		})
	}
}

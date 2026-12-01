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

package provisioning

// sign_in_clients.go — a project's sign-in OAuth clients, read off the
// bindings of its sign-in resources.
//
// Two readers with opposite contracts share the one walk that finds those
// resources. SignInCoordinates is best effort: it tells a person (the roles
// gate's ticket, the roles panel) which client to sign in with, and a missing
// answer is one line less. SignInClientIDs is strict: a deploy pins an API's
// accepted token audience to what it returns, and a missing id is a signed-in
// user the gateway refuses.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"

	"github.com/wso2/aep/aep-api/internal/platform/ocname"
	"github.com/wso2/aep/aep-api/internal/spec"
)

// SignInClient is a project's sign-in as a client outside it performs it: the
// OAuth client to sign in AS, the resource server the token is minted for, and
// the issuer that mints it — the sign-in resource's binding outputs
// (`client_id` / `resource` / `issuer`). Zero when the project declares no
// sign-in resource or its binding has not resolved.
type SignInClient struct {
	ClientID string
	Resource string
	Issuer   string
	// Scopes are the scopes the client asks for, each under its name on the
	// IdP, as the binding publishes them.
	Scopes []string
}

// SignInCoordinates reads the project's SignInClient off the same resolved
// binding the runtime reads `<DEP>_CLIENT_ID` from. The roles gate publishes
// the client id; the roles panel publishes all three for the test app.
//
// BEST EFFORT, by design. Every step is a reason to have no client rather than
// a failure: a project may declare no sign-in resource at all, the marker
// catalog may be unreachable, and a binding resolves asynchronously. None of
// those make the published logins wrong — they make the ticket one line
// shorter — and failing the build over a missing convenience would take down
// projects that never sign anybody in.
//
// The dependency is found by its marker (signInDependencyNames). A project
// usually has one such resource — every protected component shares it by
// declaring the same dependency name — and this read answers with the first.
// SignInClientIDs is the read for a caller that needs every one.
//
// The binding lives in the project's write target; an unresolvable one is one
// more reason to have no client (readTarget logs it).
func (s *Service) SignInCoordinates(ctx context.Context, orgID, projectID string) SignInClient {
	if s == nil || s.design == nil || s.bindings == nil || s.markers == nil {
		return SignInClient{}
	}
	components, err := s.design.ReadDesignComponents(ctx, orgID, projectID)
	if err != nil {
		slog.DebugContext(ctx, "roles gate: no design to find the sign-in client on",
			"project", projectID, "error", err)
		return SignInClient{}
	}
	names, err := s.signInDependencyNames(ctx, components)
	if err != nil {
		slog.DebugContext(ctx, "roles gate: the sign-in client cannot be found",
			"project", projectID, "error", err)
		return SignInClient{}
	}
	if len(names) == 0 {
		return SignInClient{}
	}
	// Resolved only now, so a project that signs nobody in costs no pipeline
	// read.
	env := s.readTarget(ctx, orgID, projectID, "")
	if env == "" {
		return SignInClient{}
	}
	outputs, err := s.signInBindingOutputs(ctx, orgID, projectID, names[0], env)
	if err != nil {
		slog.DebugContext(ctx, "roles gate: the sign-in resource's binding is not readable yet",
			"project", projectID, "error", err)
		return SignInClient{}
	}
	return SignInClient{
		ClientID: outputs["client_id"],
		Resource: outputs["resource"],
		Issuer:   outputs["issuer"],
		Scopes:   strings.Fields(outputs["scopes"]),
	}
}

// SignInClientIDs returns the OAuth client id of every sign-in resource that
// components declare, as its binding in environment publishes it: each once,
// sorted. Components that declare none have none.
//
// The caller passes the design's components rather than this read fetching
// the design itself: a deploy pass reads the design once, and the clients it
// pins must be those of the design it composes the components from. A second
// read could land on a later commit.
//
// STRICT, unlike SignInCoordinates. Its caller pins an API's accepted token
// audience to these ids, and an id left out is a signed-in user refused, so
// every step that cannot answer is an error: the marker catalog unreadable, a
// binding unreadable or not resolved, a binding that publishes no client id.
func (s *Service) SignInClientIDs(ctx context.Context, orgID, projectID, environment string, components []spec.DesignComponent) ([]string, error) {
	if s == nil || s.bindings == nil || s.markers == nil {
		return nil, errors.New("sign-in clients: the bindings or the marker catalog is not wired")
	}
	names, err := s.signInDependencyNames(ctx, components)
	if err != nil {
		return nil, fmt.Errorf("sign-in clients of %s: %w", projectID, err)
	}
	seen := map[string]bool{}
	ids := make([]string, 0, len(names))
	for _, dep := range names {
		outputs, err := s.signInBindingOutputs(ctx, orgID, projectID, dep, environment)
		if err != nil {
			return nil, fmt.Errorf("sign-in clients of %s: %w", projectID, err)
		}
		id := strings.TrimSpace(outputs["client_id"])
		if id == "" {
			return nil, fmt.Errorf("sign-in clients of %s: binding %s publishes no client_id",
				projectID, ocname.ExternalResourceBindingName(projectID, dep, environment))
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids, nil
}

// signInBindingOutputs returns the outputs the binding of one sign-in resource
// publishes in one environment, by name. An unreadable binding, or one that
// has not resolved, is an error naming the binding; each caller decides what
// that error means for it.
func (s *Service) signInBindingOutputs(ctx context.Context, orgID, projectID, dependency, environment string) (map[string]string, error) {
	name := ocname.ExternalResourceBindingName(projectID, dependency, environment)
	binding, err := s.bindings.GetBinding(ctx, orgID, name)
	if err != nil {
		return nil, fmt.Errorf("read binding %s: %w", name, err)
	}
	if binding == nil || binding.Status == nil {
		return nil, fmt.Errorf("binding %s has not resolved yet", name)
	}
	outputs := make(map[string]string, len(binding.Status.Outputs))
	for _, out := range binding.Status.Outputs {
		outputs[out.Name] = out.Value
	}
	return outputs, nil
}

// signInDependencyNames returns the names of the sign-in resources components
// declare: the platform-resource dependencies whose type carries the
// end-user-auth marker, each name once, in design order.
//
// The dependency is found by MARKER, not by the name `user-auth`: the name is a
// convention a design is free to break, while the end-user-auth marker is what
// the platform itself keys the sign-in overlay on (see deriveEndUserAuth).
func (s *Service) signInDependencyNames(ctx context.Context, components []spec.DesignComponent) ([]string, error) {
	byName, err := s.markers.MarkersByName(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the resource type markers: %w", err)
	}
	seen := map[string]bool{}
	var names []string
	for _, comp := range components {
		for _, dep := range comp.Dependencies {
			if dep.Kind != spec.DependencyKindPlatformResource || !byName[dep.ResourceType].EndUserAuth {
				continue
			}
			if !seen[dep.Name] {
				seen[dep.Name] = true
				names = append(names, dep.Name)
			}
		}
	}
	return names, nil
}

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

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/wso2/aep/aep-api/internal/dependencies"
	"github.com/wso2/aep/aep-api/internal/identity"
	"github.com/wso2/aep/aep-api/internal/platform/securityspec"
	"github.com/wso2/aep/aep-api/internal/spec"
)

// Provision authors the OC Resource model for a platform-resource dependency
// (e.g. postgres-cnpg) and admits a running provision Execution. It is
// ASYNCHRONOUS: standing up a real backing instance takes minutes, so this
// returns once the Resource + binding are authored — the readiness watcher
// observes the binding's native Ready condition out-of-band and only then
// Finishes the run (→ deployed), closes the gate issue, and releases consumers.
//
// Parameters merge the design's authored parameters (baseline) with any
// request-supplied overrides (request wins). params carry no secrets — a
// platform resource's credentials are surfaced as binding outputs, never inputs.
func (s *Service) Provision(ctx context.Context, orgID, projectID, depName string, params map[string]any, envs []string) error {
	// HTTP-path callers (resources_huma.go) have no known gate number — resolve it
	// via the label list (these gates are from prior plans, listable, no race).
	issueNumber, _, err := s.findProvisionIssue(ctx, orgID, projectID, depName)
	if err != nil {
		return err
	}
	return s.provisionResource(ctx, orgID, projectID, "", depName, issueNumber, params, envs, "")
}

// provisionResource is the platform-resource provisioning core: it authors the OC
// Resource + binding and, when gateNumber > 0, admits a running provision
// Execution pinned to the binding in env, the project's write target (the
// readiness watcher finishes it out-of-band). An empty envs provisions into env.
// An empty env is resolved here, once, after the dependency is validated, so a
// wrong-kind or unknown dependency is still answered as such: the build path
// passes the env it already resolved, the HTTP path passes "".
//
// It takes the gate number DIRECTLY so the build path can thread the
// just-minted number past GitHub's eventually-consistent issue list (issue #164);
// the public Provision resolves it via findProvisionIssue for its HTTP callers. A
// gateNumber of 0 authors the resource with no run admitted (a safe no-op gate).
// tag is the spec tag the build is provisioning; empty means HEAD (HTTP drawer).
func (s *Service) provisionResource(ctx context.Context, orgID, projectID, env, depName string, gateNumber int, params map[string]any, envs []string, tag string) error {
	dep, err := s.findDepInProject(ctx, orgID, projectID, depName, spec.DependencyKindPlatformResource)
	if err != nil {
		return err
	}
	if dep.ResourceType == "" {
		return fmt.Errorf("%w: platform-resource %q has no resourceType in the design", dependencies.ErrDepNotFound, depName)
	}
	merged := make(map[string]any, len(dep.Parameters)+len(params))
	for k, v := range dep.Parameters {
		merged[k] = v
	}
	for k, v := range params {
		merged[k] = v
	}
	merged, err = s.overlayThunderParams(ctx, orgID, projectID, tag, dep.ResourceType, depName, merged)
	if err != nil {
		return err
	}
	// Resolved even when envs is named: the provision run is pinned to the
	// write target's binding, whichever environments the request authors.
	if env == "" {
		if env, err = s.writeTarget(ctx, orgID, projectID); err != nil {
			return err
		}
	}
	envs = envList(envs, env)

	var execID string
	if gateNumber > 0 {
		repo, rerr := s.repos.RepoFullName(ctx, orgID, projectID)
		if rerr != nil {
			return fmt.Errorf("provisioning: resolve repo: %w", rerr)
		}
		row, admitted, aerr := s.admitProvisionRow(ctx, orgID, projectID, repo, depName, gateNumber)
		if aerr != nil {
			return fmt.Errorf("provisioning: admit provision run: %w", aerr)
		}
		if !admitted {
			// A provision run is already active for this gate — idempotent 202.
			return nil
		}
		execID = row.ID
	}

	result, perr := s.platProv.Provision(ctx, orgID, projectID, depName, dep.ResourceType, merged, envs)
	if perr != nil {
		if execID != "" {
			s.failProvisionRow(ctx, orgID, projectID, gateNumber, execID, perr.Error())
		}
		return fmt.Errorf("%w: %w", dependencies.ErrProvisionFailed, perr)
	}

	// Async: mark the run RUNNING pinned to the write target's binding name; the
	// readiness watcher observes Ready and finishes it. Without a start the
	// watcher cannot pick it up, so a start failure is a real (logged) problem.
	if execID != "" {
		ref := result.BindingByEnv[env]
		if ref == "" {
			ref = result.ResourceName
		}
		if _, serr := s.execs.StartWithRun(ctx, execID, ref); serr != nil {
			slog.WarnContext(ctx, "provisioning: start platform provision run failed", "execution", execID, "error", serr)
		}
	}
	return nil
}

// overlayThunderParams derives the sign-in client's CRT parameters from the
// project's own facts when the resource type carries the end-user-auth marker.
// It never keys on a type name.
//
// Every parameter here is DERIVED, never authored: security.json v2 removed the
// `thunder` block because none of these values was ever a design decision.
//
//   - `displayName` is what a person reads on the login screen, so it is the
//     project's display name — suffixed `· <web app>` when the project has more
//     than one web application and this client belongs to exactly ONE of them,
//     which is the only case where the project name alone would be ambiguous.
//     A dependency that several web apps share has no single owner to name, so
//     it keeps the plain project name. An API-only project still gets a client
//     (the Test tab and the validation agent sign in with it), which is why the
//     name cannot come from a web app.
//   - `scopes` is the OIDC scopes every access token carries plus every catalog
//     handle, space-joined. A handle goes in under its name on the IdP
//     (securityspec.ScopeName): the project's scope prefix first, where the
//     install has one. It is a truthful RECORD of what the client is
//     expected to ask for, not a gate: ThunderID 1.0.0 stores the list and
//     never enforces it, silently dropping an unknown or ungranted scope, so
//     the write gate is what keeps a stale handle out.
//   - `resource` is the project's resource-server identifier — the audience its
//     API tokens carry. The binding emits it so the generated SPA can read
//     `<DEP>_RESOURCE` from `window._env_` and send it on /authorize.
//
// `resource` is DERIVED (identity.ResourceServerIdentifier), not read from the
// `idp_resource_servers` row, and that is the design, not a shortcut:
// provisioning can run before the roles gate has created the row, and the
// identifier is a pure function of (org, project) anyway. Reading the row would
// make the SPA's audience depend on which of two independent flows happened to
// run first.
//
// `validityPeriod` is deliberately NOT overlaid: the CRT's 86400 default is
// what every project wants, and there is no design surface that would say
// otherwise. A short-lived fixture app is made by patching its
// ThunderApplication CR directly.
//
// Before the overlay it deletes `scopes` so a design.json or request parameter
// cannot reach the provisioner. A nil catalog or reader, a type that is not
// end-user-auth, or an absent security.json: no overlay, and no invented
// defaults. A present-but-unparseable file fails provision.
func (s *Service) overlayThunderParams(ctx context.Context, orgID, projectID, tag, resourceType, depName string, merged map[string]any) (map[string]any, error) {
	if s.markers == nil || s.securityJSON == nil {
		return merged, nil
	}
	byName, err := s.markers.MarkersByName(ctx)
	if err != nil {
		return nil, fmt.Errorf("provisioning: resource markers: %w", err)
	}
	if !byName[resourceType].EndUserAuth {
		return merged, nil
	}
	delete(merged, "scopes")
	delete(merged, "resource")
	raw, err := s.securityJSON.ReadSecurityJSON(ctx, orgID, projectID, tag)
	if err != nil {
		return nil, fmt.Errorf("provisioning: read security.json: %w", err)
	}
	if len(raw) == 0 {
		return merged, nil
	}
	doc, err := securityspec.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("provisioning: parse security.json: %w", err)
	}
	merged["displayName"] = s.clientDisplayName(ctx, orgID, projectID, depName)
	merged["scopes"] = securityspec.ClientScopes(doc, s.scopePrefix.For(projectID))
	merged["resource"] = identity.ResourceServerIdentifier(orgID, projectID)
	return merged, nil
}

// clientDisplayName is the project's display name, disambiguated by the web
// application that declares this dependency when the project has several.
//
// Every read it makes is best-effort: the display name is a LABEL, and failing
// a provision because a name could not be read would trade a working sign-in
// for a cosmetic one. The project id is the fallback, which is what the console
// shows for a project that never set a display name anyway.
func (s *Service) clientDisplayName(ctx context.Context, orgID, projectID, depName string) string {
	name := projectID
	if s.projectNames != nil {
		if display, err := s.projectNames.ProjectDisplayName(ctx, orgID, projectID); err != nil {
			slog.WarnContext(ctx, "provisioning: project display name unreadable; using the project id",
				"org", orgID, "project", projectID, "error", err)
		} else if strings.TrimSpace(display) != "" {
			name = strings.TrimSpace(display)
		}
	}
	comps, err := s.design.ReadDesignComponents(ctx, orgID, projectID)
	if err != nil {
		return name
	}
	var webApps int
	var owners []string
	for _, c := range comps {
		if !strings.EqualFold(strings.TrimSpace(c.ComponentType), webApplicationType) {
			continue
		}
		webApps++
		for _, d := range c.Dependencies {
			if strings.EqualFold(d.Name, depName) {
				owners = append(owners, c.Name)
				break
			}
		}
	}
	// Exactly one owner, or none. Several web apps sharing this dependency share
	// the CLIENT it provisions — cell-design models `user-auth` as one external
	// that many components edge into — so naming the client after whichever one
	// the design happens to list last tells an operator it belongs to an app that
	// is only half its users.
	if webApps > 1 && len(owners) == 1 {
		return name + " · " + owners[0]
	}
	return name
}

// webApplicationType is design.cell's canonical spelling for a browser app.
const webApplicationType = "web-application"

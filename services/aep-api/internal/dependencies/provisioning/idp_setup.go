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

// idp_setup.go — provisioning when the environment IdP is its admin's
// (`environment.idp.objects: imported`, Sign-in setup #1007).
//
// AE creates nothing on that IdP. Each build lists what the design needs there
// (idpobjects) and records it; the roles gate waits, open, until a person has
// entered what the admin created and confirmed the list (ReleaseObjects); the
// sign-in bindings get the entered client ids as their `clientId`, which is
// what the operator's imported backing waits for before it is Ready.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/wso2/aep/aep-api/internal/identity"
	"github.com/wso2/aep/aep-api/internal/platform/idpobjects"
	"github.com/wso2/aep/aep-api/internal/platform/ocname"
	"github.com/wso2/aep/aep-api/internal/platform/securityspec"
)

// IdpSetupStore is Sign-in setup's record as provisioning reads and writes it.
// Set only when the install's environment IdP is its admin's; nil means AE
// administers it.
type IdpSetupStore interface {
	// RecordObjects stores the list a build made for (project, environment).
	RecordObjects(ctx context.Context, orgID, projectID, environment, version string, list idpobjects.List) error
	// ObjectsState reads what was listed and confirmed.
	ObjectsState(ctx context.Context, orgID, projectID, environment string) (IdpObjectsState, error)
}

// IdpObjectsState is a project's Sign-in setup as provisioning needs it.
type IdpObjectsState struct {
	// Version is the version whose design the list came from; empty when no
	// build listed anything.
	Version string
	// Confirmed says a person confirmed the list as it stands.
	Confirmed bool
	// ClientIDs is the client id entered per sign-in dependency.
	ClientIDs map[string]string
	// List is what the admin creates, for the gate's comment.
	List idpobjects.List
}

// BindingConfigPatcher writes environment configs onto a resource binding.
// openchoreo.ResourceClient satisfies it.
type BindingConfigPatcher interface {
	PatchBindingEnvironmentConfigs(ctx context.Context, namespace, bindingName string, configs map[string]string) error
}

// IdpRunWaker tells the waiting runs of a project that a gate the platform
// closed itself may let them go on: an issue AE closes sends no webhook that
// would wake them.
type IdpRunWaker interface {
	WakeIdpObjects(ctx context.Context, orgID, projectID string) error
}

// imported reports whether the environment IdP is its admin's.
func (s *Service) imported() bool { return s.idpSetups != nil }

// recordIdpObjects lists what the design at tag needs on the admin's IdP and
// records it, for the console to show and the gate to wait on.
func (s *Service) recordIdpObjects(ctx context.Context, orgID, projectID, environment, tag string) *ProvisionFailure {
	if !s.imported() || s.design == nil || s.markers == nil || s.securityJSON == nil {
		return nil
	}
	fail := func(err error) *ProvisionFailure {
		slog.ErrorContext(ctx, "provisioning: could not list the objects the admin's IdP needs",
			"project", projectID, "tag", tag, "error", err)
		return &ProvisionFailure{Dependency: rolesGate, Reason: "could not list what this version needs on the environment's identity provider: " + err.Error()}
	}
	components, err := s.design.ReadDesignComponents(ctx, orgID, projectID)
	if err != nil {
		return fail(err)
	}
	signIn, err := s.signInDependencyNames(ctx, components)
	if err != nil {
		return fail(err)
	}
	raw, err := s.securityJSON.ReadSecurityJSON(ctx, orgID, projectID, tag)
	if err != nil {
		return fail(err)
	}
	var doc *securityspec.Document
	if len(raw) > 0 {
		if doc, err = securityspec.Parse(raw); err != nil {
			return fail(fmt.Errorf("%s at %s: %w", securityspec.Path, tag, err))
		}
	}
	list := idpobjects.Build(doc, s.scopePrefix.For(projectID), signIn,
		func(role string) string { return identity.RoleName(projectID, role) })
	// An empty list is recorded too: it replaces an earlier one, so a version
	// that needs nothing on the IdP any more waits for nobody.
	if err := s.idpSetups.RecordObjects(ctx, orgID, projectID, environment, tag, list); err != nil {
		return fail(err)
	}
	return nil
}

// idpObjectsState reads the Sign-in setup of the project's write target.
func (s *Service) idpObjectsState(ctx context.Context, orgID, projectID string) (IdpObjectsState, string, error) {
	env, err := s.writeTarget(ctx, orgID, projectID)
	if err != nil {
		return IdpObjectsState{}, "", err
	}
	state, err := s.idpSetups.ObjectsState(ctx, orgID, projectID, env)
	return state, env, err
}

// ReleaseObjects is what a person's confirmation of the list sets going: the
// entered client ids onto the sign-in bindings, and the roles gate of the
// listed version published and closed. Waking the runs is the caller's.
func (s *Service) ReleaseObjects(ctx context.Context, orgID, projectID string) error {
	if !s.imported() {
		return nil
	}
	state, env, err := s.idpObjectsState(ctx, orgID, projectID)
	if err != nil {
		return err
	}
	if !state.Confirmed {
		return nil
	}
	s.patchClientIDs(ctx, orgID, projectID, env, state)
	if s.roles == nil || !s.roles.Enabled() || state.Version == "" {
		return nil
	}
	number, open, err := s.existingRolesGate(ctx, orgID, projectID, state.Version)
	if err != nil {
		return fmt.Errorf("find the roles gate of %s: %w", state.Version, err)
	}
	if number <= 0 {
		// The version declares no roles: there is no gate, only the client.
		return nil
	}
	// A closed gate is a version already past this wait: a new password is
	// published on it again, and it is not closed a second time.
	f, closeErr := s.resolveRolesGate(ctx, orgID, projectID, state.Version, number, open)
	if f != nil {
		return errors.New(f.Reason)
	}
	if closeErr != nil {
		return fmt.Errorf("the logins are published, but the roles gate did not close: %w", closeErr)
	}
	return nil
}

// patchClientIDs sets each entered client id on its sign-in binding. Best
// effort: a binding not created yet gets it from the readiness watcher.
func (s *Service) patchClientIDs(ctx context.Context, orgID, projectID, environment string, state IdpObjectsState) {
	if s.patcher == nil {
		return
	}
	for dep, id := range state.ClientIDs {
		if strings.TrimSpace(id) == "" {
			continue
		}
		name := ocname.ExternalResourceBindingName(projectID, dep, environment)
		if err := s.patcher.PatchBindingEnvironmentConfigs(ctx, orgID, name, map[string]string{idpobjects.ClientIDConfig: id}); err != nil {
			slog.WarnContext(ctx, "provisioning: could not set the client id on the sign-in binding yet",
				"project", projectID, "binding", name, "error", err)
		}
	}
}

// syncSignInClientID is the readiness watcher's step for a provision row under
// an imported IdP. It answers whether the row is a sign-in binding: one that is
// Ready only once the entered client id is on it, which waits for a person, so
// it is never failed as stale. Once the id is entered it is (re)set on the
// binding, which also repairs a re-provision that rewrote the binding's configs.
//
// An error means the question could not be answered, and the watcher leaves
// the row for its next sweep rather than judge it stale.
func (s *Service) syncSignInClientID(ctx context.Context, orgID, projectID, dependency string) (signIn bool, err error) {
	if !s.imported() {
		return false, nil
	}
	state, env, err := s.idpObjectsState(ctx, orgID, projectID)
	if err != nil {
		return false, err
	}
	if !state.List.HasClient(dependency) {
		return false, nil
	}
	if id := state.ClientIDs[dependency]; id != "" {
		s.patchClientIDs(ctx, orgID, projectID, env, IdpObjectsState{ClientIDs: map[string]string{dependency: id}})
	}
	return true, nil
}

// renderIdpObjectsWait is the gate comment that says the build waits for the
// admin, and what the admin creates. Every name in it comes from the design,
// which securityspec's referential gate has already held to plain names; no
// secret is in it.
func renderIdpObjectsWait(environment string, list idpobjects.List) string {
	var b strings.Builder
	b.WriteString("**This environment's identity provider is run by its admin, so this build waits.**\n\n")
	fmt.Fprintf(&b, "The admin creates what is listed below on the identity provider of **%s**. Then a person "+
		"enters each sign-in client's id and one test login per role in the console, under "+
		"**Deploy → %s → Sign-in setup**, and submits. The build goes on by itself; the logins are then "+
		"published here, as a comment, for validation to sign in with.\n\n", environment, environment)
	for _, c := range list.Clients {
		fmt.Fprintf(&b, "- **Sign-in client** for `%s`, asking for: %s\n", c.Dependency, codeList(c.Scopes))
	}
	if len(list.Scopes) > 0 {
		names := make([]string, 0, len(list.Scopes))
		for _, sc := range list.Scopes {
			names = append(names, sc.Name)
		}
		fmt.Fprintf(&b, "- **Scopes**: %s\n", codeList(names))
	}
	for _, r := range list.Roles {
		fmt.Fprintf(&b, "- **Role** `%s` (suggested name `%s`), granting %s, held by %s\n",
			r.Role, r.SuggestedName, orNone(codeList(r.Scopes)), orNone(codeList(r.Groups)))
	}
	for _, u := range list.TestUsers {
		fmt.Fprintf(&b, "- **Test user** for `%s` (suggested username `%s`)\n", u.Role, u.SuggestedUsername)
	}
	return b.String()
}

func codeList(items []string) string {
	quoted := make([]string, 0, len(items))
	for _, it := range items {
		quoted = append(quoted, "`"+it+"`")
	}
	return strings.Join(quoted, ", ")
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

// importedClients is the sign-in clients of the list a build recorded, when the
// IdP is its admin's, so a sign-in dependency's gate can say what the admin
// creates for it; the zero list otherwise, or when it cannot be read.
func (s *Service) importedClients(ctx context.Context, orgID, projectID string) idpobjects.List {
	if !s.imported() {
		return idpobjects.List{}
	}
	state, _, err := s.idpObjectsState(ctx, orgID, projectID)
	if err != nil {
		return idpobjects.List{}
	}
	return idpobjects.List{Clients: state.List.Clients}
}

// signInNote is what a sign-in dependency's gate adds under an imported IdP:
// the client is the admin's to create, with the scopes it asks for, and the
// gate waits for its id.
func signInNote(list idpobjects.List, dep provisionDep) string {
	for _, c := range list.Clients {
		if c.Dependency != dep.name {
			continue
		}
		return "\n\n**This environment's identity provider is run by its admin.** The admin creates this " +
			"sign-in client, asking for " + codeList(c.Scopes) + "; a person then enters its client id in the " +
			"console, under **Deploy → the environment → Sign-in setup**. This gate closes once the client id " +
			"is set and the client is ready."
	}
	return ""
}

// enteredClientID is the client id a person entered for the project's first
// sign-in client, under an IdP its admin runs. It comes before the binding's
// published one: the binding may still hold the previous id while a changed one
// is being set on it. Empty otherwise.
func (s *Service) enteredClientID(ctx context.Context, orgID, projectID string) string {
	if !s.imported() {
		return ""
	}
	state, _, err := s.idpObjectsState(ctx, orgID, projectID)
	if err != nil || len(state.List.Clients) == 0 {
		return ""
	}
	return state.ClientIDs[state.List.Clients[0].Dependency]
}

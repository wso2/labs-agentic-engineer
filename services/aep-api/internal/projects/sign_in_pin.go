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
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/wso2/aep/aep-api/internal/clients/openchoreo"
	"github.com/wso2/aep/aep-api/internal/config"
	"github.com/wso2/aep/aep-api/internal/spec"
)

// SignInPin is whose tokens an API behind end-user sign-in accepts: the
// gateway key manager that must have issued the token, and the audiences one
// of which the token must carry. It is the pair the `api-configuration`
// trait's `jwtAuth` block is filled from.
//
// Both halves are facts about the web app's sign-in, so the pin belongs to an
// API whose callers signed in through it and to no other. An API called by
// services gets none: the platform does not mint those callers' tokens and
// knows neither their issuer nor their audience (ADR-0030).
//
// The zero value pins nothing, which is what a component with no sign-in API
// carries.
type SignInPin struct {
	// KeyManager is the NAME of the environment gateway's key manager for the
	// IdP of generated apps. A name and not an issuer URL: the gateway's
	// jwt-auth policy takes `issuers` as references to key managers by name.
	// Empty leaves the API accepting a token of every key manager the gateway
	// has.
	KeyManager string
	// Audiences are the accepted `aud` values; a token passes with any one of
	// them. Empty skips the audience check.
	Audiences []string
}

// SignInClientReader names the OAuth clients the given design components sign
// in with, in one environment. Needed only under config.AudienceRuleClientID
// (the install's audience rule, config.AudienceRule). Declared
// consumer-side; provisioning.Service satisfies it structurally. It must be
// strict: an id it leaves out is a signed-in user the gateway refuses.
type SignInClientReader interface {
	SignInClientIDs(ctx context.Context, orgID, projectID, environment string, components []spec.DesignComponent) ([]string, error)
}

// GatewayIDPKeyManagerReader is the narrow Environment read a deploy pass
// needs to pin a sign-in API. Declared consumer-side so this feature depends
// on the one method it uses; openchoreo's EnvironmentClient satisfies it
// structurally.
type GatewayIDPKeyManagerReader interface {
	GetGatewayIDPKeyManager(ctx context.Context, orgID, environment string) (string, error)
}

// resolveSignInPin returns the pin every sign-in API of this pass carries, or
// the zero pin for a design with no API behind end-user sign-in.
//
// Fails closed. A pin with no key manager leaves an API accepting the tokens
// of every key manager the gateway has, so a name that cannot be read refuses
// the deploy rather than composing that. The error is a plain one, not
// ErrDeployPermanent: the promote activity retries, and the retry succeeds
// once the Environment answers or the gateway's installer has published the
// name. An environment that publishes none says which command does.
func (s *DeploymentService) resolveSignInPin(ctx context.Context, orgID, projectID, env string, design *spec.DesignFile) (SignInPin, error) {
	if !designHasSignInAPI(design) {
		return SignInPin{}, nil
	}
	if s.keyManagers == nil {
		slog.ErrorContext(ctx, "deployment: no reader for the gateway's IdP key manager; the deploy is refused",
			"orgID", orgID, "projectID", projectID, "environment", env)
		return SignInPin{}, errors.New("deployment: the gateway's IdP key manager cannot be read, so an API behind sign-in cannot be pinned")
	}
	keyManager, err := s.keyManagers.GetGatewayIDPKeyManager(ctx, orgID, env)
	if err != nil {
		slog.ErrorContext(ctx, "deployment: the gateway's IdP key manager is unreadable; the deploy is refused",
			"orgID", orgID, "projectID", projectID, "environment", env, "error", err)
		if errors.Is(err, openchoreo.ErrNoGatewayIDPKeyManager) {
			return SignInPin{}, fmt.Errorf("deployment: environment %s/%s names no gateway key manager for its IdP; "+
				"run `aectl platform install` again to publish it: %w", orgID, env, err)
		}
		return SignInPin{}, fmt.Errorf("deployment: read the gateway's IdP key manager: %w", err)
	}
	if strings.TrimSpace(keyManager) == "" {
		return SignInPin{}, fmt.Errorf("deployment: environment %s/%s names an empty gateway key manager for its IdP", orgID, env)
	}
	audiences, err := s.signInAudiences(ctx, orgID, projectID, env, design)
	if err != nil {
		slog.ErrorContext(ctx, "deployment: the sign-in audience is unresolved; the deploy is refused",
			"orgID", orgID, "projectID", projectID, "environment", env, "rule", string(s.audienceRule), "error", err)
		return SignInPin{}, err
	}
	return SignInPin{KeyManager: strings.TrimSpace(keyManager), Audiences: audiences}, nil
}

// signInAudiences returns the `aud` values a token of this project's signed-in
// users carries, by the install's audience rule.
//
// Under config.AudienceRuleResource it is the project's resource-server
// identifier, derived and never read, and it may be none: a handle that never
// passed the platform's boundary check yields no audience, which leaves the
// check off rather than pinning a string nobody can correct (ProjectAudience).
//
// Under config.AudienceRuleClientID it is read, so it can fail, and it fails
// closed: no audience would leave the API accepting a token minted for ANY
// client of the IdP, another project's included. The clients are those of
// design, the pass's own read, so the pin and the components it lands on come
// from one commit.
//
// A rule that is neither, the zero value included, refuses the deploy. The
// config decides the default and refuses an unknown value at start, so this
// is a deployer nobody gave a rule to, and guessing one could pin an audience
// no token carries.
func (s *DeploymentService) signInAudiences(ctx context.Context, orgID, projectID, env string, design *spec.DesignFile) ([]string, error) {
	switch s.audienceRule {
	case config.AudienceRuleResource:
		if audience := ProjectAudience(orgID, projectID); audience != "" {
			return []string{audience}, nil
		}
		return nil, nil
	case config.AudienceRuleClientID:
		if s.signInClients == nil {
			return nil, errors.New("deployment: the project's sign-in clients cannot be read, so its APIs' audience cannot be pinned")
		}
		read, err := s.signInClients.SignInClientIDs(ctx, orgID, projectID, env, design.Components)
		if err != nil {
			return nil, fmt.Errorf("deployment: read the project's sign-in clients: %w", err)
		}
		// Counted after the blanks are dropped: an id of spaces pins nothing,
		// and a list of only those is an API with no audience.
		ids := make([]string, 0, len(read))
		for _, id := range read {
			if id = strings.TrimSpace(id); id != "" {
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 {
			return nil, fmt.Errorf("deployment: project %s has an API behind sign-in and no sign-in client to pin its audience to", projectID)
		}
		return ids, nil
	}
	return nil, fmt.Errorf("deployment: no known audience rule is set (got %q), so an API behind sign-in cannot be pinned", s.audienceRule)
}

// designHasSignInAPI reports whether any component's API sits behind end-user
// sign-in, so a design with none never pays for the Environment read and is
// never refused for a name it does not need.
func designHasSignInAPI(design *spec.DesignFile) bool {
	for _, c := range design.Components {
		if spec.ResolveAPISecurityEnabled(c) && spec.ResolveEndUserSignIn(c) {
			return true
		}
	}
	return false
}

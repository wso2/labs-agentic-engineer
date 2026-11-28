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
	pin := SignInPin{KeyManager: strings.TrimSpace(keyManager)}
	// The project's resource-server identifier: what a token minted for THIS
	// project carries as `aud`, and therefore what the gateway checks to
	// reject one minted for any other.
	if audience := ProjectAudience(orgID, projectID); audience != "" {
		pin.Audiences = []string{audience}
	}
	return pin, nil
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

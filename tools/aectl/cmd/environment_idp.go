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

package cmd

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/spf13/viper"

	"github.com/wso2/aep/aectl/internal/config"
	"github.com/wso2/aep/aectl/internal/oidc"
)

// environmentIDPProfile is the IdP of the apps AE builds, as the config
// states it: one profile for every environment of the install. Config
// validation (environmentIDPRules) has already refused a combination that
// cannot work, such as a scope prefix on a ThunderID.
type environmentIDPProfile struct {
	// Objects is who creates the IdP's objects: config.ObjectsThunder or
	// config.ObjectsImported.
	Objects string
	// Issuer is the IdP's issuer for the environment aectl configures. Set only
	// for imported.
	Issuer string
	// AudienceRule is what the IdP puts in a signed-in user's `aud`.
	AudienceRule string
	// ScopePrefix is what the IdP has before each permission scope, with
	// `{project}` where the project's name goes. Empty is no prefix.
	ScopePrefix string
}

// environmentIDPProfileFromConfig reads environment.idp.* from the loaded
// config, with the defaults the chart has: thunder, and the `resource` rule.
func environmentIDPProfileFromConfig() environmentIDPProfile {
	rule := strings.TrimSpace(viper.GetString("environment.idp.audience_rule"))
	if rule == "" {
		rule = config.AudienceRuleResource
	}
	return environmentIDPProfile{
		Objects:      config.EnvironmentObjectsOf(viper.GetViper()),
		Issuer:       strings.TrimSpace(viper.GetString("environment.idp.issuer")),
		AudienceRule: rule,
		ScopePrefix:  strings.TrimSpace(viper.GetString("environment.idp.scope_prefix")),
	}
}

// discoverImportedIDP reads the discovery document of an imported IdP from
// the operator's machine: its issuer and the JWKS address the gateway and the
// sign-in operator are given. Nothing for a ThunderID, whose document aectl
// reads after it installs one. A failure stops the caller, which calls this
// before anything changes in the cluster.
func discoverImportedIDP(ctx context.Context, p environmentIDPProfile) (oidc.Endpoints, error) {
	if p.Objects != config.ObjectsImported {
		return oidc.Endpoints{}, nil
	}
	idp, err := oidc.Discover(ctx, &http.Client{Timeout: 10 * time.Second}, p.Issuer)
	if err != nil {
		return oidc.Endpoints{}, fmt.Errorf("environment IdP (environment.idp.issuer): %w", err)
	}
	return idp, nil
}

// envIDPObjectsOrThunder reads an objects value with the empty one as thunder.
func envIDPObjectsOrThunder(objects string) string {
	if objects == "" {
		return config.ObjectsThunder
	}
	return objects
}

// helmSetStringEscaper escapes what `helm --set-string` reads as syntax in a
// scope prefix: a bare `{…}` is read as a list, so `{project}:` would reach
// the chart as something else. A prefix holds no comma, backslash or `=`
// (aep-api refuses one), so the braces are all there is to escape.
var helmSetStringEscaper = strings.NewReplacer("{", `\{`, "}", `\}`)

// environmentIDPOverrides returns the chart values of the IdP of generated
// apps (environmentIdp.*), which aep-api reads. Shared by `platform install`
// and `platform update`. Every value is set, the defaults too, so an update
// carries what the config says rather than what an earlier release had.
func environmentIDPOverrides(p environmentIDPProfile) []string {
	return []string{
		"--set", "environmentIdp.objects=" + p.Objects,
		"--set", "environmentIdp.audienceRule=" + p.AudienceRule,
		// --set-string: the prefix is text, and an empty one must stay "".
		"--set-string", "environmentIdp.scopePrefix=" + helmSetStringEscaper.Replace(p.ScopePrefix),
	}
}

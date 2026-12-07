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
	"reflect"
	"testing"

	"github.com/spf13/viper"

	"github.com/wso2/aep/aectl/internal/config"
)

// A config with nothing under environment.idp gives the chart's defaults,
// every one set, so an update carries the config and not an older release.
func TestEnvironmentIDPOverrides_Defaults(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)

	got := environmentIDPOverrides(environmentIDPProfileFromConfig())
	want := []string{
		"--set", "environmentIdp.objects=thunder",
		"--set", "environmentIdp.audienceRule=resource",
		"--set-string", "environmentIdp.scopePrefix=",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("overrides = %q, want %q", got, want)
	}
}

// The scope prefix reaches the chart as text: helm --set-string reads a bare
// `{…}` as a list, so the braces are escaped.
func TestEnvironmentIDPOverrides_EscapesTheScopePrefix(t *testing.T) {
	got := environmentIDPOverrides(environmentIDPProfile{
		Objects:      config.ObjectsImported,
		AudienceRule: config.AudienceRuleClientID,
		ScopePrefix:  "ae1:{project}:",
	})
	want := []string{
		"--set", "environmentIdp.objects=imported",
		"--set", "environmentIdp.audienceRule=client-id",
		"--set-string", `environmentIdp.scopePrefix=ae1:\{project\}:`,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("overrides = %q, want %q", got, want)
	}
}

// The profile reads the config's keys, trimmed.
func TestEnvironmentIDPProfileFromConfig(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.Set("environment.idp.objects", "imported")
	viper.Set("environment.idp.issuer", " https://api.asgardeo.io/t/acme-dev/oauth2/token ")
	viper.Set("environment.idp.audience_rule", "client-id")
	viper.Set("environment.idp.scope_prefix", "{project}:")

	got := environmentIDPProfileFromConfig()
	want := environmentIDPProfile{
		Objects:      config.ObjectsImported,
		Issuer:       "https://api.asgardeo.io/t/acme-dev/oauth2/token",
		AudienceRule: config.AudienceRuleClientID,
		ScopePrefix:  "{project}:",
	}
	if got != want {
		t.Fatalf("profile = %+v, want %+v", got, want)
	}
}

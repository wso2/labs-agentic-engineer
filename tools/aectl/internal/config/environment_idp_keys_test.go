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

package config

import (
	"strings"
	"testing"
)

const importedIssuer = "https://api.asgardeo.io/t/acme-dev/oauth2/token"

// A config that sets nothing under environment.idp is the ThunderID default,
// and it is valid.
func TestEnvironmentIDP_UnsetIsThunderAndValid(t *testing.T) {
	v := idpConfig(thunderKeys)
	if got := EnvironmentObjectsOf(v); got != ObjectsThunder {
		t.Fatalf("EnvironmentObjectsOf = %q, want %q", got, ObjectsThunder)
	}
	if errs := validateViper(v); len(errs) != 0 {
		t.Fatalf("a config with no environment.idp keys is invalid: %v", errs)
	}
	for _, rule := range []string{"", AudienceRuleResource} {
		if errs := validateViper(idpConfig(with(thunderKeys, "environment.idp.audience_rule", rule))); len(errs) != 0 {
			t.Errorf("audience rule %q on thunder is invalid: %v", rule, errs)
		}
	}
}

// imported is refused until its admin flow exists, by a message that says
// why, so an install never comes up in a mode where no app can sign in.
func TestEnvironmentIDP_ImportedIsRefusedForNow(t *testing.T) {
	v := idpConfig(with(with(thunderKeys, "environment.idp.objects", ObjectsImported), "environment.idp.issuer", importedIssuer))
	errs := validateViper(v)
	if !hasErrorNaming(errs, "environment.idp.objects") {
		t.Fatalf("errors = %v, want one naming environment.idp.objects", errs)
	}
	for _, e := range errs {
		if strings.HasPrefix(e, "environment.idp.objects:") && !strings.Contains(e, "not available in this aectl yet") {
			t.Errorf("the refusal does not say why: %q", e)
		}
	}
}

// On a ThunderID the client-id rule, a scope prefix and an issuer are each
// refused by name: a ThunderID honours `resource`, cannot issue a prefixed
// scope, and its issuer is the one aectl installs.
func TestEnvironmentIDPRules_Thunder(t *testing.T) {
	for key, value := range map[string]string{
		"environment.idp.audience_rule": AudienceRuleClientID,
		"environment.idp.scope_prefix":  "{project}:",
		"environment.idp.issuer":        importedIssuer,
	} {
		t.Run(key, func(t *testing.T) {
			if errs := environmentIDPRules(idpConfig(with(thunderKeys, key, value))); !hasErrorNaming(errs, key) {
				t.Errorf("errors = %v, want one naming %s", errs, key)
			}
		})
	}
}

// The rules for imported are checked on their own, apart from the refusal
// above: an https issuer is required, and the client-id rule and a scope
// prefix are allowed.
func TestEnvironmentIDPRules_Imported(t *testing.T) {
	imported := with(thunderKeys, "environment.idp.objects", ObjectsImported)
	valid := with(with(with(imported, "environment.idp.issuer", importedIssuer),
		"environment.idp.audience_rule", AudienceRuleClientID), "environment.idp.scope_prefix", "{project}:")
	if errs := environmentIDPRules(idpConfig(valid)); len(errs) != 0 {
		t.Fatalf("a complete imported profile breaks a rule: %v", errs)
	}
	for name, cfg := range map[string]map[string]string{
		"no issuer":   imported,
		"http issuer": with(imported, "environment.idp.issuer", "http://idp.example/oauth2/token"),
	} {
		t.Run(name, func(t *testing.T) {
			if errs := environmentIDPRules(idpConfig(cfg)); !hasErrorNaming(errs, "environment.idp.issuer") {
				t.Errorf("errors = %v, want one naming environment.idp.issuer", errs)
			}
		})
	}
}

// An unknown objects value or audience rule is the enum check's to refuse.
func TestEnvironmentIDP_UnknownValuesAreRefused(t *testing.T) {
	for key, value := range map[string]string{
		"environment.idp.objects":       "asgardeo",
		"environment.idp.audience_rule": "client_id",
	} {
		if errs := validateViper(idpConfig(with(thunderKeys, key, value))); !hasErrorNaming(errs, key) {
			t.Errorf("%s=%q: errors = %v, want one naming %s", key, value, errs, key)
		}
	}
}

// The keys are stored with the rest of the config, so `platform update`
// passes the same values as the install did.
func TestEnvironmentIDPKeys_ArePersisted(t *testing.T) {
	persisted := map[string]bool{}
	for _, k := range ConfigMapKeys {
		persisted[k] = true
	}
	for _, k := range []string{"environment.idp.objects", "environment.idp.issuer", "environment.idp.audience_rule", "environment.idp.scope_prefix"} {
		if !persisted[k] {
			t.Errorf("%s is not in ConfigMapKeys", k)
		}
		if _, ok := keyRegistry[k]; !ok {
			t.Errorf("%s is not in keyRegistry", k)
		}
	}
}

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

import "testing"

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

// imported is a valid install: its admin flow is Sign-in setup, where a person
// hands AE what the IdP's admin created and a build waits until they do.
func TestEnvironmentIDP_ImportedIsAccepted(t *testing.T) {
	v := idpConfig(with(with(with(thunderKeys, "environment.idp.objects", ObjectsImported), "environment.idp.issuer", importedIssuer),
		"environment.idp.audience_rule", AudienceRuleClientID))
	if errs := validateViper(v); hasErrorNaming(errs, "environment.idp.objects") {
		t.Fatalf("errors = %v, want none naming environment.idp.objects", errs)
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

// The rules for imported: an https issuer is required, the client-id rule is
// required, and a scope prefix is allowed.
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

// The resource rule is refused with imported, unset (its default) or set: the
// admin's IdP would need an API resource with the project's identifier, which
// nothing asks the admin to create.
func TestEnvironmentIDPRules_ImportedNeedsTheClientIDRule(t *testing.T) {
	withIssuer := with(with(thunderKeys, "environment.idp.objects", ObjectsImported), "environment.idp.issuer", importedIssuer)
	for name, cfg := range map[string]map[string]string{
		"unset":    withIssuer,
		"resource": with(withIssuer, "environment.idp.audience_rule", AudienceRuleResource),
	} {
		t.Run(name, func(t *testing.T) {
			if errs := environmentIDPRules(idpConfig(cfg)); !hasErrorNaming(errs, "environment.idp.audience_rule") {
				t.Errorf("errors = %v, want one naming environment.idp.audience_rule", errs)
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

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
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/wso2/aep/aep-api/internal/platform/auth/dialect"
)

var validKey = base64.StdEncoding.EncodeToString(make([]byte, 32))

// validConfig returns a Config that passes Validate — every required field set.
// Each test starts from it and mutates the one field it exercises.
func validConfig() Config {
	return Config{
		CredentialEncryptionKey: validKey,
		JWKSURL:                 "https://thunder.example/oauth2/jwks",
		EnvironmentIDP:          EnvironmentIDPConfig{Objects: EnvironmentObjectsThunder, AudienceRule: AudienceRuleResource},
		PlatformIDP: PlatformIDPDefaults{
			Claims:             dialect.AsgardeoClaimsForTest(),
			OrgHandle:          "acmecorp",
			OrgNamespace:       "default",
			OrgPublisherSecret: "p",
			OrgStudioSecret:    "s",
		},
	}
}

func TestConfigValidate_CredentialEncryptionKey(t *testing.T) {
	tests := []struct {
		name    string
		key     string
		wantErr bool
	}{
		{"valid 32-byte key", validKey, false},
		{"empty", "", true},
		{"not base64", "!!!not-base64!!!", true},
		{"16 bytes (too short)", base64.StdEncoding.EncodeToString(make([]byte, 16)), true},
		{"64 bytes (too long)", base64.StdEncoding.EncodeToString(make([]byte, 64)), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := validConfig()
			c.CredentialEncryptionKey = tt.key
			if err := c.Validate(); (err != nil) != tt.wantErr {
				t.Fatalf("Validate() error = %v, wantErr = %v", err, tt.wantErr)
			}
		})
	}
}

// TestConfigValidate_RequiredFields pins the fail-fast contract: an empty JWKSURL
// is a boot error, not a soft-warn that surfaces later.
func TestConfigValidate_RequiredFields(t *testing.T) {
	t.Run("all required set is valid", func(t *testing.T) {
		if err := validConfig().Validate(); err != nil {
			t.Fatalf("Validate() = %v, want nil", err)
		}
	})
	t.Run("missing JWKS_URL fails", func(t *testing.T) {
		c := validConfig()
		c.JWKSURL = ""
		if err := c.Validate(); err == nil {
			t.Fatal("Validate() = nil, want error for empty JWKS_URL")
		}
	})
	// The platform IdP's own claims are the token dialect every verifier
	// reads by. aep-api knows no IdP, so the four mandatory names and values
	// have no default: an install missing one fails at boot, naming it.
	t.Run("PLATFORM_IDP_CLAIMS_*", func(t *testing.T) {
		if err := validConfig().Validate(); err != nil {
			t.Fatalf("all set: Validate() = %v, want nil", err)
		}
		for setting, unset := range map[string]func(*Config){
			"PLATFORM_IDP_CLAIMS_ORG_HANDLE":          func(c *Config) { c.PlatformIDP.Claims.OrgHandle = "" },
			"PLATFORM_IDP_CLAIMS_ORG_ID":              func(c *Config) { c.PlatformIDP.Claims.OrgID = "" },
			"PLATFORM_IDP_CLAIMS_CALLER_TYPE_CLAIM":   func(c *Config) { c.PlatformIDP.Claims.CallerType = "" },
			"PLATFORM_IDP_CLAIMS_CALLER_TYPE_MACHINE": func(c *Config) { c.PlatformIDP.Claims.Machine = " " },
		} {
			c := validConfig()
			unset(&c)
			if err := c.Validate(); err == nil || !strings.Contains(err.Error(), setting) {
				t.Fatalf("Validate() = %v, want an error naming %s", err, setting)
			}
		}
		// The org's display name claim and the user value are optional.
		c := validConfig()
		c.PlatformIDP.Claims.OrgName, c.PlatformIDP.Claims.User = "", ""
		if err := c.Validate(); err != nil {
			t.Fatalf("without the optional claims: Validate() = %v, want nil", err)
		}
	})
	// An install serves one org, on every IdP: the org's handle in the tokens,
	// the namespace it maps to, and the secrets of the org's two pre-created
	// clients are all required, so an install missing one fails at boot with
	// a message naming it.
	t.Run("the one org's four settings are required", func(t *testing.T) {
		for setting, unset := range map[string]func(*Config){
			"PLATFORM_IDP_ORG_HANDLE":           func(c *Config) { c.PlatformIDP.OrgHandle = "" },
			"PLATFORM_IDP_ORG_NAMESPACE":        func(c *Config) { c.PlatformIDP.OrgNamespace = "" },
			"PLATFORM_IDP_ORG_PUBLISHER_SECRET": func(c *Config) { c.PlatformIDP.OrgPublisherSecret = "" },
			"PLATFORM_IDP_ORG_STUDIO_SECRET":    func(c *Config) { c.PlatformIDP.OrgStudioSecret = "" },
		} {
			t.Run(setting, func(t *testing.T) {
				c := validConfig()
				unset(&c)
				err := c.Validate()
				if err == nil || !strings.Contains(err.Error(), setting) {
					t.Fatalf("Validate() = %v, want an error naming %s", err, setting)
				}
				// The message names the setting, never a value.
				if strings.Contains(err.Error(), "acmecorp") {
					t.Fatalf("the error carries a setting's value: %v", err)
				}
			})
		}
	})
}

// TestValidate_NoSigningKeyRequired: BFF token minting is gone, so a config
// with every other required field and no BFF_TASK_SIGNING_KEY boots.
func TestValidate_NoSigningKeyRequired(t *testing.T) {
	t.Setenv("BFF_TASK_SIGNING_KEY", "")
	t.Setenv("BFF_TASK_SIGNING_KEY_PATH", "")
	if err := validConfig().Validate(); err != nil {
		t.Fatalf("Validate() = %v, want nil with no signing key", err)
	}
}

// A settled coding Component is deleted only after two no-pod reads at least
// CODING_AGENT_SETTLE_GRACE apart; 5m unless set.
func TestLoad_CodingAgentSettleGrace(t *testing.T) {
	setMinimalEnv(t)
	t.Setenv("CODING_AGENT_SETTLE_GRACE", "")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.CodingAgentSettleGrace != 5*time.Minute {
		t.Fatalf("default CodingAgentSettleGrace = %v, want 5m", cfg.CodingAgentSettleGrace)
	}
	t.Setenv("CODING_AGENT_SETTLE_GRACE", "90s")
	if cfg, err = Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.CodingAgentSettleGrace != 90*time.Second {
		t.Fatalf("CodingAgentSettleGrace = %v, want 90s", cfg.CodingAgentSettleGrace)
	}
}

// OpenChoreo stores secret values on the ClusterDataPlane "default" (the plane
// the install creates) unless SECRET_TARGET_PLANE_* names another.
func TestLoad_SecretTargetPlane(t *testing.T) {
	setMinimalEnv(t)
	t.Setenv("SECRET_TARGET_PLANE_KIND", "")
	t.Setenv("SECRET_TARGET_PLANE_NAME", "")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.SecretTargetPlane != (SecretTargetPlaneConfig{Kind: "ClusterDataPlane", Name: "default"}) {
		t.Fatalf("default SecretTargetPlane = %+v, want ClusterDataPlane/default", cfg.SecretTargetPlane)
	}
	t.Setenv("SECRET_TARGET_PLANE_KIND", "DataPlane")
	t.Setenv("SECRET_TARGET_PLANE_NAME", "edge")
	if cfg, err = Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.SecretTargetPlane != (SecretTargetPlaneConfig{Kind: "DataPlane", Name: "edge"}) {
		t.Fatalf("SecretTargetPlane = %+v, want DataPlane/edge", cfg.SecretTargetPlane)
	}
}

// U1: a finished coding-agent Job is kept 600s unless CODING_AGENT_JOB_TTL says
// otherwise.
func TestLoad_CodingAgentJobTTL(t *testing.T) {
	setMinimalEnv(t)
	t.Setenv("CODING_AGENT_JOB_TTL", "")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.CodingAgentJobTTL != 600*time.Second {
		t.Fatalf("default CodingAgentJobTTL = %v, want 600s", cfg.CodingAgentJobTTL)
	}
	t.Setenv("CODING_AGENT_JOB_TTL", "15m")
	if cfg, err = Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.CodingAgentJobTTL != 15*time.Minute {
		t.Fatalf("CodingAgentJobTTL = %v, want 15m", cfg.CodingAgentJobTTL)
	}
	t.Setenv("CODING_AGENT_JOB_TTL", "ten minutes")
	if _, err := Load(); err == nil {
		t.Fatal("an unparseable CODING_AGENT_JOB_TTL must fail Load")
	}
}

// A TTL that, plus OpenChoreo's re-create lag (up to 13 min on Cloud), passes
// the 30-min apply cap would fail every re-dispatch `not_applied`: boot refuses
// it, naming the key and never the value.
func TestLoad_CodingAgentJobTTLApplyCapCoupling(t *testing.T) {
	setMinimalEnv(t)
	t.Setenv("CODING_AGENT_JOB_TTL", "17m")
	if _, err := Load(); err != nil {
		t.Fatalf("17m is the largest allowed TTL: %v", err)
	}
	t.Setenv("CODING_AGENT_JOB_TTL", "17m1s")
	_, err := Load()
	if err == nil {
		t.Fatal("a TTL past the apply-cap coupling must fail Load")
	}
	if !strings.Contains(err.Error(), "CODING_AGENT_JOB_TTL") || strings.Contains(err.Error(), "17m1s") {
		t.Fatalf("error must name the key, never the value: %v", err)
	}
}

func TestConfig_ReadsNoOpenBaoEnv(t *testing.T) {
	setMinimalEnv(t)
	const sentinel = "openbao-sentinel"
	for _, k := range []string{"OPENBAO_ADDR", "OPENBAO_TOKEN", "OPENBAO_AUTH_ROLE", "OPENBAO_AUTH_MOUNT", "OPENBAO_AUTH_TOKEN_PATH"} {
		t.Setenv(k, sentinel)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if strings.Contains(fmt.Sprintf("%+v", cfg), sentinel) {
		t.Fatal("an OPENBAO_* value reached the config; aep-api talks to no OpenBao")
	}
}

// setRequiredLoadEnv sets the env vars Load() needs to reach cfg.Validate()
// without a "configuration errors" failure, so a test can isolate one
// optional field's wiring.
func setRequiredLoadEnv(t *testing.T) {
	t.Helper()
	t.Setenv("PLATFORM_API_SERVICE_BASE_URL", "https://platform-api.example")
	t.Setenv("DATABASE_URL", "postgres://user:pass@localhost:5432/aep")
	t.Setenv("JWKS_URL", "https://thunder.example/oauth2/jwks")
	setIDPClaimsEnv(t)
	t.Setenv("PLATFORM_IDP_ORG_HANDLE", "acmecorp")
	t.Setenv("PLATFORM_IDP_ORG_NAMESPACE", "default")
	t.Setenv("PLATFORM_IDP_ORG_PUBLISHER_SECRET", "p")
	t.Setenv("PLATFORM_IDP_ORG_STUDIO_SECRET", "s")
	t.Setenv("BFF_TASK_SIGNING_KEY", "-----BEGIN KEY-----\nx\n-----END KEY-----")
}

// TestLoad_SREHandoff pins the handoff's env wiring: a key is enabled, none
// is disabled, and a short key is refused.
func TestLoad_SREHandoff(t *testing.T) {
	key := strings.Repeat("a", 64)

	t.Run("a key is enabled", func(t *testing.T) {
		setRequiredLoadEnv(t)
		t.Setenv("SRE_HANDOFF_TOKEN", key)
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load() error = %v, want nil", err)
		}
		if !cfg.SREHandoff.Enabled() || cfg.SREHandoff.Token != key {
			t.Fatalf("SREHandoff = %+v, want enabled", cfg.SREHandoff)
		}
	})

	t.Run("no key is disabled", func(t *testing.T) {
		setRequiredLoadEnv(t)
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load() error = %v, want nil", err)
		}
		if cfg.SREHandoff.Enabled() {
			t.Fatal("SREHandoff.Enabled() = true with nothing set")
		}
	})

	t.Run("a short key is refused", func(t *testing.T) {
		setRequiredLoadEnv(t)
		t.Setenv("SRE_HANDOFF_TOKEN", "too-short")
		if _, err := Load(); err == nil || !strings.Contains(err.Error(), "SRE_HANDOFF_TOKEN") {
			t.Fatalf("Load() error = %v, want an SRE_HANDOFF_TOKEN error", err)
		}
	})
}

func TestLoad_CodingAgentCPURequest(t *testing.T) {
	setMinimalEnv(t)
	t.Setenv("CODING_AGENT_CPU_REQUEST", "")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.CodingAgentCPURequest != "500m" {
		t.Fatalf("default CodingAgentCPURequest = %q, want 500m", cfg.CodingAgentCPURequest)
	}
	t.Setenv("CODING_AGENT_CPU_REQUEST", "250m")
	if cfg, err = Load(); err != nil || cfg.CodingAgentCPURequest != "250m" {
		t.Fatalf("Load = %q, %v; want 250m", cfg.CodingAgentCPURequest, err)
	}
	for in, want := range map[string]string{"0.5": "500m", "1000m": "1", "0.25": "250m", "1": "1"} {
		t.Setenv("CODING_AGENT_CPU_REQUEST", in)
		if cfg, err = Load(); err != nil || cfg.CodingAgentCPURequest != want {
			t.Fatalf("%q -> %q, %v; want %q", in, cfg.CodingAgentCPURequest, err, want)
		}
	}
	t.Setenv("CODING_AGENT_CPU_REQUEST", "2066035336255469781")
	if _, err := Load(); err == nil {
		t.Fatal("an overflowing quantity must fail Load")
	}
	const secretish = "bogus-cpu-value-xyz"
	for _, bad := range []string{secretish, "0", "-1", "4", "3001m", "1.5.2", "0m"} {
		t.Setenv("CODING_AGENT_CPU_REQUEST", bad)
		_, err := Load()
		if err == nil {
			t.Fatalf("%q must fail Load", bad)
		}
		if !strings.Contains(err.Error(), "CODING_AGENT_CPU_REQUEST") {
			t.Fatalf("%q: error must name the key: %v", bad, err)
		}
		if len(bad) > 5 && strings.Contains(err.Error(), bad) {
			t.Fatalf("%q: error must not echo the value: %v", bad, err)
		}
	}
}

// CODING_AGENT_DEADLINE and CODING_AGENT_VALIDATION_DEADLINE are unset by
// default (zero: the delivery domain's defaults apply), take a Go duration, and
// refuse anything non-positive or past MaxCodingAgentDeadline naming the key.
func TestLoad_CodingAgentDeadlines(t *testing.T) {
	setMinimalEnv(t)
	t.Setenv("CODING_AGENT_DEADLINE", "")
	t.Setenv("CODING_AGENT_VALIDATION_DEADLINE", "")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.CodingAgentDeadline != 0 || cfg.CodingAgentValidationDeadline != 0 {
		t.Fatalf("unset deadlines = %v / %v, want zero", cfg.CodingAgentDeadline, cfg.CodingAgentValidationDeadline)
	}

	t.Setenv("CODING_AGENT_DEADLINE", "5h")
	t.Setenv("CODING_AGENT_VALIDATION_DEADLINE", "150m")
	if cfg, err = Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.CodingAgentDeadline != 5*time.Hour || cfg.CodingAgentValidationDeadline != 150*time.Minute {
		t.Fatalf("deadlines = %v / %v, want 5h / 2h30m", cfg.CodingAgentDeadline, cfg.CodingAgentValidationDeadline)
	}

	for _, key := range []string{"CODING_AGENT_DEADLINE", "CODING_AGENT_VALIDATION_DEADLINE"} {
		for _, bad := range []string{"0", "-1h", "13h", "five hours"} {
			t.Setenv("CODING_AGENT_DEADLINE", "")
			t.Setenv("CODING_AGENT_VALIDATION_DEADLINE", "")
			t.Setenv(key, bad)
			_, err := Load()
			if err == nil {
				t.Fatalf("%s=%q: Load succeeded", key, bad)
			}
			if !strings.Contains(err.Error(), key) || strings.Count(err.Error(), key) != 1 {
				t.Fatalf("%s=%q: error must name the key once, got %v", key, bad, err)
			}
		}
	}
}

// setIDPClaimsEnv sets the platform IdP's claim settings (an Asgardeo
// organization's), which Load requires and has no defaults for.
func setIDPClaimsEnv(t *testing.T) {
	t.Helper()
	t.Setenv("PLATFORM_IDP_CLAIMS_ORG_HANDLE", "org_handle")
	t.Setenv("PLATFORM_IDP_CLAIMS_ORG_ID", "org_id")
	t.Setenv("PLATFORM_IDP_CLAIMS_ORG_NAME", "org_name")
	t.Setenv("PLATFORM_IDP_CLAIMS_CALLER_TYPE_CLAIM", "aut")
	t.Setenv("PLATFORM_IDP_CLAIMS_CALLER_TYPE_MACHINE", "APPLICATION")
	t.Setenv("PLATFORM_IDP_CLAIMS_CALLER_TYPE_USER", "APPLICATION_USER")
}

// The audience rule says what the IdP of generated apps puts in a token's
// `aud`. A ThunderID's is the default, so an install that sets nothing keeps
// what it had; a rule this build does not know stops the boot and names the
// variable, because a rule taken for another pins every API behind sign-in to
// an audience its tokens never carry.
func TestLoad_EnvironmentIDPAudienceRule(t *testing.T) {
	for name, tc := range map[string]struct {
		env  string
		want AudienceRule
	}{
		"unset is resource":  {"", AudienceRuleResource},
		"blank is resource":  {"   ", AudienceRuleResource},
		"resource":           {"resource", AudienceRuleResource},
		"client-id":          {"client-id", AudienceRuleClientID},
		"client-id, trimmed": {" client-id ", AudienceRuleClientID},
	} {
		t.Run(name, func(t *testing.T) {
			setMinimalEnv(t)
			// The client-id rule needs imported (a ThunderID refuses it), and
			// imported needs the client-id rule.
			if tc.want == AudienceRuleClientID {
				t.Setenv("ENVIRONMENT_IDP_OBJECTS", "imported")
			}
			t.Setenv("ENVIRONMENT_IDP_AUDIENCE_RULE", tc.env)
			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.EnvironmentIDP.AudienceRule != tc.want {
				t.Fatalf("AudienceRule = %q, want %q", cfg.EnvironmentIDP.AudienceRule, tc.want)
			}
		})
	}
	// imported with the resource rule would pin every API behind sign-in to
	// an identifier the admin's IdP has no API resource for.
	t.Run("imported refuses the resource rule", func(t *testing.T) {
		setMinimalEnv(t)
		t.Setenv("ENVIRONMENT_IDP_OBJECTS", "imported")
		_, err := Load()
		if err == nil || !strings.Contains(err.Error(), "ENVIRONMENT_IDP_AUDIENCE_RULE=resource") {
			t.Fatalf("Load error = %v, want one naming the resource rule", err)
		}
	})
	t.Run("an unknown rule is refused by name", func(t *testing.T) {
		setMinimalEnv(t)
		t.Setenv("ENVIRONMENT_IDP_AUDIENCE_RULE", "client_id")
		_, err := Load()
		if err == nil || !strings.Contains(err.Error(), "ENVIRONMENT_IDP_AUDIENCE_RULE") {
			t.Fatalf("Load error = %v, want one naming ENVIRONMENT_IDP_AUDIENCE_RULE", err)
		}
	})
	// The default is Load's alone. A Config built without it names no rule,
	// and Validate says so rather than assuming one.
	t.Run("a config with no rule is refused", func(t *testing.T) {
		c := validConfig()
		c.EnvironmentIDP.AudienceRule = ""
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "ENVIRONMENT_IDP_AUDIENCE_RULE") {
			t.Fatalf("Validate() = %v, want an error naming ENVIRONMENT_IDP_AUDIENCE_RULE", err)
		}
	})
}

// Who creates the objects on the IdP of generated apps. A ThunderID that AE
// administers is the default, so an install that sets nothing keeps what it
// had; a value this build does not know stops the boot and names the
// variable, because AE would otherwise guess whether it may write to the IdP.
func TestLoad_EnvironmentIDPObjects(t *testing.T) {
	for name, tc := range map[string]struct {
		env  string
		want EnvironmentObjects
	}{
		"unset is thunder":  {"", EnvironmentObjectsThunder},
		"blank is thunder":  {"   ", EnvironmentObjectsThunder},
		"thunder":           {"thunder", EnvironmentObjectsThunder},
		"imported":          {"imported", EnvironmentObjectsImported},
		"imported, trimmed": {" imported ", EnvironmentObjectsImported},
	} {
		t.Run(name, func(t *testing.T) {
			setMinimalEnv(t)
			t.Setenv("ENVIRONMENT_IDP_OBJECTS", tc.env)
			if tc.want == EnvironmentObjectsImported {
				t.Setenv("ENVIRONMENT_IDP_AUDIENCE_RULE", "client-id")
			}
			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.EnvironmentIDP.Objects != tc.want {
				t.Fatalf("Objects = %q, want %q", cfg.EnvironmentIDP.Objects, tc.want)
			}
		})
	}
	t.Run("an unknown value is refused by name", func(t *testing.T) {
		setMinimalEnv(t)
		t.Setenv("ENVIRONMENT_IDP_OBJECTS", "asgardeo")
		_, err := Load()
		if err == nil || !strings.Contains(err.Error(), "ENVIRONMENT_IDP_OBJECTS") {
			t.Fatalf("Load error = %v, want one naming ENVIRONMENT_IDP_OBJECTS", err)
		}
	})
	// A ThunderID cannot put the client id in `aud` or issue a prefixed scope,
	// so either setting beside thunder is refused by name.
	t.Run("thunder refuses the client-id rule and a scope prefix", func(t *testing.T) {
		for name, set := range map[string]func(*Config){
			"client-id rule": func(c *Config) { c.EnvironmentIDP.AudienceRule = AudienceRuleClientID },
			"scope prefix":   func(c *Config) { c.EnvironmentIDP.ScopePrefix = "{project}:" },
		} {
			c := validConfig()
			set(&c)
			if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "ENVIRONMENT_IDP_OBJECTS is thunder") {
				t.Errorf("%s: Validate() = %v, want an error naming ENVIRONMENT_IDP_OBJECTS", name, err)
			}
		}
	})
	t.Run("a config with no value is refused", func(t *testing.T) {
		c := validConfig()
		c.EnvironmentIDP.Objects = ""
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "ENVIRONMENT_IDP_OBJECTS") {
			t.Fatalf("Validate() = %v, want an error naming ENVIRONMENT_IDP_OBJECTS", err)
		}
	})
}

// The scope prefix is what an IdP that needs unique scope names has before
// each permission scope. An install that sets nothing has none, which is a
// ThunderID's case. A set value names the project, because a prefix two
// projects share makes their scopes one name on the IdP.
func TestLoad_EnvironmentIDPScopePrefix(t *testing.T) {
	for name, tc := range map[string]struct {
		env     string
		project string
		want    string
	}{
		"unset is no prefix":            {"", "notes", ""},
		"blank is no prefix":            {"   ", "notes", ""},
		"the project":                   {"{project}:", "notes", "notes:"},
		"a label before the project":    {"ae1:{project}:", "notes", "ae1:notes:"},
		"trimmed":                       {" {project}: ", "notes", "notes:"},
		"the project's name, lowercase": {"{project}:", "Notes", "notes:"},
		"a path form":                   {"ae/{project}/", "notes", "ae/notes/"},
		"a dot after the project":       {"{project}.", "notes", "notes."},
		"underscores as the fences":     {"ae1_{project}_", "notes", "ae1_notes_"},
	} {
		t.Run(name, func(t *testing.T) {
			setMinimalEnv(t)
			// imported: a prefix is refused on a ThunderID.
			t.Setenv("ENVIRONMENT_IDP_OBJECTS", "imported")
			t.Setenv("ENVIRONMENT_IDP_AUDIENCE_RULE", "client-id")
			t.Setenv("ENVIRONMENT_IDP_SCOPE_PREFIX", tc.env)
			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if got := cfg.EnvironmentIDP.ScopePrefix.For(tc.project); got != tc.want {
				t.Fatalf("ScopePrefix.For(%q) = %q, want %q", tc.project, got, tc.want)
			}
		})
	}
	for name, env := range map[string]string{
		"no project in it":  "ae1:",
		"the project twice": "{project}:{project}:",
		// A project's name can hold `-`, a letter or a digit, so none of them
		// says where the name ends: `notes` + `x-claims:read` and `notes-x` +
		// `claims:read` would be one name.
		"a hyphen after the project": "{project}-",
		"a letter after the project": "{project}x:",
		"nothing after the project":  "ae1:{project}",
		// The same, before the project: `ae{project}:` with project `1x`
		// and `ae1{project}:` with project `x` are both `ae1x:`.
		"a letter before the project": "ae{project}:",
		"a hyphen before the project": "ae1-{project}:",
		"a space":                     "ae {project}:",
		"a quote":                     `"{project}:`,
		"another placeholder":         "{org}-{project}:",
		"an unclosed brace":           "{project:",
		"a character not in ASCII":    "é{project}:",
	} {
		t.Run(name+" is refused by name", func(t *testing.T) {
			setMinimalEnv(t)
			// imported, so the refusal is the prefix's own rule, not the
			// ThunderID one that refuses every prefix.
			t.Setenv("ENVIRONMENT_IDP_OBJECTS", "imported")
			t.Setenv("ENVIRONMENT_IDP_SCOPE_PREFIX", env)
			_, err := Load()
			if err == nil || !strings.Contains(err.Error(), "ENVIRONMENT_IDP_SCOPE_PREFIX") {
				t.Fatalf("Load error = %v, want one naming ENVIRONMENT_IDP_SCOPE_PREFIX", err)
			}
		})
	}
}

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

package openchoreo

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newTestEnvironmentClient(t *testing.T, srv *httptest.Server) EnvironmentClient {
	t.Helper()
	return NewEnvironmentClient(Config{BaseURL: srv.URL})
}

func TestEnvironmentClient_List_ReadsAnnotationsAndIsProduction(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		writeJSON(t, w, http.StatusOK, map[string]any{
			"items": []any{
				map[string]any{
					"metadata": map[string]any{
						"name": "production",
						"annotations": map[string]string{
							"openchoreo.dev/display-name": "Production",
							"aep.wso2.com/validation":     "on",
						},
					},
					"spec": map[string]any{"isProduction": true},
				},
			},
			"pagination": map[string]any{},
		})
	}))
	defer srv.Close()

	got, err := newTestEnvironmentClient(t, srv).List(context.Background(), "acme")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if gotPath != "/api/v1/namespaces/acme/environments" {
		t.Fatalf("path = %q, want /api/v1/namespaces/acme/environments", gotPath)
	}
	want := EnvironmentInfo{
		Name:         "production",
		DisplayName:  "Production",
		IsProduction: true,
		Validation:   "on",
	}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("List = %#v, want [%+v]", got, want)
	}
}

func TestEnvironmentClient_List_DisplayNameAnnotationAbsent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, http.StatusOK, map[string]any{
			"items": []any{
				map[string]any{
					"metadata": map[string]any{
						"name": "staging-local",
						"annotations": map[string]string{
							"aep.wso2.com/validation": "on",
						},
					},
					"spec": map[string]any{"isProduction": false},
				},
			},
			"pagination": map[string]any{},
		})
	}))
	defer srv.Close()

	got, err := newTestEnvironmentClient(t, srv).List(context.Background(), "acme")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	// The client is a plain read: an absent display-name annotation is an
	// empty string here. The titlecased fallback is provisioning.Service's
	// job, not this client's.
	if len(got) != 1 || got[0].DisplayName != "" {
		t.Fatalf("List = %#v, want DisplayName empty", got)
	}
	if got[0].Validation != "on" {
		t.Fatalf("List = %#v, want Validation=on", got)
	}
}

func TestEnvironmentClient_List_ValidationAnnotationAbsent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, http.StatusOK, map[string]any{
			"items": []any{
				map[string]any{
					"metadata": map[string]any{
						"name": "staging-local",
						"annotations": map[string]string{
							"openchoreo.dev/display-name": "Staging Local",
						},
					},
					"spec": map[string]any{"isProduction": false},
				},
			},
			"pagination": map[string]any{},
		})
	}))
	defer srv.Close()

	got, err := newTestEnvironmentClient(t, srv).List(context.Background(), "acme")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	// The client is a plain read: an absent validation annotation is an
	// empty string here. The absent/unrecognised-is-off default is
	// provisioning.Service's job, not this client's.
	if len(got) != 1 || got[0].Validation != "" {
		t.Fatalf("List = %#v, want Validation empty", got)
	}
	if got[0].DisplayName != "Staging Local" {
		t.Fatalf("List = %#v, want DisplayName=Staging Local", got)
	}
}

func TestEnvironmentClient_List_SpecNil(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, http.StatusOK, map[string]any{
			"items": []any{
				map[string]any{
					"metadata": map[string]any{"name": "sandbox"},
				},
			},
			"pagination": map[string]any{},
		})
	}))
	defer srv.Close()

	got, err := newTestEnvironmentClient(t, srv).List(context.Background(), "acme")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 1 || got[0].IsProduction {
		t.Fatalf("List = %#v, want IsProduction=false with spec entirely absent (no panic)", got)
	}
}

func TestEnvironmentClient_List_IsProductionNil(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, http.StatusOK, map[string]any{
			"items": []any{
				map[string]any{
					"metadata": map[string]any{"name": "sandbox"},
					"spec":     map[string]any{},
				},
			},
			"pagination": map[string]any{},
		})
	}))
	defer srv.Close()

	got, err := newTestEnvironmentClient(t, srv).List(context.Background(), "acme")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 1 || got[0].IsProduction {
		t.Fatalf("List = %#v, want IsProduction=false with spec.isProduction absent (no panic)", got)
	}
}

func TestEnvironmentClient_List_IsProductionTrue(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, http.StatusOK, map[string]any{
			"items": []any{
				map[string]any{
					"metadata": map[string]any{"name": "production"},
					"spec":     map[string]any{"isProduction": true},
				},
			},
			"pagination": map[string]any{},
		})
	}))
	defer srv.Close()

	got, err := newTestEnvironmentClient(t, srv).List(context.Background(), "acme")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 1 || !got[0].IsProduction {
		t.Fatalf("List = %#v, want IsProduction=true", got)
	}
}

func TestEnvironmentClient_List_EmptyOrg(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		t.Errorf("empty org must not call OC, got %s %s", r.Method, r.URL.Path)
	}))
	defer srv.Close()

	got, err := newTestEnvironmentClient(t, srv).List(context.Background(), "")
	if err != nil {
		t.Fatalf("List empty org: %v", err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("empty org = %#v, want non-nil empty slice", got)
	}
	if called {
		t.Fatal("empty org must not hit OC")
	}
}

func TestEnvironmentClient_List_NonOK(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, http.StatusForbidden, map[string]any{"error": "denied"})
	}))
	defer srv.Close()

	_, err := newTestEnvironmentClient(t, srv).List(context.Background(), "acme")
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("want ErrForbidden, got %v", err)
	}
}

// ---- the IdP binding --------------------------------------------------------

// The binding is read off the Environment's annotations, which is the only one
// of its three projections aep-api can reach: it runs outside the cluster, so
// the ConfigMap and the Secret the same script writes are both invisible to it.
func TestEnvironmentClient_GetIDPBinding_ReadsTheAnnotations(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		writeJSON(t, w, http.StatusOK, map[string]any{
			"metadata": map[string]any{
				"name": "default",
				"annotations": map[string]string{
					"aep.wso2.com/idp-issuer":                         "http://default-idp.amp.localhost:8080",
					"aep.wso2.com/idp-admin-url":                      "http://thunder-acme-default-service.thunder-acme-default.svc.cluster.local:8090",
					"aep.wso2.com/thunder-system-resource-identifier": "http://default-idp.amp.localhost:8080/mcp",
					"aep.wso2.com/idp-secret-ref":                     "idp-binding-acme-default",
					"aep.wso2.com/idp-binding":                        "idp-binding-acme-default",
					"openchoreo.dev/description":                      "an unrelated annotation",
				},
			},
		})
	}))
	defer srv.Close()

	got, err := newTestEnvironmentClient(t, srv).GetIDPBinding(context.Background(), "acme", "default")
	if err != nil {
		t.Fatalf("GetIDPBinding: %v", err)
	}
	if gotPath != "/api/v1/namespaces/acme/environments/default" {
		t.Fatalf("path = %q", gotPath)
	}
	want := IDPBinding{
		OrgID: "acme", Environment: "default",
		Issuer:                   "http://default-idp.amp.localhost:8080",
		AdminURL:                 "http://thunder-acme-default-service.thunder-acme-default.svc.cluster.local:8090",
		SystemResourceIdentifier: "http://default-idp.amp.localhost:8080/mcp",
		SecretRef:                "idp-binding-acme-default",
		Name:                     "idp-binding-acme-default",
	}
	if got != want {
		t.Fatalf("binding =\n%+v\nwant\n%+v", got, want)
	}
}

// An environment with no binding is ErrNoIDPBinding, not a transport error
// and not a zero-valued binding: "provision one" and "retry" are opposite
// recoveries, and a zero binding would send a mint at an empty issuer.
func TestEnvironmentClient_GetIDPBinding_UnboundEnvironment(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, http.StatusOK, map[string]any{
			"metadata": map[string]any{"name": "staging"},
		})
	}))
	defer srv.Close()

	_, err := newTestEnvironmentClient(t, srv).GetIDPBinding(context.Background(), "acme", "staging")
	if !errors.Is(err, ErrNoIDPBinding) {
		t.Fatalf("want ErrNoIDPBinding, got %v", err)
	}
	// The issuer is the one field every binding has, so it is what an
	// unbound environment is reported as missing.
	for _, want := range []string{"acme/staging", annIDPIssuer} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("the error must name the environment and what it lacks (%q), got: %v", want, err)
		}
	}
}

// A HALF-written binding is treated as absent. Every required field feeds the
// mint, and a mint missing the resource indicator is the silent trap this
// platform has already been bitten by: the token endpoint answers 200 with a
// scope-less token, and every admin call 403s with nothing saying why.
func TestEnvironmentClient_GetIDPBinding_PartialBindingIsAbsent(t *testing.T) {
	for name, annotations := range map[string]map[string]string{
		"no resource indicator": {
			"aep.wso2.com/idp-issuer":     "http://default-idp.amp.localhost:8080",
			"aep.wso2.com/idp-secret-ref": "idp-binding-acme-default",
		},
		"no credential reference": {
			"aep.wso2.com/idp-issuer":                         "http://default-idp.amp.localhost:8080",
			"aep.wso2.com/thunder-system-resource-identifier": "http://default-idp.amp.localhost:8080/mcp",
		},
		"no issuer": {
			"aep.wso2.com/thunder-system-resource-identifier": "http://default-idp.amp.localhost:8080/mcp",
			"aep.wso2.com/idp-secret-ref":                     "idp-binding-acme-default",
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := idpBindingFromAnnotations("acme", "default", annotations)
			if !errors.Is(err, ErrNoIDPBinding) {
				t.Fatalf("want ErrNoIDPBinding for a %s, got %v", name, err)
			}
		})
	}
}

// An issuer alone is the record of an IdP AE holds no admin credential for
// (objects imported): it parses, with no credential fields, and the caller's
// setting decides whether that is acceptable.
func TestEnvironmentClient_GetIDPBinding_AnIssuerAloneHasNoCredential(t *testing.T) {
	got, err := idpBindingFromAnnotations("acme", "default", map[string]string{
		"aep.wso2.com/idp-issuer":  "https://api.asgardeo.io/t/acme-dev/oauth2/token",
		"aep.wso2.com/idp-binding": "idp-binding-acme-default",
	})
	if err != nil {
		t.Fatalf("an issuer-only binding must parse: %v", err)
	}
	if got.SecretRef != "" || got.SystemResourceIdentifier != "" {
		t.Fatalf("credential fields = %q / %q, want both empty", got.SecretRef, got.SystemResourceIdentifier)
	}
	if got.Issuer != "https://api.asgardeo.io/t/acme-dev/oauth2/token" || got.Name != "idp-binding-acme-default" {
		t.Fatalf("binding = %#v", got)
	}
}

// The admin URL is optional: a caller that reaches the instance at its public
// issuer needs no in-cluster address, and refusing the binding for a missing one
// would make the whole feature unusable from outside the cluster.
func TestEnvironmentClient_GetIDPBinding_AdminURLIsOptional(t *testing.T) {
	got, err := idpBindingFromAnnotations("acme", "default", map[string]string{
		"aep.wso2.com/idp-issuer":                         "http://default-idp.amp.localhost:8080",
		"aep.wso2.com/thunder-system-resource-identifier": "http://default-idp.amp.localhost:8080/mcp",
		"aep.wso2.com/idp-secret-ref":                     "idp-binding-acme-default",
	})
	if err != nil {
		t.Fatalf("a binding with no admin URL must still be usable: %v", err)
	}
	if got.AdminURL != "" {
		t.Fatalf("adminURL = %q, want empty", got.AdminURL)
	}
}

func TestAIGatewayBindingFromAnnotations(t *testing.T) {
	ann := map[string]string{
		annAIGatewayEndpoint: "http://ai-gateway.amp.localhost:8084",
		annAIGatewayAdminURL: "http://api.amp.localhost:8080/api/v1",
		annAIGatewayGateway:  "gw-uuid",
		annAIGatewayBinding:  "ai-gateway-default-default",
	}
	got, err := aiGatewayBindingFromAnnotations("default", "default", ann)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got.Endpoint != "http://ai-gateway.amp.localhost:8084" {
		t.Errorf("Endpoint = %q", got.Endpoint)
	}
	if got.GatewayID != "gw-uuid" || got.AdminURL != "http://api.amp.localhost:8080/api/v1" {
		t.Errorf("binding = %+v", got)
	}
	if got.OrgID != "default" || got.Environment != "default" {
		t.Errorf("binding lost its coordinates: %+v", got)
	}
}

// A half-written record must read as ABSENT, not as usable. An endpoint with no
// gateway id cannot bind an agent to a provider, and the failure would surface
// several calls later as a 4xx naming none of this.
func TestAIGatewayBindingHalfWrittenIsAbsent(t *testing.T) {
	for _, missing := range []string{annAIGatewayEndpoint, annAIGatewayAdminURL, annAIGatewayGateway} {
		ann := map[string]string{
			annAIGatewayEndpoint: "http://ai-gateway.amp.localhost:8084",
			annAIGatewayAdminURL: "http://api.amp.localhost:8080/api/v1",
			annAIGatewayGateway:  "gw-uuid",
		}
		delete(ann, missing)
		if _, err := aiGatewayBindingFromAnnotations("default", "default", ann); !errors.Is(err, ErrNoAIGatewayBinding) {
			t.Errorf("without %s: err = %v, want ErrNoAIGatewayBinding", missing, err)
		}
	}
}

// No annotations at all is the ordinary state of an environment nobody has
// provisioned for Agent Manager. It is not an error condition.
func TestAIGatewayBindingAbsentEntirely(t *testing.T) {
	if _, err := aiGatewayBindingFromAnnotations("default", "default", nil); !errors.Is(err, ErrNoAIGatewayBinding) {
		t.Fatalf("err = %v, want ErrNoAIGatewayBinding", err)
	}
}

// ---- the gateway assertion --------------------------------------------------

// Read off the SAME projection as the IdP binding, for the same reason: the
// annotations are the only copy of an environment-level fact this process can
// see. setup-environment-gateway.sh writes them when it provisions the
// environment gateway's signing keypair.
func TestEnvironmentClient_GetGatewayAssertion_ReadsTheAnnotations(t *testing.T) {
	const cert = "-----BEGIN CERTIFICATE-----\nMIIDazCCAlOgAwIB\n-----END CERTIFICATE-----"
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		writeJSON(t, w, http.StatusOK, map[string]any{
			"metadata": map[string]any{
				"name": "default",
				"annotations": map[string]string{
					"aep.wso2.com/gateway-assertion-issuer":      "aep-gateway-acme-default",
					"aep.wso2.com/gateway-assertion-header":      "x-jwt-assertion",
					"aep.wso2.com/gateway-assertion-certificate": cert,
					"aep.wso2.com/idp-issuer":                    "an unrelated annotation",
				},
			},
		})
	}))
	defer srv.Close()

	got, err := newTestEnvironmentClient(t, srv).GetGatewayAssertion(context.Background(), "acme", "default")
	if err != nil {
		t.Fatalf("GetGatewayAssertion: %v", err)
	}
	if gotPath != "/api/v1/namespaces/acme/environments/default" {
		t.Fatalf("path = %q", gotPath)
	}
	want := GatewayAssertion{
		OrgID: "acme", Environment: "default",
		Issuer:      "aep-gateway-acme-default",
		Header:      "x-jwt-assertion",
		Certificate: cert,
	}
	if got != want {
		t.Fatalf("assertion =\n%+v\nwant\n%+v", got, want)
	}
	if !got.Configured() {
		t.Fatal("a published certificate must report Configured")
	}
}

// An environment that publishes none is NOT an error, unlike a missing Thunder
// binding: every environment provisioned before assertions existed is in this
// state, and failing the deploy there would make the feature a breaking change.
func TestEnvironmentClient_GetGatewayAssertion_UnpublishedIsNotAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, http.StatusOK, map[string]any{
			"metadata": map[string]any{"name": "staging"},
		})
	}))
	defer srv.Close()

	got, err := newTestEnvironmentClient(t, srv).GetGatewayAssertion(context.Background(), "acme", "staging")
	if err != nil {
		t.Fatalf("an unpublished assertion must not be an error, got %v", err)
	}
	if got.Configured() {
		t.Fatal("nothing published, yet Configured")
	}
}

// A certificate with no issuer is reported ABSENT, not partial. A service
// handed one with no issuer to pin would accept any assertion that key happens
// to verify — the one outcome publishing the pair together is meant to prevent.
func TestGatewayAssertionFromAnnotations_CertWithoutIssuerIsAbsent(t *testing.T) {
	got := gatewayAssertionFromAnnotations("acme", "default", map[string]string{
		"aep.wso2.com/gateway-assertion-certificate": "-----BEGIN CERTIFICATE-----\nx\n-----END CERTIFICATE-----",
		"aep.wso2.com/gateway-assertion-header":      "x-jwt-assertion",
	})
	if got.Configured() {
		t.Fatalf("a certificate with no issuer must read as absent, got %+v", got)
	}
	if got.Certificate != "" || got.Header != "" {
		t.Fatalf("an absent assertion must carry nothing, got %+v", got)
	}
}

// ---- the gateway's key manager for the IdP ----------------------------------

// The gateway's installer publishes the NAME of the key manager it gave the
// gateway for the IdP of generated apps. An API behind end-user sign-in pins
// its tokens to that name, so the read hands back exactly what was published.
func TestEnvironmentClient_GetGatewayIDPKeyManager_ReadsTheAnnotation(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		writeJSON(t, w, http.StatusOK, map[string]any{
			"metadata": map[string]any{
				"name": "default",
				"annotations": map[string]string{
					"aep.wso2.com/gateway-idp-keymanager":   "  ThunderKeyManager ",
					"aep.wso2.com/gateway-assertion-issuer": "an unrelated annotation",
				},
			},
		})
	}))
	defer srv.Close()

	got, err := newTestEnvironmentClient(t, srv).GetGatewayIDPKeyManager(context.Background(), "acme", "default")
	if err != nil {
		t.Fatalf("GetGatewayIDPKeyManager: %v", err)
	}
	if gotPath != "/api/v1/namespaces/acme/environments/default" {
		t.Fatalf("path = %q", gotPath)
	}
	if got != "ThunderKeyManager" {
		t.Fatalf("key manager = %q, want the published name", got)
	}
}

// An environment that publishes none IS an error, unlike a missing assertion:
// "" handed to a deploy would compose an API that accepts the tokens of every
// key manager the gateway has. The error is its own, because the recovery is
// to run the gateway's installer again, not to retry the read.
func TestEnvironmentClient_GetGatewayIDPKeyManager_UnpublishedIsAnError(t *testing.T) {
	for name, annotations := range map[string]map[string]string{
		"no annotations": nil,
		"blank value":    {"aep.wso2.com/gateway-idp-keymanager": "  "},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				meta := map[string]any{"name": "staging"}
				if annotations != nil {
					meta["annotations"] = annotations
				}
				writeJSON(t, w, http.StatusOK, map[string]any{"metadata": meta})
			}))
			defer srv.Close()

			got, err := newTestEnvironmentClient(t, srv).GetGatewayIDPKeyManager(context.Background(), "acme", "staging")
			if !errors.Is(err, ErrNoGatewayIDPKeyManager) {
				t.Fatalf("err = %v, want ErrNoGatewayIDPKeyManager", err)
			}
			if got != "" {
				t.Fatalf("an unpublished key manager must read as no name, got %q", got)
			}
		})
	}
}

func TestAIGatewayBindingFromAnnotations_ConsoleURL(t *testing.T) {
	ann := map[string]string{
		annAIGatewayEndpoint: "http://ai-gateway.amp.localhost:8084",
		annAIGatewayAdminURL: "http://api.amp.localhost:8080/api/v1",
		annAIGatewayGateway:  "gw-uuid",
		annAMPConsoleURL:     "  http://console.amp.localhost:8080/ ",
	}
	got, err := aiGatewayBindingFromAnnotations("default", "development", ann)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got.ConsoleURL != "http://console.amp.localhost:8080" {
		t.Errorf("ConsoleURL = %q, want the trimmed URL without a trailing slash", got.ConsoleURL)
	}

	delete(ann, annAMPConsoleURL)
	got, err = aiGatewayBindingFromAnnotations("default", "development", ann)
	if err != nil {
		t.Fatalf("a binding without a console URL must still govern: %v", err)
	}
	if got.ConsoleURL != "" {
		t.Errorf("ConsoleURL = %q, want empty", got.ConsoleURL)
	}
}

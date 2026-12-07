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

package envidp

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"gopkg.in/yaml.v3"

	"github.com/wso2/aep/aectl/internal/oidc"
)

func TestGatewayNaming(t *testing.T) {
	if got, want := gatewayNamespace("acme", "prod"), "acme-prod"; got != want {
		t.Errorf("gatewayNamespace = %q, want %q", got, want)
	}
	if got, want := gatewayRelease("acme", "prod"), "api-platform-acme-prod"; got != want {
		t.Errorf("gatewayRelease = %q, want %q", got, want)
	}
	// env FIRST, org second — the chart derives its kgateway hostname this
	// way (see setup-environment-gateway.sh's own comment on why swapping the
	// order silently breaks the registered vhost).
	if got, want := gatewayHostname("acme", "prod", defaultGatewayBaseDomain), "prod-acme.gateway.localhost"; got != want {
		t.Errorf("gatewayHostname = %q, want %q", got, want)
	}
	if got, want := gatewayVhost("acme", "prod", defaultGatewayBaseDomain, "http", gatewayPlainPort), "http://prod-acme.gateway.localhost:19080"; got != want {
		t.Errorf("gatewayVhost = %q, want %q", got, want)
	}
	// A re-domained cluster moves the suffix and nothing else: env-org order
	// and the data-plane port are structure, not configuration.
	if got, want := gatewayVhost("acme", "prod", "gateway.10.0.0.5.sslip.io", "http", gatewayPlainPort),
		"http://prod-acme.gateway.10.0.0.5.sslip.io:19080"; got != want {
		t.Errorf("gatewayVhost with a configured base domain = %q, want %q", got, want)
	}
	if got, want := gatewayBackendJWTSecretName("api-platform-acme-prod"), "api-platform-acme-prod-backend-jwt"; got != want {
		t.Errorf("gatewayBackendJWTSecretName = %q, want %q", got, want)
	}
	// The doubled "gateway-gateway" is the chart's real Service name.
	if got, want := gatewayRuntimeService("api-platform-acme-prod"), "api-platform-acme-prod-gw-gateway-gateway-runtime"; got != want {
		t.Errorf("gatewayRuntimeService = %q, want %q", got, want)
	}
}

// The OTLP base aep-api composes AMP_OTEL_ENDPOINT from, verbatim. It must
// name the API Platform gateway's runtime (not the AI gateway, which 404s),
// in the environment's gateway namespace, and carry the /otel route — an
// exporter appends only /v1/traces.
func TestGatewayOTelEndpoint(t *testing.T) {
	got := gatewayOTelEndpoint("default", "development")
	want := "http://api-platform-default-development-gw-gateway-gateway-runtime.default-development:22893/otel"
	if got != want {
		t.Errorf("gatewayOTelEndpoint = %q, want %q", got, want)
	}
}

func TestEnsureEncryptionKey_GeneratesAnd32Bytes(t *testing.T) {
	client := fake.NewClientset()
	c := clients{k8s: client}

	key, err := ensureEncryptionKey(context.Background(), c, "ns")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(key) != 32 {
		t.Errorf("key length = %d, want 32 (AES-256)", len(key))
	}
}

func TestEnsureEncryptionKey_PreservesExisting(t *testing.T) {
	existing := []byte("0123456789abcdef0123456789abcdef")[:32]
	client := fake.NewClientset(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: gatewayEncryptionSecretName, Namespace: "ns"},
		Data:       map[string][]byte{gatewayEncryptionSecretKey: existing},
	})
	c := clients{k8s: client}

	key, err := ensureEncryptionKey(context.Background(), c, "ns")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if string(key) != string(existing) {
		t.Error("ensureEncryptionKey rotated an existing key instead of preserving it")
	}
}

func TestEnsureBackendJWTKeypair_GeneratesValidCertAndKey(t *testing.T) {
	client := fake.NewClientset()
	c := clients{k8s: client}

	assert, keyPEM, err := ensureBackendJWTKeypair(context.Background(), c, "ns", "api-platform-acme-prod", "acme", "prod")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if assert.issuer != "aep-gateway-acme-prod" {
		t.Errorf("issuer = %q, want aep-gateway-acme-prod", assert.issuer)
	}
	if assert.header != "x-jwt-assertion" {
		t.Errorf("header = %q, want x-jwt-assertion", assert.header)
	}

	certBlock, _ := pem.Decode([]byte(assert.certificate))
	if certBlock == nil || certBlock.Type != "CERTIFICATE" {
		t.Fatalf("certificate is not a valid PEM CERTIFICATE block: %q", assert.certificate)
	}
	cert, err := x509.ParseCertificate(certBlock.Bytes)
	if err != nil {
		t.Fatalf("parse certificate: %v", err)
	}
	if cert.Subject.CommonName != assert.issuer {
		t.Errorf("certificate CN = %q, want %q", cert.Subject.CommonName, assert.issuer)
	}

	keyBlock, _ := pem.Decode([]byte(keyPEM))
	if keyBlock == nil || keyBlock.Type != "RSA PRIVATE KEY" {
		t.Fatalf("key is not a valid PEM RSA PRIVATE KEY block: %q", keyPEM)
	}
}

func TestEnsureBackendJWTKeypair_PreservesExisting(t *testing.T) {
	client := fake.NewClientset()
	c := clients{k8s: client}

	assert1, key1, err := ensureBackendJWTKeypair(context.Background(), c, "ns", "api-platform-acme-prod", "acme", "prod")
	if err != nil {
		t.Fatalf("first call: unexpected error: %v", err)
	}
	assert2, key2, err := ensureBackendJWTKeypair(context.Background(), c, "ns", "api-platform-acme-prod", "acme", "prod")
	if err != nil {
		t.Fatalf("second call: unexpected error: %v", err)
	}
	if assert1.certificate != assert2.certificate || key1 != key2 {
		t.Error("ensureBackendJWTKeypair rotated an existing keypair instead of preserving it")
	}
}

func TestRenderGatewayValues(t *testing.T) {
	inst := &ThunderInstance{
		PublicURL: "http://default-idp.openchoreo.localhost:8080",
		AdminURL:  "http://thunder-default-default-service.thunder-default-default.svc.cluster.local:8090",
	}
	assert := assertion{issuer: "aep-gateway-default-default", header: "x-jwt-assertion"}
	cfg := Config{Org: "default", Env: "default"}
	values, err := renderGatewayValues(cfg, "default-default", thunderGatewayKeyManager(inst, thunderEndpoints(inst.PublicURL)), assert, "-----BEGIN RSA PRIVATE KEY-----\nABC\n-----END RSA PRIVATE KEY-----\n")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var parsed map[string]any
	if err := yaml.Unmarshal([]byte(values), &parsed); err != nil {
		t.Fatalf("rendered values is not valid YAML: %v\n%s", err, values)
	}

	apiGateway, _ := parsed["apiGateway"].(map[string]any)
	if apiGateway == nil || apiGateway["namespace"] != "default-default" {
		t.Errorf("apiGateway.namespace = %v, want default-default", apiGateway["namespace"])
	}

	bootstrap, _ := parsed["bootstrap"].(map[string]any)
	if bootstrap == nil || bootstrap["enabled"] != false {
		t.Errorf("bootstrap.enabled = %v, want false (this package never registers with Agent Manager)", bootstrap["enabled"])
	}
	if _, has := bootstrap["identityProviders"]; has {
		t.Error("bootstrap.identityProviders present, want absent when bootstrap.enabled is false")
	}

	// The three lines an environment ThunderID's key manager had before its
	// values came from the discovery document: they must not change.
	if !strings.Contains(values, "- name: ThunderKeyManager\n") {
		t.Errorf("rendered values missing the IdP key manager's name:\n%s", values)
	}
	if !strings.Contains(values, "issuer: http://default-idp.openchoreo.localhost:8080") {
		t.Errorf("rendered values missing the IdP key manager's issuer:\n%s", values)
	}
	if !strings.Contains(values, "uri: http://thunder-default-default-service.thunder-default-default.svc.cluster.local:8090/oauth2/jwks") {
		t.Errorf("rendered values missing the IdP key manager's JWKS URI:\n%s", values)
	}
	if !strings.Contains(values, "issuer: aep-gateway-default-default") {
		t.Errorf("rendered values missing backend-JWT assertion issuer:\n%s", values)
	}
	if !strings.Contains(values, "-----BEGIN RSA PRIVATE KEY-----") {
		t.Errorf("rendered values missing the indented signing key block:\n%s", values)
	}
}

// thunderEndpoints is the discovery document of an environment ThunderID
// whose issuer is issuer, as read on a live cluster: every endpoint sits
// under the public issuer, whatever address the document was fetched from.
func thunderEndpoints(issuer string) oidc.Endpoints {
	return oidc.Endpoints{Issuer: issuer, JWKSURL: issuer + "/oauth2/jwks", TokenURL: issuer + "/oauth2/token"}
}

// The key manager takes what the IdP's document names, so an IdP with
// another URL layout needs no change here: its JWKS path, on the address the
// gateway's pods reach the IdP at.
func TestRenderGatewayValues_KeyManagerFollowsTheDiscoveryDocument(t *testing.T) {
	inst := &ThunderInstance{
		PublicURL: "https://idp.example/t/acme/oauth2/token",
		AdminURL:  "http://idp-internal.idp.svc.cluster.local:9443",
	}
	idp := oidc.Endpoints{
		Issuer:   "https://idp.example/t/acme/oauth2/token",
		JWKSURL:  "https://idp.example/t/acme/oauth2/jwks",
		TokenURL: "https://idp.example/t/acme/oauth2/token",
	}
	values, err := renderGatewayValues(Config{Org: "default", Env: "default"}, "default-default", thunderGatewayKeyManager(inst, idp), assertion{}, "k")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(values, "issuer: https://idp.example/t/acme/oauth2/token") {
		t.Errorf("the key manager's issuer is not the document's:\n%s", values)
	}
	if !strings.Contains(values, "uri: http://idp-internal.idp.svc.cluster.local:9443/t/acme/oauth2/jwks") {
		t.Errorf("the key manager's JWKS address is not the document's path on the in-cluster address:\n%s", values)
	}
}

// A gateway rendered without the IdP's endpoints would trust nothing, or an
// empty issuer: refuse to render it.
func TestRenderGatewayValues_RefusesUnknownEndpoints(t *testing.T) {
	inst := &ThunderInstance{PublicURL: "http://default-idp.openchoreo.localhost:8080", AdminURL: "http://thunder.svc:8090"}
	for name, idp := range map[string]oidc.Endpoints{
		"none":    {},
		"no JWKS": {Issuer: inst.PublicURL, TokenURL: inst.PublicURL + "/oauth2/token"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := renderGatewayValues(Config{Org: "default", Env: "default"}, "default-default", thunderGatewayKeyManager(inst, idp), assertion{}, "k"); err == nil {
				t.Fatal("want a refusal, got values")
			}
		})
	}
}

// aep-api pins a sign-in API to the key manager the Environment names. If
// the published name were not the name in the gateway's own configuration,
// every call to such an API would be refused, with nothing wrong in either
// place alone.
func TestGatewayAnnotations_NameTheKeyManagerTheGatewayHas(t *testing.T) {
	inst := &ThunderInstance{PublicURL: "http://default-idp.openchoreo.localhost:8080", AdminURL: "http://thunder.svc:8090"}
	cfg := Config{Org: "default", Env: "default"}
	values, err := renderGatewayValues(cfg, "default-default", thunderGatewayKeyManager(inst, thunderEndpoints(inst.PublicURL)), assertion{}, "k")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var published string
	for _, a := range gatewayAnnotations(cfg, assertion{}) {
		if name, ok := strings.CutPrefix(a, "aep.wso2.com/gateway-idp-keymanager="); ok {
			published = name
		}
	}
	if published == "" {
		t.Fatal("the gateway's install publishes no key manager name")
	}
	if !strings.Contains(values, "- name: "+published+"\n") {
		t.Errorf("the published key manager %q is not in the gateway's values:\n%s", published, values)
	}
}

func TestIndentBlock(t *testing.T) {
	got := indentBlock("a\nb\nc", "  ")
	want := "  a\n  b\n  c"
	if got != want {
		t.Errorf("indentBlock = %q, want %q", got, want)
	}
}

// TestRenderGatewayValues_RouteHostnameFollowsDomain covers the value the
// chart keeps separate from vhost. Its own default is
// "<env>-<org>.gateway.localhost" whenever this is empty, so a re-domained
// cluster that sets only vhost advertises one host and routes another —
// visible nowhere except a generated app failing to reach its own API.
func TestRenderGatewayValues_RouteHostnameFollowsDomain(t *testing.T) {
	inst := &ThunderInstance{
		PublicURL: "https://development-idp.openchoreo.10.0.0.5.sslip.io:8443",
		AdminURL:  "http://thunder-default-development-service.thunder-default-development.svc.cluster.local:8090",
	}
	cfg := Config{
		Org:               "default",
		Env:               "development",
		GatewayBaseDomain: "gateway.10.0.0.5.sslip.io",
		TLS:               true,
	}
	values, err := renderGatewayValues(cfg, "default-development", thunderGatewayKeyManager(inst, thunderEndpoints(inst.PublicURL)),
		assertion{issuer: "aep-gateway-default-development", header: "x-jwt-assertion"},
		"-----BEGIN RSA PRIVATE KEY-----\nABC\n-----END RSA PRIVATE KEY-----\n")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Bare host on the route, full URL on the vhost — the chart wants each in
	// its own shape.
	if !strings.Contains(values, "hostname: development-default.gateway.10.0.0.5.sslip.io") {
		t.Errorf("route hostname missing or not re-domained:\n%s", values)
	}
	if !strings.Contains(values, "vhost: https://development-default.gateway.10.0.0.5.sslip.io:19443") {
		t.Errorf("vhost missing or not on the TLS port:\n%s", values)
	}
	if strings.Contains(values, "gateway.localhost") {
		t.Errorf("rendered values still carry a .localhost gateway host:\n%s", values)
	}
}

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
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/http"
	"strings"
	"text/template"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/wso2/aep/aectl/internal/helm"
	"github.com/wso2/aep/aectl/internal/oidc"
	"github.com/wso2/aep/aectl/internal/thunder"
)

// idpKeyManagerName is the name of the gateway's key manager for the IdP of
// generated apps: the entry of `jwtauth_v1.keymanagers` that holds that IdP's
// issuer and signing keys. A RestApi pins the tokens it accepts by this
// name (the jwt-auth policy's `issuers` parameter refers to key managers by
// name, not by issuer URL), so the install publishes it on the Environment
// as idpKeyManagerAnnotation and aep-api reads it there. Nothing else may
// spell it.
//
// One limit: over a gateway release that is already deployed the install
// renders nothing, and still publishes this name. It is the name every
// gateway this package rendered has. A release another installer made, with
// a key manager of another name, would have its sign-in APIs pinned to a key
// manager it lacks, and every call to them refused. The value is the
// chart's own default name and does not change in this step.
const idpKeyManagerName = "ThunderKeyManager"

// idpKeyManagerAnnotation is the Environment annotation that carries
// idpKeyManagerName. aep-api's reader is annGatewayIDPKeyManager
// (services/aep-api/internal/clients/openchoreo/environment_client.go).
const idpKeyManagerAnnotation = "aep.wso2.com/gateway-idp-keymanager"

// idpDiscoveryTimeout bounds the one read of the IdP's discovery document.
const idpDiscoveryTimeout = 10 * time.Second

const (
	// gatewayEncryptionSecretName/Key match deployments/scripts/env.sh's
	// GATEWAY_ENCRYPTION_SECRET_NAME/KEY exactly: the name is set once on the
	// shared gateway OPERATOR (installed by aectl's own checkAPIPlatform
	// prerequisite) and applied to every gateway it deploys, so a different
	// name here would leave the controller unable to find its key.
	gatewayEncryptionSecretName = "api-platform-controller-aesgcm-key"
	gatewayEncryptionSecretKey  = "default-aesgcm256-v1.bin"
)

func gatewayNamespace(org, env string) string { return fmt.Sprintf("%s-%s", org, env) }
func gatewayRelease(org, env string) string   { return fmt.Sprintf("api-platform-%s-%s", org, env) }
func gatewayHostname(org, env, baseDomain string) string {
	return fmt.Sprintf("%s-%s.%s", env, org, baseDomain)
}

// gatewayVhost is the address a generated app's own API is called on, so its
// scheme and port follow Config.TLS for the same reason publicURL's do: the
// app is fetched by a browser, and a page served over https cannot call a
// plain-http API. 19080/19443 are the k3d data-plane gateway ports every
// component endpoint is published behind, including the ClusterDataPlane
// ingress aectl patches.
func gatewayVhost(org, env, baseDomain, scheme string, port int) string {
	return fmt.Sprintf("%s://%s:%d", scheme, gatewayHostname(org, env, baseDomain), port)
}
func gatewayBackendJWTSecretName(release string) string { return release + "-backend-jwt" }
func gatewayTokenSecretName(release string) string      { return release + "-token" }
func gatewayRuntimeService(release string) string       { return release + "-gw-gateway-gateway-runtime" }

// gatewayOTelEndpoint is the OTLP base AMP's trace ingest answers on: the
// chart's own otel RestApi, served by THIS gateway's runtime — not the AI
// gateway beside it, where the same path 404s. The /otel route is part of the
// value so aep-api composes AMP_OTEL_ENDPOINT from it verbatim and never has
// to know how AMP spells it; an exporter appends only /v1/traces.
func gatewayOTelEndpoint(org, env string) string {
	return fmt.Sprintf("http://%s.%s:22893/otel",
		gatewayRuntimeService(gatewayRelease(org, env)), gatewayNamespace(org, env))
}

// assertion is the backend-JWT signing keypair's public half plus the
// metadata a downstream service verifies against — what gets published onto
// the Environment's annotations.
type assertion struct {
	issuer      string
	header      string
	certificate string
}

// installGateway installs (or binds to) this environment's API Platform
// gateway, with the environment's IdP as its one end-user key manager, and
// publishes that key manager's name, its backend-JWT assertion certificate
// and its OTLP endpoint onto the Environment. Without the key manager's name
// aep-api refuses to deploy an API behind end-user sign-in, because it has
// nothing to pin the API's tokens to. Without the endpoint annotation aep-api
// composes no tracing variables, and every agent in the environment runs
// untraced with nothing but an aep-api log line to say so.
//
// The key manager's issuer and JWKS address come from the IdP's discovery
// document, read only when the gateway is rendered: a run over a gateway
// that is deployed renders nothing and so reads no document.
//
// bootstrap.enabled is always false here: this package never registers with
// Agent Manager (no amp-api call). A gateway installed that way serves
// correctly, since Agent Manager registration is an addition to the release,
// not a precondition of it.
func installGateway(ctx context.Context, c clients, cfg Config, keyManager keyManagerSource) error {
	namespace := gatewayNamespace(cfg.Org, cfg.Env)
	release := gatewayRelease(cfg.Org, cfg.Env)

	deployed, err := helm.ReleaseDeployed(ctx, cfg.Kubeconfig, release, namespace)
	if err != nil {
		return fmt.Errorf("check existing gateway release %s: %w", release, err)
	}

	if _, err := c.k8s.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: namespace},
	}, metav1.CreateOptions{}); err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("create namespace %s: %w", namespace, err)
	}

	if _, err := ensureEncryptionKey(ctx, c, namespace); err != nil {
		return fmt.Errorf("ensure gateway encryption key: %w", err)
	}
	assert, signingKeyPEM, err := ensureBackendJWTKeypair(ctx, c, namespace, release, cfg.Org, cfg.Env)
	if err != nil {
		return fmt.Errorf("ensure backend-JWT signing keypair: %w", err)
	}
	if err := ensureControlPlaneTokenSecret(ctx, c, namespace, release); err != nil {
		return fmt.Errorf("ensure control-plane token secret: %w", err)
	}

	if !deployed {
		km, err := keyManager(ctx)
		if err != nil {
			return fmt.Errorf("read the environment IdP's discovery document: %w", err)
		}
		values, err := renderGatewayValues(cfg, namespace, km, assert, signingKeyPEM)
		if err != nil {
			return fmt.Errorf("render gateway values: %w", err)
		}
		if err := helm.InstallChart(ctx, cfg.Kubeconfig, helm.ChartSpec{
			ReleaseName: release,
			Chart:       gatewayChart,
			Version:     gatewayChartVersion,
			Namespace:   namespace,
			Timeout:     "20m",
			ValuesYAML:  values,
		}); err != nil {
			return fmt.Errorf("install gateway chart %s: %w", release, err)
		}
	}

	if err := waitForGateway(ctx, c, namespace, release); err != nil {
		return fmt.Errorf("wait for gateway %s/%s: %w", namespace, release, err)
	}

	args := append([]string{"annotate", "environment", cfg.Env, "-n", cfg.Org, "--overwrite"},
		gatewayAnnotations(cfg, assert)...)
	if _, err := c.applyKubectl(ctx, args...); err != nil {
		return fmt.Errorf("annotate Environment with the gateway's key manager, assertion and OTLP endpoint: %w", err)
	}
	return nil
}

// gatewayAnnotations is what the gateway's install publishes on the
// Environment, as `key=value` arguments: the facts about this gateway that
// aep-api reads there and must not derive.
func gatewayAnnotations(cfg Config, assert assertion) []string {
	return []string{
		idpKeyManagerAnnotation + "=" + idpKeyManagerName,
		"aep.wso2.com/gateway-assertion-issuer=" + assert.issuer,
		"aep.wso2.com/gateway-assertion-header=" + assert.header,
		"aep.wso2.com/gateway-assertion-certificate=" + assert.certificate,
		"aep.wso2.com/otel-endpoint=" + gatewayOTelEndpoint(cfg.Org, cfg.Env),
	}
}

// gatewayKeyManager is what the gateway's key manager for the environment's
// IdP is told: whose tokens it accepts, where it fetches the signing keys,
// and whether it checks the certificate of that address.
type gatewayKeyManager struct {
	Issuer  string
	JWKSURL string
	// SkipTLSVerify is true only for a ThunderID AE installs, reached at its
	// in-cluster address. An IdP outside the cluster is checked.
	SkipTLSVerify bool
}

// keyManagerSource gives the key manager when the gateway is first rendered,
// so a gateway that is already deployed reads no discovery document.
type keyManagerSource func(ctx context.Context) (gatewayKeyManager, error)

// thunderKeyManager is the key manager for a ThunderID AE installed: its
// discovery document read through a port-forward, and the JWKS address put on
// the instance's in-cluster address, where the gateway's pods reach it.
func thunderKeyManager(cfg Config, inst *ThunderInstance) keyManagerSource {
	return func(ctx context.Context) (gatewayKeyManager, error) {
		idp, err := discoverIDPEndpoints(ctx, cfg, inst)
		if err != nil {
			return gatewayKeyManager{}, err
		}
		return thunderGatewayKeyManager(inst, idp), nil
	}
}

// thunderGatewayKeyManager maps a ThunderID's discovery document onto its key
// manager: the document's issuer, and its JWKS path on the instance's
// in-cluster address. The certificate of that plain in-cluster address is not
// checked.
func thunderGatewayKeyManager(inst *ThunderInstance, idp oidc.Endpoints) gatewayKeyManager {
	return gatewayKeyManager{Issuer: idp.Issuer, JWKSURL: idp.OnBase(inst.AdminURL).JWKSURL, SkipTLSVerify: true}
}

// importedKeyManager is the key manager for an IdP its admin runs: the issuer
// and JWKS address its discovery document names, with the certificate checked.
func importedKeyManager(idp oidc.Endpoints) keyManagerSource {
	return func(context.Context) (gatewayKeyManager, error) {
		return gatewayKeyManager{Issuer: idp.Issuer, JWKSURL: idp.JWKSURL}, nil
	}
}

// discoverIDPEndpoints reads the discovery document of the environment's IdP
// through a port-forward to its in-cluster Service: the installer's machine
// does not always reach the IdP's public address. The document must name
// the issuer the binding record carries (inst.PublicURL), so a port-forward
// that reaches another IdP is an error and not a gateway that trusts it.
func discoverIDPEndpoints(ctx context.Context, cfg Config, inst *ThunderInstance) (oidc.Endpoints, error) {
	pf, err := thunder.PortForwardService(ctx, inst.Namespace, inst.Release+"-service", cfg.Kubeconfig)
	if err != nil {
		return oidc.Endpoints{}, fmt.Errorf("port-forward to the IdP: %w", err)
	}
	defer pf.Stop()

	localURL := "http://localhost:" + pf.Port
	if err := thunder.WaitForReachable(ctx, localURL, 2*time.Minute, pf); err != nil {
		return oidc.Endpoints{}, fmt.Errorf("the IdP is not reachable via port-forward: %w", err)
	}
	return oidc.DiscoverVia(ctx, &http.Client{Timeout: idpDiscoveryTimeout}, inst.PublicURL, localURL)
}

// ensureEncryptionKey generates a random 32-byte AES-256 key on first run and
// leaves it alone on every re-run: rotating it makes every already-encrypted
// gateway secret undecryptable.
func ensureEncryptionKey(ctx context.Context, c clients, namespace string) ([]byte, error) {
	existing, err := c.k8s.CoreV1().Secrets(namespace).Get(ctx, gatewayEncryptionSecretName, metav1.GetOptions{})
	if err == nil {
		if v := existing.Data[gatewayEncryptionSecretKey]; len(v) > 0 {
			return v, nil
		}
		return nil, fmt.Errorf("secret %s/%s exists but carries no %s key", namespace, gatewayEncryptionSecretName, gatewayEncryptionSecretKey)
	}
	if !apierrors.IsNotFound(err) {
		return nil, fmt.Errorf("get secret %s/%s: %w", namespace, gatewayEncryptionSecretName, err)
	}

	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("generate encryption key: %w", err)
	}
	if _, err := c.k8s.CoreV1().Secrets(namespace).Apply(ctx,
		applySecret(namespace, gatewayEncryptionSecretName, map[string][]byte{gatewayEncryptionSecretKey: key}, nil),
		metav1.ApplyOptions{FieldManager: "aectl", Force: true},
	); err != nil {
		return nil, fmt.Errorf("store encryption key: %w", err)
	}
	return key, nil
}

// ensureBackendJWTKeypair generates a self-signed RSA-2048 keypair on first
// run (leaving it alone on re-runs, for the same reason as the encryption
// key), stores it as a typed kubernetes.io/tls Secret, and returns the
// assertion metadata a downstream service verifies against plus the
// private key's own PEM (needed by the caller to render the gateway's
// signingkey.inline values — see the ⚠️ note below on where that ends up).
// Ten-year validity: the certificate's expiry is not what retires this key —
// a deliberate rotation is (see the source comment in
// setup-environment-gateway.sh this is translated from).
func ensureBackendJWTKeypair(ctx context.Context, c clients, namespace, release, org, env string) (assertion, string, error) {
	secretName := gatewayBackendJWTSecretName(release)
	issuer := fmt.Sprintf("aep-gateway-%s-%s", org, env)
	header := "x-jwt-assertion"

	existing, err := c.k8s.CoreV1().Secrets(namespace).Get(ctx, secretName, metav1.GetOptions{})
	if err == nil {
		cert := existing.Data[corev1.TLSCertKey]
		key := existing.Data[corev1.TLSPrivateKeyKey]
		if len(cert) == 0 || len(key) == 0 {
			return assertion{}, "", fmt.Errorf("secret %s/%s carries no %s/%s pair", namespace, secretName, corev1.TLSCertKey, corev1.TLSPrivateKeyKey)
		}
		return assertion{issuer: issuer, header: header, certificate: string(cert)}, string(key), nil
	}
	if !apierrors.IsNotFound(err) {
		return assertion{}, "", fmt.Errorf("get secret %s/%s: %w", namespace, secretName, err)
	}

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return assertion{}, "", fmt.Errorf("generate RSA key: %w", err)
	}
	certTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: issuer},
		NotBefore:    time.Now(),
		NotAfter:     time.Now().AddDate(10, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
	}
	der, err := x509.CreateCertificate(rand.Reader, certTemplate, certTemplate, &key.PublicKey, key)
	if err != nil {
		return assertion{}, "", fmt.Errorf("create self-signed certificate: %w", err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})

	if _, err := c.k8s.CoreV1().Secrets(namespace).Apply(ctx,
		applySecret(namespace, secretName, map[string][]byte{
			corev1.TLSPrivateKeyKey: keyPEM,
			corev1.TLSCertKey:       certPEM,
		}, nil).WithType(corev1.SecretTypeTLS),
		metav1.ApplyOptions{FieldManager: "aectl", Force: true},
	); err != nil {
		return assertion{}, "", fmt.Errorf("store backend-JWT keypair: %w", err)
	}

	// ⚠️ The private half reaches the gateway as signingkey.inline, rendered
	// into a ConfigMap in this namespace IN PLAINTEXT by the chart — the same
	// exposure setup-environment-gateway.sh documents and has not resolved
	// upstream. Anyone with namespace read here can read the signing key.
	return assertion{issuer: issuer, header: header, certificate: string(certPEM)}, string(keyPEM), nil
}

// ensureControlPlaneTokenSecret creates the APIGateway CR's tokenSecretRef
// Secret empty when it does not already exist. The CR always names this
// Secret and the gateway controller reads it as a non-optional env var, so
// with bootstrap.enabled false (no Agent Manager to register with and mint a
// real token) the pod sits in CreateContainerConfigError forever without it.
// Never overwritten: a later run with Agent Manager present must not clobber
// a real token the bootstrap Job already wrote here.
func ensureControlPlaneTokenSecret(ctx context.Context, c clients, namespace, release string) error {
	name := gatewayTokenSecretName(release)
	_, err := c.k8s.CoreV1().Secrets(namespace).Get(ctx, name, metav1.GetOptions{})
	if err == nil {
		return nil
	}
	if !apierrors.IsNotFound(err) {
		return fmt.Errorf("get secret %s/%s: %w", namespace, name, err)
	}
	if _, err := c.k8s.CoreV1().Secrets(namespace).Apply(ctx,
		applySecret(namespace, name, map[string][]byte{"token": {}}, nil),
		metav1.ApplyOptions{FieldManager: "aectl", Force: true},
	); err != nil {
		return fmt.Errorf("create secret %s/%s: %w", namespace, name, err)
	}
	return nil
}

// gatewayValuesTemplate is the values file setup-environment-gateway.sh
// itself builds. Two fields name the same gateway and are NOT
// interchangeable:
//
//	vhost     the full URL the gateway is advertised at, scheme and port
//	          included — what a generated app is told to call.
//	hostname  the bare host kgateway routes on. The chart defaults it to
//	          "<env>-<org>.gateway.localhost" whenever it is empty, entirely
//	          independently of vhost.
//
// Setting only vhost on a re-domained cluster is therefore the quietest
// possible failure: the advertised URL and the routed hostname disagree, the
// install reports success, and it surfaces as a generated app unable to reach
// its own API.
const gatewayValuesTemplate = `
agentManager:
  orgName: {{ .Org }}
gateway:
  environment: {{ .Env }}
  vhost: {{ .Vhost }}
  hostname: {{ .RouteHostname }}
apiGateway:
  namespace: {{ .Namespace }}
  config:
    policyConfigurations:
      jwtauth_v1:
        keymanagers:
          - name: agent-manager-service
            issuer: agent-manager-service
            jwks:
              remote:
                uri: http://amp-api.wso2-amp.svc.cluster.local:9000/auth/external/jwks.json
                skipTlsVerify: true
          - name: {{ .IDPKeyManager }}
            issuer: {{ .IDPIssuer }}
            jwks:
              remote:
                uri: {{ .IDPJWKSURL }}
                skipTlsVerify: {{ .IDPSkipTLSVerify }}
      backendjwt_v1:
        algorithm: SHA256withRSA
        issuer: {{ .AssertionIssuer }}
        tokenexpiry: 15m
        tokencaching: true
        signingkey:
          inline: |
{{ .SigningKeyIndented }}
bootstrap:
  enabled: false
`

type gatewayValuesData struct {
	Org, Env, Namespace                  string
	Vhost, RouteHostname                 string
	IDPKeyManager, IDPIssuer, IDPJWKSURL string
	IDPSkipTLSVerify                     bool
	AssertionIssuer                      string
	SigningKeyIndented                   string
}

// renderGatewayValues builds the gateway chart's values file, always in the
// no-Agent-Manager shape (bootstrap.enabled: false, no identityProviders
// block).
//
// km is the key manager for the environment's IdP, from its discovery
// document (see thunderKeyManager, importedKeyManager). No path of an IdP is
// written here. A key manager that checks certificates must fetch its keys
// over https: a plain-http JWKS address would let anyone on the path hand the
// gateway signing keys of their own.
func renderGatewayValues(cfg Config, namespace string, km gatewayKeyManager, assert assertion, signingKeyPEM string) (string, error) {
	if km.Issuer == "" || km.JWKSURL == "" {
		return "", fmt.Errorf("the IdP's endpoints are not known: the gateway's key manager needs its issuer and its JWKS address")
	}
	if !km.SkipTLSVerify && !strings.HasPrefix(km.JWKSURL, "https://") {
		return "", fmt.Errorf("the IdP's JWKS address must be https, and the discovery document of "+
			"environment.idp.issuer names %q", km.JWKSURL)
	}
	tmpl, err := template.New("gateway-values").Parse(gatewayValuesTemplate)
	if err != nil {
		return "", err
	}
	indented := indentBlock(signingKeyPEM, "            ")
	var buf strings.Builder
	if err := tmpl.Execute(&buf, gatewayValuesData{
		Org:                cfg.Org,
		Env:                cfg.Env,
		Namespace:          namespace,
		Vhost:              gatewayVhost(cfg.Org, cfg.Env, cfg.gatewayBaseDomain(), cfg.scheme(), cfg.gatewayPort()),
		RouteHostname:      gatewayHostname(cfg.Org, cfg.Env, cfg.gatewayBaseDomain()),
		IDPKeyManager:      idpKeyManagerName,
		IDPIssuer:          km.Issuer,
		IDPJWKSURL:         km.JWKSURL,
		IDPSkipTLSVerify:   km.SkipTLSVerify,
		AssertionIssuer:    assert.issuer,
		SigningKeyIndented: indented,
	}); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func indentBlock(s, prefix string) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	for i, l := range lines {
		lines[i] = prefix + l
	}
	return strings.Join(lines, "\n")
}

func waitForGateway(ctx context.Context, c clients, namespace, release string) error {
	if _, err := c.applyKubectl(ctx, "wait", "--for=condition=Programmed",
		"apigateway/"+release, "-n", namespace, "--timeout=300s"); err != nil {
		return fmt.Errorf("apigateway not programmed: %w", err)
	}
	runtimeSvc := gatewayRuntimeService(release)
	if _, err := c.applyKubectl(ctx, "wait", "--for=condition=Available",
		"deployment/"+runtimeSvc, "-n", namespace, "--timeout=300s"); err != nil {
		return fmt.Errorf("gateway runtime not available: %w", err)
	}
	return nil
}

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
	"reflect"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/wso2/aep/aectl/internal/oidc"
)

// importedIDP is an IdP its admin runs, as its discovery document names it.
var importedIDP = oidc.Endpoints{
	Issuer:   "https://api.asgardeo.io/t/acme-dev/oauth2/token",
	JWKSURL:  "https://api.asgardeo.io/t/acme-dev/oauth2/jwks",
	TokenURL: "https://api.asgardeo.io/t/acme-dev/oauth2/token",
}

// An imported IdP's record says where it is and who creates its objects, and
// carries nothing to administer it with.
func TestImportedBindingConfigMapData(t *testing.T) {
	want := map[string]string{
		keyObjects: ObjectsImported,
		keyIssuer:  importedIDP.Issuer,
		keyJWKSURL: importedIDP.JWKSURL,
	}
	if got := importedBindingConfigMapData(importedIDP); !reflect.DeepEqual(got, want) {
		t.Fatalf("data = %v, want %v", got, want)
	}
}

// aep-api reads the record's name and the issuer, and no admin address or
// credential reference, because there is none.
func TestImportedBindingAnnotations(t *testing.T) {
	got := importedBindingAnnotations(Config{Org: "default", Env: "development"}, importedIDP)
	want := []string{
		"aep.wso2.com/idp-binding=idp-binding-default-development",
		"aep.wso2.com/idp-issuer=" + importedIDP.Issuer,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("annotations = %q, want %q", got, want)
	}
}

// The operator refuses two records for one environment, so the record that
// lived elsewhere before is removed; the one being kept, and other
// environments' records, stay.
func TestRemoveOtherBindingConfigMaps(t *testing.T) {
	record := func(namespace, org, env string) *corev1.ConfigMap {
		return &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
			Namespace: namespace, Name: BindingName(org, env), Labels: bindingLabels(org, env),
		}}
	}
	k8s := fake.NewClientset(
		record("thunder-default-development", "default", "development"),
		record(operatorNamespace, "default", "development"),
		record("thunder-default-staging", "default", "staging"),
	)
	c := clients{k8s: k8s}
	cfg := Config{Org: "default", Env: "development"}

	if err := removeOtherBindingConfigMaps(context.Background(), c, cfg, operatorNamespace); err != nil {
		t.Fatalf("removeOtherBindingConfigMaps: %v", err)
	}
	list, err := k8s.CoreV1().ConfigMaps("").List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	var left []string
	for _, cm := range list.Items {
		left = append(left, cm.Namespace+"/"+cm.Name)
	}
	want := []string{
		operatorNamespace + "/idp-binding-default-development",
		"thunder-default-staging/idp-binding-default-staging",
	}
	if !sameSet(left, want) {
		t.Fatalf("ConfigMaps left = %v, want %v", left, want)
	}
}

// The key manager of an IdP outside the cluster checks the certificate of its
// JWKS address, and a plain-http address is refused rather than trusted.
func TestRenderGatewayValues_ImportedIDP(t *testing.T) {
	cfg := Config{Org: "default", Env: "development"}
	km, err := importedKeyManager(importedIDP)(context.Background())
	if err != nil {
		t.Fatalf("importedKeyManager: %v", err)
	}
	values, err := renderGatewayValues(cfg, "default-development", km, assertion{}, "k")
	if err != nil {
		t.Fatalf("renderGatewayValues: %v", err)
	}
	for _, want := range []string{
		"issuer: " + importedIDP.Issuer,
		"uri: " + importedIDP.JWKSURL + "\n                skipTlsVerify: false",
	} {
		if !strings.Contains(values, want) {
			t.Errorf("rendered values miss %q:\n%s", want, values)
		}
	}

	km.JWKSURL = "http://idp.example/oauth2/jwks"
	if _, err := renderGatewayValues(cfg, "default-development", km, assertion{}, "k"); err == nil {
		t.Error("a plain-http JWKS address with certificate checks on was rendered")
	}
}

// Install refuses an objects value it does not know, and an imported install
// whose IdP was not discovered, before it changes anything.
func TestInstall_RefusesWhatItCannotInstall(t *testing.T) {
	for name, cfg := range map[string]Config{
		"unknown objects":        {Org: "default", Env: "development", Objects: "asgardeo"},
		"imported, undiscovered": {Org: "default", Env: "development", Objects: ObjectsImported},
		"imported, half known":   {Org: "default", Env: "development", Objects: ObjectsImported, ImportedIDP: oidc.Endpoints{Issuer: importedIDP.Issuer}},
	} {
		t.Run(name, func(t *testing.T) {
			k8s := fake.NewClientset()
			if err := Install(context.Background(), k8s, cfg); err == nil {
				t.Fatal("Install accepted it")
			}
			if acts := k8s.Actions(); len(acts) != 0 {
				t.Errorf("Install changed the cluster before refusing: %v", acts)
			}
		})
	}
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := map[string]int{}
	for _, x := range a {
		seen[x]++
	}
	for _, x := range b {
		seen[x]--
	}
	for _, n := range seen {
		if n != 0 {
			return false
		}
	}
	return true
}

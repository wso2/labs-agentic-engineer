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
	"fmt"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/viper"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"

	"github.com/wso2/aep/aectl/internal/platformsecrets"
)

const testChartStore = "plane-store"

// For every config and store key, the chart and aectl agree on the
// platform's secrets: the PushSecret pushes the whole source Secret as one
// entry at aectl's store key; every ExternalSecret, the chart's and the SRE
// ones aectl applies, reads a property of that entry that aectl writes; and
// every store reference is the store aectl passes.
func TestPlatformSecrets_ChartAndAectlAgree(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm not in PATH: the render of the chart is not checked")
	}
	chart := filepath.Join("..", "..", "..", "deployments", "helm-charts", "platform")
	for _, storeKey := range []string{platformsecrets.DefaultStoreKey, "org/ae", "2024"} {
		for _, clients := range []string{"thunder", "asgardeo", "imported"} {
			for _, relay := range []bool{false, true} {
				for _, jev := range []bool{false, true} {
					name := fmt.Sprintf("storeKey=%s %s relay=%t jev=%t", storeKey, clients, relay, jev)
					t.Run(name, func(t *testing.T) {
						t.Cleanup(viper.Reset)
						viper.Set("platform.idp.clients", clients)
						viper.Set("ae_studio.webhook_relay.enabled", relay)
						viper.Set("ae_studio.jev.enabled", jev)
						viper.Set("platform_secrets.store_key", storeKey)
						values, err := platformSecretsOverrides(testChartStore)
						if err != nil {
							t.Fatal(err)
						}
						args := append([]string{"template", "t", chart,
							"--show-only", "templates/external-secrets/push-secret.yaml",
							"--show-only", "templates/external-secrets/external-secrets.yaml",
							"--set", "idp.clients=" + clients,
							"--set", fmt.Sprintf("aeStudio.webhookRelay.enabled=%t", relay),
							"--set", fmt.Sprintf("aeStudio.jev.enabled=%t", jev),
						}, values...)
						out, err := exec.Command("helm", args...).CombinedOutput()
						if err != nil {
							t.Fatalf("helm template: %v\n%s", err, out)
						}
						checkPlatformSecrets(t, decodeManifests(t, string(out)), clients == "thunder")
					})
				}
			}
		}
	}
}

func checkPlatformSecrets(t *testing.T, objs []unstructured.Unstructured, thunder bool) {
	t.Helper()
	storeKey := platformSecretsStoreKey()
	written := map[string]bool{} // source key = property
	for _, p := range platformSecretPaths() {
		written[platformsecrets.Key(p)] = true
	}
	var reads []externalSecretRef
	pushes := 0
	for _, o := range objs {
		switch o.GetKind() {
		case "PushSecret":
			pushes++
			refs, _, _ := unstructured.NestedSlice(o.Object, "spec", "secretStoreRefs")
			for _, r := range refs {
				if name := r.(map[string]any)["name"]; name != testChartStore {
					t.Errorf("PushSecret pushes to %v, want %s", name, testChartStore)
				}
			}
			data, _, _ := unstructured.NestedSlice(o.Object, "spec", "data")
			if len(data) != 1 {
				t.Fatalf("PushSecret has %d entries, want the one entry of the whole Secret", len(data))
			}
			match, _, _ := unstructured.NestedMap(data[0].(map[string]any), "match")
			want := map[string]any{"remoteRef": map[string]any{"remoteKey": storeKey}}
			if !reflect.DeepEqual(match, want) {
				t.Errorf("PushSecret entry = %v, want %v", match, want)
			}
			selector, _, _ := unstructured.NestedMap(o.Object, "spec", "selector")
			wantSelector := map[string]any{"secret": map[string]any{"selector": map[string]any{
				"matchLabels": map[string]any{platformsecrets.SealLabel: platformsecrets.SealValue},
			}}}
			if !reflect.DeepEqual(selector, wantSelector) {
				t.Errorf("PushSecret selector = %v, want only the sealed Secret %v", selector, wantSelector)
			}
		case "ExternalSecret":
			if store, _, _ := unstructured.NestedString(o.Object, "spec", "secretStoreRef", "name"); store != testChartStore {
				t.Errorf("ExternalSecret %s reads store %s, want %s", o.GetName(), store, testChartStore)
			}
			reads = append(reads, strictExternalSecretRefs(t, o)...)
		}
	}
	if pushes != 1 {
		t.Errorf("the chart renders %d PushSecrets, want 1", pushes)
	}
	// The SRE ExternalSecrets read the OpenSearch credentials on every config,
	// and the clients only aectl registers on a ThunderID.
	sre := sreRefs(t)
	if thunder {
		reads = append(reads, sre...)
	}
	read := map[string]bool{}
	for _, r := range append(reads, sre...) {
		read[r.property] = true
	}
	for _, r := range reads {
		if r.storeKey != storeKey {
			t.Errorf("ExternalSecret %s reads entry %s, want %s", r.externalSecret, r.storeKey, storeKey)
		}
		if !written[r.property] {
			t.Errorf("ExternalSecret %s reads %s, which aectl does not write", r.externalSecret, r.property)
		}
	}
	for key := range written {
		if !read[key] {
			t.Errorf("aectl writes %s, which no ExternalSecret reads", key)
		}
	}
}

// strictExternalSecretRefs is externalSecretRefs of o, failing on a data
// entry it would skip for a missing secretKey, key or property.
func strictExternalSecretRefs(t *testing.T, o unstructured.Unstructured) []externalSecretRef {
	t.Helper()
	refs := externalSecretRefs([]unstructured.Unstructured{o})
	data, _, _ := unstructured.NestedSlice(o.Object, "spec", "data")
	if len(refs) != len(data) {
		t.Errorf("ExternalSecret %s: %d of %d data entries lack a secretKey, key or property", o.GetName(), len(data)-len(refs), len(data))
	}
	return refs
}

// sreRefs are the refs of the SRE ExternalSecrets aectl applies, under this
// config's store key.
func sreRefs(t *testing.T) []externalSecretRef {
	t.Helper()
	p := sreParams{ObsNamespace: "obs", PlatformSecretStore: testChartStore, StoreKey: platformSecretsStoreKey(), ForceSync: "1"}
	var refs []externalSecretRef
	for _, tmpl := range []string{sreAgentSecretsTmpl, sreObserverClientSecretTmpl, srePlaneSecretsTmpl} {
		out, err := renderTemplate("sre", tmpl, p)
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range decodeManifests(t, out) {
			refs = append(refs, strictExternalSecretRefs(t, o)...)
		}
	}
	return refs
}

func decodeManifests(t *testing.T, out string) []unstructured.Unstructured {
	t.Helper()
	var objs []unstructured.Unstructured
	for _, doc := range strings.Split(out, "\n---") {
		var m map[string]any
		if err := yaml.Unmarshal([]byte(doc), &m); err != nil {
			t.Fatalf("decode: %v\n%s", err, doc)
		}
		if len(m) > 0 {
			objs = append(objs, unstructured.Unstructured{Object: m})
		}
	}
	return objs
}

// The chart refuses to render without a store: aectl always passes the one
// it discovered, and nothing falls back to a guess.
func TestChart_RequiresASecretStore(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm not in PATH")
	}
	chart := filepath.Join("..", "..", "..", "deployments", "helm-charts", "platform")
	out, err := exec.Command("helm", "template", "t", chart).CombinedOutput()
	if err == nil || !strings.Contains(string(out), "platformSecrets.secretStore is required") {
		t.Fatalf("err = %v\n%s", err, out)
	}
}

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
	"maps"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/viper"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"

	"github.com/wso2/aep/aectl/internal/platformsecrets"
)

// storeKeyRule is what every store key meets, as OpenChoreo's own keys do:
// lowercase letters, digits and "-", with "/" between segments.
var storeKeyRule = regexp.MustCompile(`^[a-z0-9-]+(/[a-z0-9-]+)*$`)

const testChartStore = "plane-store"

// For every config and key prefix, the chart and aectl agree on the
// platform's secrets: the PushSecret pushes exactly the paths aectl writes,
// each from aectl's source key to aectl's store key; every store key meets
// storeKeyRule and is pushed once; every ExternalSecret, the chart's and the
// SRE ones aectl applies, reads a key the PushSecret pushes; and every store
// reference is the store aectl passes.
func TestPlatformSecrets_ChartAndAectlAgree(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm not in PATH: the render of the chart is not checked")
	}
	chart := filepath.Join("..", "..", "..", "deployments", "helm-charts", "platform")
	for _, prefix := range []string{"aep", "org/ae", "2024"} {
		for _, clients := range []string{"thunder", "asgardeo", "imported"} {
			for _, relay := range []bool{false, true} {
				for _, jev := range []bool{false, true} {
					name := fmt.Sprintf("prefix=%s %s relay=%t jev=%t", prefix, clients, relay, jev)
					t.Run(name, func(t *testing.T) {
						t.Cleanup(viper.Reset)
						viper.Set("platform.idp.clients", clients)
						viper.Set("ae_studio.webhook_relay.enabled", relay)
						viper.Set("ae_studio.jev.enabled", jev)
						viper.Set("platform_secrets.key_prefix", prefix)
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
	wantPushed := map[string]string{} // store key -> path
	for _, p := range platformSecretPaths() {
		wantPushed[platformStoreKey(p)] = p
	}
	pushed := map[string]bool{}
	var reads []string
	for _, o := range objs {
		switch o.GetKind() {
		case "PushSecret":
			refs, _, _ := unstructured.NestedSlice(o.Object, "spec", "secretStoreRefs")
			for _, r := range refs {
				if name := r.(map[string]any)["name"]; name != testChartStore {
					t.Errorf("PushSecret pushes to %v, want %s", name, testChartStore)
				}
			}
			data, _, _ := unstructured.NestedSlice(o.Object, "spec", "data")
			for _, d := range data {
				sourceKey, _, _ := unstructured.NestedString(d.(map[string]any), "match", "secretKey")
				storeKey, _, _ := unstructured.NestedString(d.(map[string]any), "match", "remoteRef", "remoteKey")
				if pushed[storeKey] {
					t.Errorf("%s is pushed twice", storeKey)
				}
				pushed[storeKey] = true
				path, ok := wantPushed[storeKey]
				if !ok {
					t.Errorf("the chart pushes %s, which aectl does not write", storeKey)
					continue
				}
				if sourceKey != platformsecrets.Key(path) {
					t.Errorf("%s is pushed from key %s, aectl writes it under %s", storeKey, sourceKey, platformsecrets.Key(path))
				}
			}
		case "ExternalSecret":
			if store, _, _ := unstructured.NestedString(o.Object, "spec", "secretStoreRef", "name"); store != testChartStore {
				t.Errorf("ExternalSecret %s reads store %s, want %s", o.GetName(), store, testChartStore)
			}
			for _, r := range externalSecretRefs([]unstructured.Unstructured{o}) {
				reads = append(reads, r.storeKey)
			}
		}
	}
	for k := range wantPushed {
		if !pushed[k] {
			t.Errorf("aectl writes %s, which the chart does not push", wantPushed[k])
		}
	}
	if thunder {
		reads = append(reads, sreStoreKeys(t)...)
	}
	for _, k := range append(slices.Collect(maps.Keys(pushed)), reads...) {
		if !storeKeyRule.MatchString(k) {
			t.Errorf("store key %q breaks the rule %s", k, storeKeyRule)
		}
	}
	for _, k := range reads {
		if !pushed[k] {
			t.Errorf("an ExternalSecret reads %s, which the PushSecret does not push", k)
		}
	}
}

// sreStoreKeys are the store keys of the SRE ExternalSecrets aectl applies,
// under this config's prefix.
func sreStoreKeys(t *testing.T) []string {
	t.Helper()
	p := sreParams{ObsNamespace: "obs", PlatformSecretStore: testChartStore, KeyPrefix: platformSecretsKeyPrefix(), ForceSync: "1"}
	var keys []string
	for _, tmpl := range []string{sreAgentSecretsTmpl, sreObserverClientSecretTmpl, srePlaneSecretsTmpl} {
		out, err := renderTemplate("sre", tmpl, p)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range externalSecretRefs(decodeManifests(t, out)) {
			keys = append(keys, r.storeKey)
		}
	}
	return keys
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

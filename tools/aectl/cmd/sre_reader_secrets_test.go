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
	"context"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/wso2/aep/aectl/internal/platformsecrets"
)

// testForceSync stands in for the per-run force-sync stamp.
const (
	testForceSync = "1790592655"
	testStore     = "platform-store"
	testStoreKey  = platformsecrets.DefaultStoreKey
)

// fakeExternalSecrets is the cluster's ExternalSecrets as the reader repoint
// sees them: one optional object, and a record of every apply.
type fakeExternalSecrets struct {
	obj     *unstructured.Unstructured
	applied []string
	gets    []string
}

func (f *fakeExternalSecrets) Get(_ context.Context, apiVersion, kind, ns, name string) (*unstructured.Unstructured, error) {
	f.gets = append(f.gets, apiVersion+" "+kind+" "+ns+"/"+name)
	return f.obj, nil
}

func (f *fakeExternalSecrets) ApplyYAML(_ context.Context, _, _ string, manifests string) error {
	f.applied = append(f.applied, manifests)
	return nil
}

// readerExternalSecret is r's ExternalSecret as an installer left it, reading
// property of the key entry through the given store.
func readerExternalSecret(r sreReaderSecret, store, key, property string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "external-secrets.io/v1",
		"kind":       "ExternalSecret",
		"metadata":   map[string]any{"name": r.name, "namespace": defaultObsNamespace},
		"spec": map[string]any{
			"refreshInterval": "1h",
			"secretStoreRef":  map[string]any{"kind": "ClusterSecretStore", "name": store},
			"target":          map[string]any{"name": r.name},
			"data": []any{map[string]any{
				"secretKey": r.secretKey,
				"remoteRef": map[string]any{"key": key, "property": property},
			}},
		},
	}}
}

// forEachReader runs f for the observer's and the SRE agent's reader secret.
func forEachReader(t *testing.T, f func(t *testing.T, r sreReaderSecret, prop string)) {
	t.Helper()
	if len(sreReaderSecrets) != 2 {
		t.Fatalf("sreReaderSecrets has %d entries, want the observer's and the SRE agent's", len(sreReaderSecrets))
	}
	for _, r := range sreReaderSecrets {
		t.Run(r.name, func(t *testing.T) { f(t, r, platformsecrets.Key(r.path)) })
	}
}

func repoint(t *testing.T, es *fakeExternalSecrets, r sreReaderSecret, storeKey string) bool {
	t.Helper()
	changed, _, err := pointAtReaderSecret(context.Background(), es, r, defaultObsNamespace, testStore, storeKey, testForceSync)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	return changed
}

func TestSREReaderSecretOf(t *testing.T) {
	for clientID, name := range map[string]string{
		observerReaderClientID: observerSecretName,
		"openchoreo-rca-agent": "rca-agent-secret",
	} {
		if r, ok := sreReaderSecretOf(clientID); !ok || r.name != name {
			t.Errorf("sreReaderSecretOf(%q) = %q, %v; want %q", clientID, r.name, ok, name)
		}
	}
	if _, ok := sreReaderSecretOf("aep-api-client"); ok {
		t.Error("a client no plane workload logs in with has a reader secret")
	}
}

func TestPointAtReaderSecret_PlaneAbsent_NoApply(t *testing.T) {
	forEachReader(t, func(t *testing.T, r sreReaderSecret, _ string) {
		es := &fakeExternalSecrets{}
		if repoint(t, es, r, testStoreKey) || len(es.applied) != 0 {
			t.Fatalf("applied=%d, want no write when %s is absent", len(es.applied), r.name)
		}
		if want := "external-secrets.io/v1 ExternalSecret " + defaultObsNamespace + "/" + r.name; len(es.gets) != 1 || es.gets[0] != want {
			t.Fatalf("gets = %v, want %s", es.gets, want)
		}
	})
}

// A reader on the installer's own key is taken over with the manifest
// `aectl sre install` applies.
func TestPointAtReaderSecret_InstallerKey_PatchedToTheAEPKey(t *testing.T) {
	forEachReader(t, func(t *testing.T, r sreReaderSecret, prop string) {
		es := &fakeExternalSecrets{obj: readerExternalSecret(r, "default", "installer-client-secret", "value")}
		if !repoint(t, es, r, testStoreKey) || len(es.applied) != 1 {
			t.Fatalf("applied=%d, want one apply", len(es.applied))
		}
		got := es.applied[0]
		want, err := renderTemplate(r.tmplName, r.tmpl,
			sreParams{ObsNamespace: defaultObsNamespace, PlatformSecretStore: testStore, StoreKey: testStoreKey, ForceSync: testForceSync})
		if err != nil {
			t.Fatalf("render: %v", err)
		}
		if got != want {
			t.Errorf("applied manifest differs from %s's template\n--- got\n%s\n--- want\n%s", r.name, got, want)
		}
		for _, s := range []string{"name: " + r.name, `key: "` + testStoreKey + `", property: ` + prop, "name: " + testStore, "namespace: " + defaultObsNamespace, `force-sync: "` + testForceSync + `"`} {
			if !strings.Contains(got, s) {
				t.Errorf("applied manifest missing %q\n%s", s, got)
			}
		}
	})
}

// The repoint reports the version ESO synced before it, which the wait for
// ESO's sync of the new reference compares against.
func TestPointAtReaderSecret_ReportsTheSyncedVersionBefore(t *testing.T) {
	forEachReader(t, func(t *testing.T, r sreReaderSecret, _ string) {
		obj := readerExternalSecret(r, "default", "installer-client-secret", "value")
		obj.Object["status"] = map[string]any{"syncedResourceVersion": "1-aaaa"}
		_, before, err := pointAtReaderSecret(context.Background(), &fakeExternalSecrets{obj: obj}, r, defaultObsNamespace, testStore, testStoreKey, testForceSync)
		if err != nil || before != "1-aaaa" {
			t.Fatalf("before = %q, %v; want 1-aaaa", before, err)
		}
	})
}

// A store mismatch is as wrong as a key mismatch: the AEP key lives only
// behind the platform's store.
func TestPointAtReaderSecret_RightKeyWrongStore_Patched(t *testing.T) {
	forEachReader(t, func(t *testing.T, r sreReaderSecret, prop string) {
		es := &fakeExternalSecrets{obj: readerExternalSecret(r, "default", testStoreKey, prop)}
		if !repoint(t, es, r, testStoreKey) || len(es.applied) != 1 {
			t.Fatalf("applied=%d, want one apply", len(es.applied))
		}
	})
}

func TestPointAtReaderSecret_AlreadyCorrect_NoWrite(t *testing.T) {
	forEachReader(t, func(t *testing.T, r sreReaderSecret, prop string) {
		es := &fakeExternalSecrets{obj: readerExternalSecret(r, testStore, testStoreKey, prop)}
		if repoint(t, es, r, testStoreKey) || len(es.applied) != 0 {
			t.Fatalf("applied=%d, want no write when already pointed at the AEP key", len(es.applied))
		}
	})
}

// A reader of its own store entry, one entry per path, is moved to its
// property of the platform's one entry.
func TestPointAtReaderSecret_PerPathEntry_Patched(t *testing.T) {
	forEachReader(t, func(t *testing.T, r sreReaderSecret, _ string) {
		es := &fakeExternalSecrets{obj: readerExternalSecret(r, testStore, r.path, "value")}
		if !repoint(t, es, r, testStoreKey) || len(es.applied) != 1 {
			t.Fatalf("applied=%d, want one apply", len(es.applied))
		}
	})
}

// Under another store key the reader's entry moves with it.
func TestPointAtReaderSecret_StoreKey(t *testing.T) {
	forEachReader(t, func(t *testing.T, r sreReaderSecret, prop string) {
		es := &fakeExternalSecrets{obj: readerExternalSecret(r, testStore, testStoreKey, prop)}
		if !repoint(t, es, r, "org/ae") || len(es.applied) != 1 || !strings.Contains(es.applied[0], `key: "org/ae", property: `+prop) {
			t.Fatalf("applied=%v, want the other store key", es.applied)
		}
	})
}

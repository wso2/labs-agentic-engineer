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
	"encoding/json"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spf13/viper"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/wso2/aep/aectl/internal/platformsecrets"
)

// newSourceStore is the source Secret's store on a fake cluster, holding seed.
func newSourceStore(t *testing.T, seed map[string]string) *platformsecrets.Store {
	t.Helper()
	s := platformsecrets.New(fake.NewClientset(), platformsecrets.DefaultNamespace)
	for path, value := range seed {
		if err := s.Put(context.Background(), path, value); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func get(t *testing.T, s *platformsecrets.Store, path string) string {
	t.Helper()
	v, err := s.Get(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// A re-run install (make dev-env) must leave every generated secret as it
// is: the Postgres volume, Thunder's registered clients and the GitHub hooks
// on the relay channel all hold the old values.
func TestWritePlatformSecrets_KeepsExistingGeneratedSecrets(t *testing.T) {
	existing := map[string]string{
		"aep/postgres-password":           "pg-old",
		"aep/opensearch-password":         "os-old",
		webhookRelaySeedPath:              "relay-old",
		"aep/idp-clients/aep-api-client":  "api-old",
		"aep/thunder-admin/client-secret": "admin-old",
	}
	s := newSourceStore(t, existing)
	inputs := []platformInput{{"aep/thunder-admin/client-secret", "admin-new"}}
	if _, err := writePlatformSecrets(context.Background(), s, inputs); err != nil {
		t.Fatal(err)
	}
	for path, want := range existing {
		if path == "aep/thunder-admin/client-secret" {
			continue
		}
		if get(t, s, path) != want {
			t.Errorf("%s was rewritten", path)
		}
	}
	// Inputs are written over what the Secret held.
	if get(t, s, "aep/thunder-admin/client-secret") != "admin-new" {
		t.Errorf("thunder admin secret not overwritten")
	}
	// Absent generated secrets are seeded.
	if get(t, s, "aep/idp-clients/bff-git-service") == "" {
		t.Errorf("missing generated secret not seeded")
	}
}

// A first install generates every generated secret and no imported one.
func TestWritePlatformSecrets_FirstInstall(t *testing.T) {
	s := newSourceStore(t, nil)
	seeded, err := writePlatformSecrets(context.Background(), s, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(seeded) != len(generatedPlatformSecrets()) {
		t.Fatalf("seeded %d of %d", len(seeded), len(generatedPlatformSecrets()))
	}
	if get(t, s, jevKeyPath) != "" {
		t.Error("an imported key must never be generated")
	}
}

func TestSeedGeneratedSecrets(t *testing.T) {
	gen := []generatedSecret{{path: "aep/x", generate: func() (string, error) { return "fresh", nil }}}
	t.Run("present: no write", func(t *testing.T) {
		seeded, err := seedGeneratedSecrets(gen, seedStore{
			exists: func(string) (bool, error) { return true, nil },
			put:    func(p, _ string) error { t.Errorf("put %s on a present key", p); return nil },
		})
		if err != nil || len(seeded) != 0 {
			t.Fatalf("seeded=%v err=%v", seeded, err)
		}
	})
	t.Run("raced: another writer's key is kept", func(t *testing.T) {
		seeded, err := seedGeneratedSecrets(gen, seedStore{
			exists: func(string) (bool, error) { return false, nil },
			put:    func(string, string) error { return platformsecrets.ErrExists },
		})
		if err != nil || len(seeded) != 0 {
			t.Fatalf("seeded=%v err=%v", seeded, err)
		}
	})
	t.Run("read fails: error, no write", func(t *testing.T) {
		_, err := seedGeneratedSecrets(gen, seedStore{
			exists: func(string) (bool, error) { return false, errors.New("forbidden") },
			put:    func(string, string) error { t.Error("put after a failed read"); return nil },
		})
		if err == nil || !strings.Contains(err.Error(), "aep/x") {
			t.Fatalf("want an error naming the path, got %v", err)
		}
	})
	t.Run("imported: never written", func(t *testing.T) {
		seeded, err := seedGeneratedSecrets([]generatedSecret{{path: jevKeyPath}}, seedStore{
			exists: func(string) (bool, error) { return false, nil },
			put:    func(p, _ string) error { t.Errorf("put %s", p); return nil },
		})
		if err != nil || len(seeded) != 0 {
			t.Fatalf("seeded=%v err=%v", seeded, err)
		}
	})
	t.Run("write fails: error without the value", func(t *testing.T) {
		_, err := seedGeneratedSecrets(gen, seedStore{
			exists: func(string) (bool, error) { return false, nil },
			put:    func(string, string) error { return errors.New("500") },
		})
		if err == nil || strings.Contains(err.Error(), "fresh") {
			t.Fatalf("want an error that does not carry the value, got %v", err)
		}
	})
}

// The relay seed is 64 hex chars (`platform secret import` trims values).
func TestWebhookRelaySeedSecret_Hex(t *testing.T) {
	v, err := webhookRelaySeedSecret.generate()
	if err != nil || !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(v) {
		t.Fatalf("seed must be 64 hex chars, got %d chars (err %v)", len(v), err)
	}
}

func esObject(ns, name, target string, data ...[3]string) unstructured.Unstructured {
	var items []interface{}
	for _, d := range data {
		items = append(items, map[string]interface{}{
			"secretKey": d[0],
			"remoteRef": map[string]interface{}{"key": d[1], "property": d[2]},
		})
	}
	spec := map[string]interface{}{"data": items}
	if target != "" {
		spec["target"] = map[string]interface{}{"name": target}
	}
	return unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": externalSecretAPIVersion, "kind": "ExternalSecret",
		"metadata": map[string]interface{}{"name": name, "namespace": ns},
		"spec":     spec,
	}}
}

// fakeES serves List/Get/Patch of ExternalSecrets from memory.
type fakeES struct {
	items   []unstructured.Unstructured
	patched []string
	// onPatch lets a test play ESO: it updates the object's status. prev is
	// ESO's version of the object before the patch.
	onPatch func(obj *unstructured.Unstructured, prev string)
}

func (f *fakeES) List(_ context.Context, _, _, ns string) ([]unstructured.Unstructured, error) {
	var out []unstructured.Unstructured
	for _, it := range f.items {
		if ns == "" || it.GetNamespace() == ns {
			out = append(out, it)
		}
	}
	return out, nil
}

func (f *fakeES) Get(_ context.Context, _, _, ns, name string) (*unstructured.Unstructured, error) {
	for i := range f.items {
		if f.items[i].GetNamespace() == ns && f.items[i].GetName() == name {
			return &f.items[i], nil
		}
	}
	return nil, nil
}

// Patch applies the annotations of a merge patch, as forceSync sends.
func (f *fakeES) Patch(_ context.Context, _, _, ns, name string, _ types.PatchType, data []byte) error {
	f.patched = append(f.patched, name)
	var p struct {
		Metadata struct {
			Annotations map[string]string `json:"annotations"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return err
	}
	for i := range f.items {
		obj := &f.items[i]
		if obj.GetNamespace() != ns || obj.GetName() != name {
			continue
		}
		prev := esoResourceVersion(obj)
		annotations := obj.GetAnnotations()
		if annotations == nil {
			annotations = map[string]string{}
		}
		maps.Copy(annotations, p.Metadata.Annotations)
		obj.SetAnnotations(annotations)
		if f.onPatch != nil {
			f.onPatch(obj, prev)
		}
	}
	return nil
}

func setStatus(obj *unstructured.Unstructured, version, ready string) {
	_ = unstructured.SetNestedField(obj.Object, time.Now().UTC().Format(time.RFC3339), "status", "refreshTime")
	_ = unstructured.SetNestedField(obj.Object, version, "status", "syncedResourceVersion")
	_ = unstructured.SetNestedSlice(obj.Object, []interface{}{map[string]interface{}{"type": "Ready", "status": ready}}, "status", "conditions")
}

// markSynced is ESO having synced obj as it is now.
func markSynced(obj *unstructured.Unstructured) { setStatus(obj, esoResourceVersion(obj), "True") }

// The version ESO 2.0.1 recorded for a live PushSecret.
func TestESOResourceVersion_MatchesESO(t *testing.T) {
	obj := pushSecretObject("aep-kv")
	obj.SetGeneration(1)
	obj.SetAnnotations(map[string]string{
		"force-sync":                     "1796104384627171000",
		"meta.helm.sh/release-name":      "aep-platform",
		"meta.helm.sh/release-namespace": "wso2-aep",
	})
	obj.SetLabels(map[string]string{"app.kubernetes.io/managed-by": "Helm", "app.kubernetes.io/part-of": "aep"})
	if got, want := esoResourceVersion(&obj), "1-b1549a7784cc235e4dc2f93b4992afa1a94a92d35c7e176f38cce9c0"; got != want {
		t.Fatalf("esoResourceVersion = %s, want %s", got, want)
	}
}

// A status of the object before the nudge is not a sync of the nudge.
func TestForceSync_WaitsForASyncOfTheNudgedObject(t *testing.T) {
	es := &fakeES{items: []unstructured.Unstructured{pushSecretObject("aep-kv")}}
	markSynced(&es.items[0])
	failed, err := forceSync(context.Background(), es, pushSecretAPIVersion, "PushSecret", "aep-kv",
		[]string{platformPushSecretName}, 50*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if failed[platformPushSecretName] == "" {
		t.Fatalf("a status from before the nudge counted as synced: %v", failed)
	}
}

// A reconcile of the object before the nudge that completes after it changes
// the status, but is not a sync of the nudge.
func TestForceSync_AnEarlierReconcileIsNotASyncOfTheNudge(t *testing.T) {
	es := &fakeES{items: []unstructured.Unstructured{pushSecretObject("aep-kv")}}
	setStatus(&es.items[0], "0-older", "True")
	es.onPatch = func(obj *unstructured.Unstructured, prev string) { setStatus(obj, prev, "True") }
	failed, err := forceSync(context.Background(), es, pushSecretAPIVersion, "PushSecret", "aep-kv",
		[]string{platformPushSecretName}, 50*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if failed[platformPushSecretName] == "" {
		t.Fatalf("an earlier reconcile counted as a sync of the nudge: %v", failed)
	}
}

// Only ExternalSecrets that read a platform path are nudged; one that syncs
// after the nudge is in sync, one that does not is reported by its Secret.
func TestSyncExternalSecretsNow(t *testing.T) {
	es := &fakeES{items: []unstructured.Unstructured{
		esObject("wso2-aep", "postgres-secrets", "", [3]string{"POSTGRES_PASSWORD", platformsecrets.DefaultStoreKey, "postgres-password"}),
		esObject("wso2-aep", "aep-idp-client-secrets", "", [3]string{"AEP_API_CLIENT_SECRET", platformsecrets.DefaultStoreKey, "idp-clients.aep-api-client"}),
		esObject("wso2-aep", "aep-jev", "", [3]string{"K", platformsecrets.DefaultStoreKey, "jev-api-key"}),
		esObject("wso2-aep", "other-entry", "", [3]string{"K", "other-entry", "postgres-password"}),
	}}
	for i := range es.items {
		markSynced(&es.items[i])
	}
	es.onPatch = func(obj *unstructured.Unstructured, _ string) {
		if obj.GetName() == "postgres-secrets" {
			markSynced(obj) // ESO re-read it
		}
	}
	unsynced, err := syncExternalSecretsNow(context.Background(), es, "wso2-aep",
		[]string{"aep/postgres-password", "aep/idp-clients/aep-api-client"}, 50*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if len(unsynced) != 1 || unsynced[thunderSecretsName] == "" {
		t.Fatalf("unsynced = %v", unsynced)
	}
	for _, n := range es.patched {
		if n == "aep-jev" || n == "other-entry" {
			t.Errorf("%s, which reads no platform path, was nudged", n)
		}
	}
	skip := clientsReadingUnsynced(unsynced)
	if skip["aep-api-client"] == "" || skip["aep-console-client"] != "" {
		t.Fatalf("skip = %v", skip)
	}
}

func pushSecretObject(ns string) unstructured.Unstructured {
	return unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": pushSecretAPIVersion, "kind": "PushSecret",
		"metadata": map[string]interface{}{"name": platformPushSecretName, "namespace": ns},
	}}
}

// The push runs first; once it has pushed, the pull of the platform's
// ExternalSecrets follows.
func TestSyncPlatformSecretsNow_PushesThenPulls(t *testing.T) {
	es := &fakeES{items: []unstructured.Unstructured{
		pushSecretObject("aep-kv"),
		esObject("wso2-aep", "postgres-secrets", "", [3]string{"POSTGRES_PASSWORD", platformsecrets.DefaultStoreKey, "postgres-password"}),
	}}
	for i := range es.items {
		markSynced(&es.items[i])
	}
	es.onPatch = func(obj *unstructured.Unstructured, _ string) { markSynced(obj) }
	unsynced, err := syncPlatformSecretsNow(context.Background(), es, "wso2-aep", "aep-kv",
		[]string{"aep/postgres-password"}, 50*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if len(unsynced) != 0 {
		t.Fatalf("unsynced = %v", unsynced)
	}
	if strings.Join(es.patched, ",") != platformPushSecretName+",postgres-secrets" {
		t.Errorf("nudged %v, want the PushSecret then the ExternalSecret", es.patched)
	}
}

// A push that does not complete leaves every target unsynced, and nothing is
// pulled: the store still holds the previous values.
func TestSyncPlatformSecretsNow_FailedPushPullsNothing(t *testing.T) {
	es := &fakeES{items: []unstructured.Unstructured{
		pushSecretObject("aep-kv"),
		esObject("wso2-aep", "postgres-secrets", "", [3]string{"POSTGRES_PASSWORD", platformsecrets.DefaultStoreKey, "postgres-password"}),
	}}
	for i := range es.items {
		markSynced(&es.items[i])
	}
	unsynced, err := syncPlatformSecretsNow(context.Background(), es, "wso2-aep", "aep-kv",
		[]string{"aep/postgres-password"}, 50*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(unsynced[postgresSecretName], "not pushed") {
		t.Fatalf("unsynced = %v", unsynced)
	}
	if slices.Contains(es.patched, "postgres-secrets") {
		t.Error("an ExternalSecret was pulled after a failed push")
	}
}

// A failed push is an error even when no ExternalSecret reads the paths.
func TestSyncPlatformSecretsNow_FailedPushWithNoTargets(t *testing.T) {
	es := &fakeES{items: []unstructured.Unstructured{pushSecretObject("aep-kv")}}
	markSynced(&es.items[0])
	_, err := syncPlatformSecretsNow(context.Background(), es, "other-ns", "aep-kv",
		[]string{"aep/postgres-password"}, 50*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "push to the store") {
		t.Fatalf("err = %v", err)
	}
}

// An update requires every key the platform reads: a missing generated or
// input key names the install that writes it, a missing imported one its
// import.
func TestRequirePlatformSecrets(t *testing.T) {
	t.Cleanup(viper.Reset)
	viper.Set("ae_studio.jev.enabled", true)
	all := map[string]string{}
	for _, path := range platformSecretPaths() {
		all[path] = "v"
	}
	st := sourceSeedStore(context.Background(), newSourceStore(t, all))
	if err := requirePlatformSecrets(st); err != nil {
		t.Fatalf("all present: %v", err)
	}

	without := maps.Clone(all)
	delete(without, "aep/postgres-password")
	delete(without, jevKeyPath)
	err := requirePlatformSecrets(sourceSeedStore(context.Background(), newSourceStore(t, without)))
	if err == nil {
		t.Fatal("missing keys were not reported")
	}
	for _, want := range []string{"aep/postgres-password", "install --reuse-secrets", "secret import --path " + jevKeyPath} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q: %v", want, err)
		}
	}
}

// Jev on needs its imported key; a missing one names the import command.
func TestRequireImportedSecrets_Jev(t *testing.T) {
	t.Cleanup(viper.Reset)
	viper.Set("ae_studio.jev.enabled", true)
	st := sourceSeedStore(context.Background(), newSourceStore(t, nil))
	err := requireImportedSecrets(st)
	if err == nil || !strings.Contains(err.Error(), "secret import --path "+jevKeyPath) {
		t.Fatalf("err = %v", err)
	}
	st = sourceSeedStore(context.Background(), newSourceStore(t, map[string]string{jevKeyPath: "k"}))
	if err := requireImportedSecrets(st); err != nil {
		t.Fatal(err)
	}
}

// A role that already takes the Secret's password is left alone: an ALTER is
// harmless, but restarting its clients is not free.
func TestApplyPostgresRolePassword(t *testing.T) {
	var altered, restarted int
	st := postgresRoleSteps{
		authenticates: func(context.Context, string) bool { return true },
		alter:         func(context.Context, string) error { altered++; return nil },
		restartClients: func(context.Context) ([]string, error) {
			restarted++
			return []string{"aep-api", "temporal-frontend"}, nil
		},
	}
	if changed, err := applyPostgresRolePassword(context.Background(), "pw", st); err != nil || changed || altered+restarted != 0 {
		t.Fatalf("in sync: changed=%t err=%v altered=%d restarted=%d", changed, err, altered, restarted)
	}
	// A changed role password strands every running client on the old one:
	// temporal-frontend then fails each DB call while it stays Ready.
	st.authenticates = func(context.Context, string) bool { return false }
	if changed, err := applyPostgresRolePassword(context.Background(), "pw", st); err != nil || !changed || altered != 1 || restarted != 1 {
		t.Fatalf("drifted: changed=%t err=%v altered=%d restarted=%d", changed, err, altered, restarted)
	}
	st.alter = func(context.Context, string) error { return errors.New("boom") }
	if _, err := applyPostgresRolePassword(context.Background(), "pw", st); err == nil || restarted != 1 {
		t.Fatalf("failed ALTER must not restart: err=%v restarted=%d", err, restarted)
	}
}

func TestDeploymentsReadingSecret(t *testing.T) {
	dep := func(name string, c corev1.Container) *appsv1.Deployment {
		return &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: name},
			Spec:       appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{c}}}},
		}
	}
	ref := func(secret string) corev1.Container {
		return corev1.Container{Env: []corev1.EnvVar{{Name: "P", ValueFrom: &corev1.EnvVarSource{
			SecretKeyRef: &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: secret}, Key: "k"}}}}}
	}
	from := corev1.Container{EnvFrom: []corev1.EnvFromSource{{SecretRef: &corev1.SecretEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: "postgres-secrets"}}}}}
	c := fake.NewSimpleClientset(
		dep("aep-api", ref("postgres-secrets")),
		dep("temporal-frontend", from),
		dep("aep-console", ref("other")),
	)
	got, err := deploymentsReadingSecret(context.Background(), c, "ns", "postgres-secrets")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "aep-api,temporal-frontend" {
		t.Fatalf("got %v", got)
	}
}

func planeObject(kind, ns, name, store string) unstructured.Unstructured {
	spec := map[string]interface{}{}
	if store != "" {
		spec["secretStoreRef"] = map[string]interface{}{"name": store}
	}
	return unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "openchoreo.dev/v1alpha1", "kind": kind,
		"metadata": map[string]interface{}{"name": name, "namespace": ns},
		"spec":     spec,
	}}
}

// The store is the one the secret target plane names: by default the
// ClusterDataPlane "default", a DataPlane in the org namespace when
// configured.
func TestPlatformSecretStore_FromThePlane(t *testing.T) {
	t.Cleanup(viper.Reset)
	es := &fakeES{items: []unstructured.Unstructured{
		planeObject("ClusterDataPlane", "", "default", "oc-store"),
		planeObject("DataPlane", "acme", "edge", "edge-store"),
	}}
	if got, err := platformSecretStore(context.Background(), es); err != nil || got != "oc-store" {
		t.Fatalf("default plane: got %q, err %v", got, err)
	}
	viper.Set("oc.secret_target_plane.kind", "DataPlane")
	viper.Set("oc.secret_target_plane.name", "edge")
	viper.Set("oc.default_org_namespace", "acme")
	if got, err := platformSecretStore(context.Background(), es); err != nil || got != "edge-store" {
		t.Fatalf("DataPlane: got %q, err %v", got, err)
	}
}

// A plane that is absent or names no store stops before Helm, naming the
// plane.
func TestPlatformSecretStore_NoStore(t *testing.T) {
	t.Cleanup(viper.Reset)
	es := &fakeES{}
	if _, err := platformSecretStore(context.Background(), es); err == nil || !strings.Contains(err.Error(), "ClusterDataPlane default not found") {
		t.Fatalf("absent plane: err = %v", err)
	}
	es.items = []unstructured.Unstructured{planeObject("ClusterDataPlane", "", "default", "")}
	if _, err := platformSecretStore(context.Background(), es); err == nil || !strings.Contains(err.Error(), "names no secret store") {
		t.Fatalf("plane without store: err = %v", err)
	}
}

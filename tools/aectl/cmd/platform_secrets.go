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
	"crypto/sha3"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/viper"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"

	"github.com/wso2/aep/aectl/internal/bootstrap"
	"github.com/wso2/aep/aectl/internal/config"
	k8s "github.com/wso2/aep/aectl/internal/kubernetes"
	"github.com/wso2/aep/aectl/internal/platformsecrets"
)

// The platform's secrets live in one source Secret (internal/platformsecrets),
// which the chart's PushSecret pushes to the store and its ExternalSecrets
// pull back where pods read them.
//
// A platform secret aectl GENERATES (as opposed to one it is given, like the
// Thunder admin credentials) is created once and never rewritten: something
// outside the source Secret holds it from then on. The Postgres volume keeps
// the role password it was initialised with, Thunder keeps each client's
// registered secret, GitHub keeps every hook's relay channel (derived from the
// relay seed), OpenSearch keeps its admin password. Rewriting one rotates it
// behind those holders' backs.

// generatedSecret is one platform secret aectl generates. generate is nil
// for a key an operator imports (`platform secret import`), which seeding
// never writes.
type generatedSecret struct {
	path     string
	generate func() (string, error)
}

// jevKeyPath is the Jev key, imported, and pushed only with Jev on.
const jevKeyPath = "aep/jev-api-key"

// importedClientNames are the clients whose secrets the IdP's admin creates
// where aectl creates none (on Asgardeo: deployments/scripts/ae-asgardeo-apps.sh)
// and imports under aep/idp-clients/<name>: aep-api's own client, the
// AE-only client aep-api calls every org's pod with, aectl's own client
// (OpenChoreo's Secret API), and the one org's publisher and AE Studio
// clients. They are the confidential clients of asgardeoClients, whose
// secrets aectl generates where it creates them.
var importedClientNames = []string{
	"aep-api-client",
	"ae-studio-internal",
	"aectl-openchoreo",
	"org-publisher",
	"org-studio",
}

// importedClientSecrets are the client secrets an install imports and never
// generates: those of importedClientNames with imported clients, none where
// aectl creates the clients (where it generates every client secret).
func importedClientSecrets() []generatedSecret {
	if platformIDPClients() != config.ClientsImported {
		return nil
	}
	out := make([]generatedSecret, 0, len(importedClientNames))
	for _, name := range importedClientNames {
		out = append(out, generatedSecret{path: "aep/idp-clients/" + name})
	}
	return out
}

// importedSecretPaths are the secrets this install pushes that only an
// operator has: the imported client secrets, and the Jev key with Jev on.
func importedSecretPaths() []string {
	var paths []string
	for _, s := range importedClientSecrets() {
		paths = append(paths, s.path)
	}
	if viper.GetBool("ae_studio.jev.enabled") {
		paths = append(paths, jevKeyPath)
	}
	return paths
}

// requireImportedSecrets checks that each of importedSecretPaths is in the
// source Secret. A missing one is an error naming the command that imports
// it: aectl never generates one, and the chart's PushSecret would fail on it.
func requireImportedSecrets(st seedStore) error {
	var missing []string
	for _, path := range importedSecretPaths() {
		ok, err := st.exists(path)
		if err != nil {
			return fmt.Errorf("check secret %s: %w", path, err)
		}
		if !ok {
			missing = append(missing, path)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d imported secret(s) are not in the platform's secrets. The IdP's admin creates the clients of platform.idp.clients imported (on Asgardeo with deployments/scripts/ae-asgardeo-apps.sh, which writes one file per secret), and ae_studio.jev.enabled needs the Jev key. Import each:", len(missing))
	for _, path := range missing {
		fmt.Fprintf(&b, "\n  aectl platform secret import --path %s --value-file <file>", path)
	}
	return errors.New(b.String())
}

// requirePlatformSecrets checks that each path the platform reads for the
// current config is in the source Secret, for a command that writes none of
// them. A missing one is an error naming what writes it: an install for a
// generated or input secret, an import for an imported one.
func requirePlatformSecrets(st seedStore) error {
	missing, err := missingPlatformPaths(st)
	if err != nil {
		return err
	}
	imported := importedSecretPaths()
	missing = slices.DeleteFunc(missing, func(path string) bool { return slices.Contains(imported, path) })
	var errMissing error
	if len(missing) > 0 {
		errMissing = fmt.Errorf("%d secret(s) the platform reads are not in the platform's secrets: %s. Run aectl platform install --reuse-secrets, which writes them", len(missing), strings.Join(missing, ", "))
	}
	return errors.Join(errMissing, requireImportedSecrets(st))
}

// sealPlatformSecrets seals the source Secret for the push once it holds every
// path the platform reads, and is requirePlatformSecrets' error otherwise.
func sealPlatformSecrets(ctx context.Context, s *platformsecrets.Store) error {
	if err := requirePlatformSecrets(sourceSeedStore(ctx, s)); err != nil {
		return err
	}
	return s.Seal(ctx)
}

// missingPlatformPaths returns the paths the platform reads for the current
// config that the source Secret lacks. A push replaces the store entry with
// the Secret, so a push while one is missing drops it from the store.
func missingPlatformPaths(st seedStore) ([]string, error) {
	var missing []string
	for _, path := range platformSecretPaths() {
		ok, err := st.exists(path)
		if err != nil {
			return nil, fmt.Errorf("check secret %s: %w", path, err)
		}
		if !ok {
			missing = append(missing, path)
		}
	}
	return missing, nil
}

// generatedThunderClientSecrets are the Thunder clients' generated secrets.
func generatedThunderClientSecrets() []generatedSecret {
	out := make([]generatedSecret, 0, len(generatedThunderClientNames))
	for _, name := range generatedThunderClientNames {
		out = append(out, generatedSecret{
			path:     "aep/idp-clients/" + name,
			generate: func() (string, error) { return thunderClientSecretValue(name) },
		})
	}
	return out
}

// webhookRelaySeedSecret is the per-org relay channels' seed.
var webhookRelaySeedSecret = generatedSecret{path: webhookRelaySeedPath, generate: webhookRelaySeed}

// generatedAsgardeoClientSecrets are the generated secrets of the
// confidential clients aectl creates in an Asgardeo organization. Each is 32
// random bytes as hex, the form ae-asgardeo-apps.sh creates applications
// with.
func generatedAsgardeoClientSecrets() []generatedSecret {
	var out []generatedSecret
	for _, d := range asgardeoClients() {
		if d.clientType != "confidential" {
			continue
		}
		out = append(out, generatedSecret{
			path:     d.storePath(),
			generate: func() (string, error) { return bootstrap.GenerateHex(32) },
		})
	}
	return out
}

// generatedClientSecrets are the client secrets this install generates: the
// secrets of the clients aectl creates (on a ThunderID it administers, or in
// an Asgardeo organization), none where they are imported.
func generatedClientSecrets() []generatedSecret {
	switch platformIDPClients() {
	case config.ClientsThunder:
		return generatedThunderClientSecrets()
	case config.ClientsAsgardeo:
		return generatedAsgardeoClientSecrets()
	}
	return nil
}

// generatedPlatformSecrets is every secret an install generates.
func generatedPlatformSecrets() []generatedSecret {
	return append([]generatedSecret{
		{path: "aep/postgres-password", generate: func() (string, error) { return bootstrap.GeneratePassword(32) }},
		{path: "aep/opensearch-password", generate: func() (string, error) { return bootstrap.GeneratePassword(24) }},
		webhookRelaySeedSecret,
	}, generatedClientSecrets()...)
}

// seededSecret is a key seedGeneratedSecrets generated and wrote.
type seededSecret struct{ path string }

// seedStore is the store side of seeding: exists reports a key, put writes one
// create-only (platformsecrets.ErrExists when it is already there).
type seedStore struct {
	exists func(path string) (bool, error)
	put    func(path, value string) error
}

// sourceSeedStore is the source Secret as a seed target.
func sourceSeedStore(ctx context.Context, s *platformsecrets.Store) seedStore {
	return seedStore{
		exists: func(path string) (bool, error) { return s.Exists(ctx, path) },
		put:    func(path, value string) error { return s.Create(ctx, path, value) },
	}
}

// seedGeneratedSecrets generates and writes each of secrets that the store
// lacks and never touches one it has. An imported one (no generator) is left
// absent. A key that appears between the check and the write is kept. It
// returns what it wrote.
func seedGeneratedSecrets(secrets []generatedSecret, st seedStore) ([]seededSecret, error) {
	var seeded []seededSecret
	for _, g := range secrets {
		if g.generate == nil {
			continue
		}
		ok, err := st.exists(g.path)
		if err != nil {
			return seeded, fmt.Errorf("check secret %s: %w", g.path, err)
		}
		if ok {
			continue
		}
		value, err := g.generate()
		if err != nil {
			return seeded, fmt.Errorf("generate %s: %w", g.path, err)
		}
		if err := st.put(g.path, value); err != nil {
			if errors.Is(err, platformsecrets.ErrExists) {
				continue
			}
			return seeded, fmt.Errorf("write %s: %w", g.path, err)
		}
		seeded = append(seeded, seededSecret{path: g.path})
	}
	return seeded, nil
}

// platformInput is a secret an install is given, written as given.
type platformInput struct{ path, value string }

// writePlatformSecrets writes an install's inputs (overwriting: they are what
// the caller supplied this run) and seeds the generated secrets the store
// lacks. It returns what it seeded.
func writePlatformSecrets(ctx context.Context, s *platformsecrets.Store, inputs []platformInput) ([]seededSecret, error) {
	for _, in := range inputs {
		if err := s.Put(ctx, in.path, in.value); err != nil {
			return nil, err
		}
	}
	return seedGeneratedSecrets(generatedPlatformSecrets(), sourceSeedStore(ctx, s))
}

// externalSecretAPIVersion is the ESO API the chart's ExternalSecrets use.
const externalSecretAPIVersion = "external-secrets.io/v1"

// externalSecretLister lists and patches ExternalSecrets (k8s.Applier).
type externalSecretLister interface {
	List(ctx context.Context, apiVersion, kind, namespace string) ([]unstructured.Unstructured, error)
	Get(ctx context.Context, apiVersion, kind, namespace, name string) (*unstructured.Unstructured, error)
	Patch(ctx context.Context, apiVersion, kind, namespace, name string, patchType types.PatchType, body []byte) error
}

// externalSecretRef is one key of an ExternalSecret: the Secret key it fills
// from a property of a store entry.
type externalSecretRef struct {
	namespace, externalSecret, secret, key, storeKey, property string
}

// externalSecretRefs flattens ExternalSecrets into their per-key refs. Keys
// that read a whole entry, with no property, are left out.
func externalSecretRefs(items []unstructured.Unstructured) []externalSecretRef {
	var refs []externalSecretRef
	for _, es := range items {
		target, _, _ := unstructured.NestedString(es.Object, "spec", "target", "name")
		if target == "" {
			target = es.GetName()
		}
		data, _, _ := unstructured.NestedSlice(es.Object, "spec", "data")
		for _, d := range data {
			m, ok := d.(map[string]interface{})
			if !ok {
				continue
			}
			key, _, _ := unstructured.NestedString(m, "secretKey")
			storeKey, _, _ := unstructured.NestedString(m, "remoteRef", "key")
			prop, _, _ := unstructured.NestedString(m, "remoteRef", "property")
			if key == "" || storeKey == "" || prop == "" {
				continue
			}
			refs = append(refs, externalSecretRef{
				namespace: es.GetNamespace(), externalSecret: es.GetName(),
				secret: target, key: key, storeKey: storeKey, property: prop,
			})
		}
	}
	return refs
}

// platformSecretPaths is every path the platform reads for this config, each
// a property of the store entry that the chart's or the SRE ExternalSecrets
// read (TestPlatformSecrets_ChartAndAectlAgree): the install's inputs, the
// generated secrets (the relay seed with the relay on), and the imported
// ones. Each must be in the source Secret before Helm, and their Secrets are
// synced before anything reads them.
func platformSecretPaths() []string {
	paths := append([]string(nil), platformInputPaths()...)
	for _, g := range generatedPlatformSecrets() {
		if g.path == webhookRelaySeedPath && !webhookRelayEnabled() {
			continue
		}
		paths = append(paths, g.path)
	}
	return append(paths, importedSecretPaths()...)
}

// platformInputPaths are the paths an install writes from its inputs. The
// Thunder admin credentials are inputs only where the IdP is Thunder.
func platformInputPaths() []string {
	paths := []string{
		"aep/opensearch-username",
	}
	if !administersThunder() {
		return paths
	}
	return append(paths,
		"aep/thunder-admin/client-id",
		"aep/thunder-admin/client-secret",
	)
}

// pushSecretAPIVersion is the ESO API the chart's PushSecret uses.
const pushSecretAPIVersion = "external-secrets.io/v1alpha1"

// platformPushSecretName is the chart's PushSecret of the source Secret.
const platformPushSecretName = platformsecrets.SecretName

// externalSecretSyncTimeout bounds each wait for ESO to push or pull.
const externalSecretSyncTimeout = 90 * time.Second

// forceSync annotates each named ESO object so ESO reconciles it now, and
// waits until each is Ready with a sync of the annotated object. It returns
// the ones that did not (name -> reason).
func forceSync(ctx context.Context, es externalSecretLister, apiVersion, kind, namespace string, names []string, timeout time.Duration) (map[string]string, error) {
	patch := fmt.Sprintf(`{"metadata":{"annotations":{"force-sync":%q}}}`, strconv.FormatInt(time.Now().UnixNano(), 10))
	failed := map[string]string{}
	pending := map[string]bool{}
	for _, name := range names {
		if err := es.Patch(ctx, apiVersion, kind, namespace, name, types.MergePatchType, []byte(patch)); err != nil {
			failed[name] = fmt.Sprintf("could not nudge %s %s/%s: %v", kind, namespace, name, err)
			continue
		}
		pending[name] = true
	}

	deadline := time.Now().Add(timeout)
	for len(pending) > 0 {
		for name := range pending {
			obj, err := es.Get(ctx, apiVersion, kind, namespace, name)
			if err == nil && obj != nil && syncedAsIs(obj) {
				delete(pending, name)
			}
		}
		if len(pending) == 0 || time.Now().After(deadline) {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	for name := range pending {
		failed[name] = fmt.Sprintf("%s %s/%s did not sync within %s", kind, namespace, name, timeout)
	}
	return failed, nil
}

// externalSecretTargets maps each ExternalSecret in namespace that fills a key
// from one of paths to its target Secret.
func externalSecretTargets(ctx context.Context, es externalSecretLister, namespace string, paths []string) (map[string]string, error) {
	items, err := es.List(ctx, externalSecretAPIVersion, "ExternalSecret", namespace)
	if err != nil {
		return nil, fmt.Errorf("list ExternalSecrets in %s: %w", namespace, err)
	}
	storeKey := platformSecretsStoreKey()
	want := map[string]bool{}
	for _, p := range paths {
		want[platformsecrets.Key(p)] = true
	}
	targets := map[string]string{}
	for _, r := range externalSecretRefs(items) {
		if r.storeKey == storeKey && want[r.property] {
			targets[r.externalSecret] = r.secret
		}
	}
	return targets, nil
}

// syncExternalSecretsNow makes ESO pull now every ExternalSecret in namespace
// that fills a key from one of paths, and waits until each has synced since.
// It returns the target Secrets that did not (Secret name -> reason).
//
// A reader of an ESO-synced Secret (the Postgres role sync, Thunder client
// registration) must run after this: the Secret otherwise holds whatever ESO
// synced up to an hour ago, and acting on a value ESO is about to replace is
// a rotation that lands at the next refresh.
func syncExternalSecretsNow(ctx context.Context, es externalSecretLister, namespace string, paths []string, timeout time.Duration) (map[string]string, error) {
	targets, err := externalSecretTargets(ctx, es, namespace, paths)
	if err != nil {
		return nil, err
	}
	failed, err := forceSync(ctx, es, externalSecretAPIVersion, "ExternalSecret", namespace, slices.Collect(maps.Keys(targets)), timeout)
	if err != nil {
		return nil, err
	}
	unsynced := map[string]string{}
	for name, reason := range failed {
		unsynced[targets[name]] = reason
	}
	return unsynced, nil
}

// syncPlatformSecretsNow pushes the source Secret in sourceNamespace to the
// store, then pulls the ExternalSecrets of paths in platformNamespace. When
// the push does not complete, every target Secret is unsynced: a pull would
// only bring back what the store held before.
func syncPlatformSecretsNow(ctx context.Context, es externalSecretLister, platformNamespace, sourceNamespace string, paths []string, timeout time.Duration) (map[string]string, error) {
	failed, err := forceSync(ctx, es, pushSecretAPIVersion, "PushSecret", sourceNamespace, []string{platformPushSecretName}, timeout)
	if err != nil {
		return nil, err
	}
	reason, pushFailed := failed[platformPushSecretName]
	if !pushFailed {
		return syncExternalSecretsNow(ctx, es, platformNamespace, paths, timeout)
	}
	targets, err := externalSecretTargets(ctx, es, platformNamespace, paths)
	if err != nil {
		return nil, err
	}
	if len(targets) == 0 {
		return nil, fmt.Errorf("push to the store: %s", reason)
	}
	unsynced := map[string]string{}
	for _, secret := range targets {
		unsynced[secret] = "not pushed to the store: " + reason
	}
	return unsynced, nil
}

// syncedAsIs reports an ESO object Ready with a sync of its current metadata:
// status.syncedResourceVersion is the version ESO computes for the object it
// synced.
func syncedAsIs(es *unstructured.Unstructured) bool {
	synced, _, _ := unstructured.NestedString(es.Object, "status", "syncedResourceVersion")
	if synced != esoResourceVersion(es) {
		return false
	}
	conds, _, _ := unstructured.NestedSlice(es.Object, "status", "conditions")
	for _, c := range conds {
		m, ok := c.(map[string]interface{})
		if ok && m["type"] == "Ready" {
			return m["status"] == "True"
		}
	}
	return false
}

// esoResourceVersion is ESO's GetResourceVersion (ESO 2.0.1,
// pkg/controllers/util): the generation and a SHA3-224 of the labels and
// annotations as fmt prints them.
func esoResourceVersion(obj *unstructured.Unstructured) string {
	type meta struct {
		annotations map[string]string
		labels      map[string]string
	}
	h := sha3.Sum224(fmt.Appendf(nil, "%+v", meta{obj.GetAnnotations(), obj.GetLabels()}))
	return fmt.Sprintf("%d-%x", obj.GetGeneration(), h)
}

// syncPlatformExternalSecrets is syncPlatformSecretsNow of every platform
// secret path on the kubeconfig's cluster.
func syncPlatformExternalSecrets(ctx context.Context, namespace string) (map[string]string, error) {
	a, err := k8s.NewApplier(kubeconfig)
	if err != nil {
		return nil, fmt.Errorf("connect to cluster: %w", err)
	}
	return syncPlatformSecretsNow(ctx, a, namespace, platformSecretsNamespace(), platformSecretPaths(), externalSecretSyncTimeout)
}

// platformSecretsNamespace is the namespace of the source Secret
// (platform_secrets.namespace), passed to the chart as
// platformSecrets.namespace.
func platformSecretsNamespace() string {
	if ns := viper.GetString("platform_secrets.namespace"); ns != "" {
		return ns
	}
	return platformsecrets.DefaultNamespace
}

// platformSecretsStoreKey is the store entry that holds the platform's
// secrets (platform_secrets.store_key), passed to the chart as
// platformSecrets.storeKey.
func platformSecretsStoreKey() string {
	if k := viper.GetString("platform_secrets.store_key"); k != "" {
		return k
	}
	return platformsecrets.DefaultStoreKey
}

// platformSecretsOverrides are the chart values of the platform's secrets:
// the source namespace, the store key, and store, the ClusterSecretStore
// platformSecretStore discovered. Each is a name that may look like a
// number, so it is passed as a string.
func platformSecretsOverrides(store string) ([]string, error) {
	if err := validatePlatformSecretsStoreKey(); err != nil {
		return nil, err
	}
	return []string{
		"--set-string", "platformSecrets.namespace=" + platformSecretsNamespace(),
		"--set-string", "platformSecrets.storeKey=" + platformSecretsStoreKey(),
		"--set-string", "platformSecrets.secretStore=" + store,
	}, nil
}

// validatePlatformSecretsStoreKey refuses a platform_secrets.store_key
// outside the path rule.
func validatePlatformSecretsStoreKey() error {
	if err := platformsecrets.ValidateStoreKey(platformSecretsStoreKey()); err != nil {
		return fmt.Errorf("platform_secrets.store_key: %w", err)
	}
	return nil
}

// platformSecretStore is the ClusterSecretStore the secret target plane names
// (spec.secretStoreRef.name): the store OpenChoreo's Secret API writes the
// org secrets to, so the platform's secrets live beside them. A DataPlane is
// read in the org namespace.
func platformSecretStore(ctx context.Context, g objectGetter) (string, error) {
	plane := secretTargetPlane()
	kind, name := plane.Kind, plane.Name
	namespace := ""
	if kind == "DataPlane" {
		namespace = ocOrgNamespace()
	}
	obj, err := g.Get(ctx, "openchoreo.dev/v1alpha1", kind, namespace, name)
	if err != nil {
		return "", fmt.Errorf("read %s %s: %w", kind, name, err)
	}
	if obj == nil {
		return "", fmt.Errorf("%s %s not found: set oc.secret_target_plane to the OpenChoreo plane whose secret store the platform uses", kind, name)
	}
	store, _, _ := unstructured.NestedString(obj.Object, "spec", "secretStoreRef", "name")
	if store == "" {
		return "", fmt.Errorf("%s %s names no secret store (spec.secretStoreRef.name)", kind, name)
	}
	return store, nil
}

// openPlatformSecrets is the source Secret's store on the kubeconfig's cluster.
func openPlatformSecrets() (*platformsecrets.Store, error) {
	c, err := k8s.NewClient(kubeconfig)
	if err != nil {
		return nil, fmt.Errorf("connect to cluster: %w", err)
	}
	return platformsecrets.New(c, platformSecretsNamespace()), nil
}

// clientsReadingUnsynced maps unsynced Secrets to the clients of idpClients
// that read them (clientID -> reason): registering one would hand the IdP
// the stale value.
func clientsReadingUnsynced(unsynced map[string]string) map[string]string {
	skip := map[string]string{}
	for _, d := range idpClients() {
		if reason, ok := unsynced[d.secretNameOrDefault()]; ok && d.clientType == "confidential" {
			skip[d.clientID] = reason
		}
	}
	return skip
}

// orgClientStorePaths are the store paths of the org's two client secrets
// (orgClients).
var orgClientStorePaths = []string{"aep/idp-clients/org-publisher", "aep/idp-clients/org-studio"}

// regeneratedOrgClientSecrets lists the org's client secrets that a seed run
// generated. aep-api stores these two in the org's references when the org
// connects GitHub, so a new value leaves an org that is already connected
// with the previous one.
func regeneratedOrgClientSecrets(seeded []seededSecret) []string {
	var paths []string
	for _, s := range seeded {
		if slices.Contains(orgClientStorePaths, s.path) {
			paths = append(paths, s.path)
		}
	}
	return paths
}

// orgClientRepairWarning is the warning for the org client secrets that a
// seed run generated, or "" when it generated none. The steps are in the
// order that works: a restart of aep-api or a GitHub reconnect before aectl
// has registered the new secret stores, in the org, a secret that the IdP
// does not accept. aectl cannot do the repair: only aep-api writes an org's
// references, on GitHub connect.
func orgClientRepairWarning(seeded []seededSecret) string {
	paths := regeneratedOrgClientSecrets(seeded)
	if len(paths) == 0 {
		return ""
	}
	return fmt.Sprintf("Generated a new secret for the org's client (%s). An org that already connected GitHub still holds the previous secret, so its builds and its AE Studio cannot get a token. To repair, in this order: 1. make sure that aectl registered the org's clients (if this command stopped or skipped them, run 'aectl platform sync-clients' until it registers them); 2. restart aep-api; 3. reconnect GitHub in the console.", strings.Join(paths, ", "))
}

// describeSeeded is the one-line, value-free account of a seed run.
func describeSeeded(seeded []seededSecret) []string {
	var lines []string
	for _, s := range seeded {
		lines = append(lines, "Generated "+s.path)
	}
	return lines
}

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

// sre_reader_secrets.go — keeping the observability plane's workloads on the
// Thunder client secrets aectl registers for them.
//
// aectl owns openchoreo-observer-resource-reader-client and
// openchoreo-rca-agent: install and sync-clients set their Thunder secrets
// from the platform's secrets, replacing whatever the plane's installer
// registered. The observer and the SRE agent read their copies through the
// plane's ExternalSecrets observer-secret and rca-agent-secret, so whenever
// aectl makes a value authoritative it also points that ExternalSecret at it,
// with the very manifest `aectl sre install` applies. Otherwise a plane
// installed beside the platform, or one whose ExternalSecret still reads an
// older store layout, keeps a value Thunder no longer accepts.

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/kubernetes"

	k8s "github.com/wso2/aep/aectl/internal/kubernetes"
	"github.com/wso2/aep/aectl/internal/platformsecrets"
	"github.com/wso2/aep/aectl/internal/ui"
)

const (
	// defaultObsNamespace is where OpenChoreo's observability plane installs.
	defaultObsNamespace = "openchoreo-observability-plane"

	observerReaderClientID   = "openchoreo-observer-resource-reader-client"
	observerReaderStorePath  = "aep/idp-clients/oc-observer-reader"
	observerSecretName       = "observer-secret"
	observerSecretKey        = "UID_RESOLVER_OAUTH_CLIENT_SECRET"
	observerSecretRefreshCap = 2 * time.Minute
)

// sreReaderSecret is a plane ExternalSecret that carries the secret of a
// Thunder client aectl registers, and the template `aectl sre install`
// applies it with.
type sreReaderSecret struct {
	clientID, name, secretKey, path string
	tmplName, tmpl                  string
	// deployment names the Deployment that reads the Secret at start.
	deployment func(ctx context.Context, client kubernetes.Interface, ns string) (string, error)
}

var sreReaderSecrets = []sreReaderSecret{
	{
		clientID: observerReaderClientID, name: observerSecretName, secretKey: observerSecretKey, path: observerReaderStorePath,
		tmplName: "sre-observer-secret", tmpl: sreObserverClientSecretTmpl,
		deployment: func(context.Context, kubernetes.Interface, string) (string, error) { return "observer", nil },
	},
	{
		clientID: "openchoreo-rca-agent", name: "rca-agent-secret", secretKey: "OAUTH_CLIENT_SECRET", path: "aep/idp-clients/openchoreo-rca-agent",
		tmplName: "sre-secrets", tmpl: sreAgentSecretsTmpl,
		deployment: findSREAgentDeployment,
	},
}

// sreReaderSecretOf is the reader secret of a Thunder client, if any.
func sreReaderSecretOf(clientID string) (sreReaderSecret, bool) {
	for _, r := range sreReaderSecrets {
		if r.clientID == clientID {
			return r, true
		}
	}
	return sreReaderSecret{}, false
}

// externalSecretClient reads and applies ExternalSecrets; satisfied by
// *k8s.Applier.
type externalSecretClient interface {
	objectGetter
	yamlApplier
}

// pointAtReaderSecret applies r's template when r's ExternalSecret exists and
// does not already read r.path's property of the storeKey entry through
// store. It reports whether it wrote, and the ExternalSecret's
// syncedResourceVersion before the write. An absent ExternalSecret (no plane,
// or a plane that does not use one) is no write and no error. Only the reference
// is read and written, never the value. forceSync is the run's force-sync
// annotation value (sreParams.ForceSync), the same per-run stamp `aectl sre
// install` writes, so the two writers do not flip the annotation between an
// empty and a set value.
func pointAtReaderSecret(ctx context.Context, es externalSecretClient, r sreReaderSecret, obsNamespace, store, storeKey, forceSync string) (changed bool, before string, err error) {
	obj, err := es.Get(ctx, "external-secrets.io/v1", "ExternalSecret", obsNamespace, r.name)
	if err != nil {
		return false, "", fmt.Errorf("read ExternalSecret %s/%s: %w", obsNamespace, r.name, err)
	}
	p := sreParams{ObsNamespace: obsNamespace, PlatformSecretStore: store, StoreKey: storeKey, ForceSync: forceSync}
	if obj == nil || readsReaderSecret(obj, r.secretKey, store, storeKey, p.Property(r.path)) {
		return false, "", nil
	}
	if err := applyTemplate(ctx, es, r.tmplName, obsNamespace, r.tmpl, p); err != nil {
		return false, "", fmt.Errorf("apply ExternalSecret %s/%s: %w", obsNamespace, r.name, err)
	}
	return true, syncedResourceVersion(obj), nil
}

// readsReaderSecret reports whether an ExternalSecret already fills secretKey
// from property of the storeKey entry through store.
func readsReaderSecret(obj *unstructured.Unstructured, secretKey, store, storeKey, property string) bool {
	if name, _, _ := unstructured.NestedString(obj.Object, "spec", "secretStoreRef", "name"); name != store {
		return false
	}
	if kind, _, _ := unstructured.NestedString(obj.Object, "spec", "secretStoreRef", "kind"); kind != "ClusterSecretStore" {
		return false
	}
	data, _, _ := unstructured.NestedSlice(obj.Object, "spec", "data")
	for _, d := range data {
		m, ok := d.(map[string]any)
		if !ok || m["secretKey"] != secretKey {
			continue
		}
		ref, _ := m["remoteRef"].(map[string]any)
		return ref["key"] == storeKey && ref["property"] == property
	}
	return false
}

// syncReaderSecret points the default observability plane's ExternalSecret of
// r at the secret aectl just registered, then waits for ESO to rewrite the
// Secret and restarts the Deployment that reads it at start. Nothing here
// fails the caller: the Thunder clients are already registered, and a plane
// that could not be repointed is reported with what to run.
func syncReaderSecret(ctx context.Context, k8sClient *kubernetes.Clientset, r sreReaderSecret) {
	applier, err := k8s.NewApplier(kubeconfig)
	if err != nil {
		ui.Warn(fmt.Sprintf("%s not checked: %v", r.name, err))
		return
	}
	store, err := platformSecretStore(ctx, applier)
	if err != nil {
		ui.Warn(fmt.Sprintf("%s not checked: %v", r.name, err))
		return
	}
	storeKey := platformSecretsStoreKey()
	source := storeKey + " " + platformsecrets.Key(r.path)
	changed, before, err := pointAtReaderSecret(ctx, applier, r, defaultObsNamespace, store, storeKey, strconv.FormatInt(time.Now().Unix(), 10))
	switch {
	case err != nil:
		ui.Warn(fmt.Sprintf("%s not repointed: %v (re-run `aectl platform sync-clients`)", r.name, err))
		return
	case !changed:
		ui.Detail(fmt.Sprintf("%s/%s absent or already on %s; nothing to do", defaultObsNamespace, r.name, source))
		return
	}
	if err := waitForExternalSecretRefresh(ctx, applier, defaultObsNamespace, r.name, before, observerSecretRefreshCap); err != nil {
		ui.Warn(fmt.Sprintf("%s repointed but not yet synced: %v (restart its Deployment in %s once it is)", r.name, err, defaultObsNamespace))
		return
	}
	deployment, err := r.deployment(ctx, k8sClient, defaultObsNamespace)
	if err != nil {
		ui.Warn(fmt.Sprintf("%s repointed; restart the Deployment that reads it: %v", r.name, err))
		return
	}
	if err := rolloutRestart(ctx, k8sClient, defaultObsNamespace, deployment); err != nil {
		ui.Warn(fmt.Sprintf("%s repointed; restart deploy/%s in %s to load it: %v", r.name, deployment, defaultObsNamespace, err))
		return
	}
	ui.Success(fmt.Sprintf("%s pointed at %s (deploy/%s restarted)", r.name, source, deployment))
}

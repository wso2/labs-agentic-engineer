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

package controller

import (
	"context"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/wso2/aep/idp-app-operator/api/v1alpha1"
)

const (
	importedIssuer = "https://api.asgardeo.io/t/acme-dev/oauth2/token"
	importedJWKS   = "https://api.asgardeo.io/t/acme-dev/oauth2/jwks"
)

// importedBindingFor builds the record aectl writes for an IdP whose admin
// creates the clients: a ConfigMap only, with no admin URL and no Secret.
func importedBindingFor(org, env, issuer, jwks string) client.Object {
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: testPodNS,
			Name:      "idp-binding-" + org + "-" + env,
			Labels: map[string]string{
				labelBindingKind: bindingKind,
				labelBindingOrg:  org,
				labelBindingEnv:  env,
			},
		},
		Data: map[string]string{
			keyIssuer:  issuer,
			keyJWKSURL: jwks,
			keyObjects: ObjectsImported,
		},
	}
}

// newImportedReconciler wires an operator whose setting is imported. The admin
// factory is there to prove nothing calls it.
func newImportedReconciler(t *testing.T, objs ...client.Object) (*Reconciler, client.Client, *adminFactory) {
	t.Helper()
	r, cl, f := newReconcilerWithFactory(t, &adminFactory{}, objs...)
	r.Objects = ObjectsImported
	return r, cl, f
}

func getApp(t *testing.T, cl client.Client, app *v1alpha1.IDPApplication) v1alpha1.IDPApplication {
	t.Helper()
	var got v1alpha1.IDPApplication
	if err := cl.Get(context.Background(), reqFor(app).NamespacedName, &got); err != nil {
		t.Fatalf("get CR: %v", err)
	}
	return got
}

// An imported app with no client id waits, calls nothing, and leaves the
// fields the outputs read unset, so no output resolves to an empty value.
func TestImported_WithoutAClientIDTheAppWaits(t *testing.T) {
	app := newApp("ns", "web", v1alpha1.IDPApplicationSpec{Scopes: "openid", RedirectURIs: "https://web.example.com/callback"})
	r, cl, f := newImportedReconciler(t, importedBindingFor(testOrg, testEnv, importedIssuer, importedJWKS), app)

	res, err := r.Reconcile(context.Background(), reqFor(app))
	if err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if res.RequeueAfter != 0 {
		t.Errorf("RequeueAfter = %v, want none: setting spec.clientId re-queues the CR", res.RequeueAfter)
	}
	if len(f.configs) != 0 {
		t.Errorf("an admin client was built for an imported IdP: %#v", f.configs)
	}
	got := getApp(t, cl, app)
	if got.Status.Ready {
		t.Error("Status.Ready = true, want false while the client id is missing")
	}
	if got.Status.Message != waitingForClientID {
		t.Errorf("Status.Message = %q, want %q", got.Status.Message, waitingForClientID)
	}
	if got.Status.ClientID != "" || got.Status.Issuer != "" || got.Status.JWKSURL != "" {
		t.Errorf("status carries outputs while waiting: clientId=%q issuer=%q jwksUrl=%q",
			got.Status.ClientID, got.Status.Issuer, got.Status.JWKSURL)
	}
	if got.Status.ObservedGeneration != got.Generation {
		t.Errorf("Status.ObservedGeneration = %d, want %d", got.Status.ObservedGeneration, got.Generation)
	}
}

// With the admin's client id on the spec, the app is ready with that id and
// the record's issuer and JWKS address, and nothing is called on the IdP.
func TestImported_TheAdminsClientIDMakesTheAppReady(t *testing.T) {
	app := newApp("ns", "web", v1alpha1.IDPApplicationSpec{Scopes: "openid", ClientID: "AbC123xyz"})
	r, cl, f := newImportedReconciler(t, importedBindingFor(testOrg, testEnv, importedIssuer, importedJWKS), app)

	if _, err := r.Reconcile(context.Background(), reqFor(app)); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if len(f.configs) != 0 {
		t.Errorf("an admin client was built for an imported IdP: %#v", f.configs)
	}
	got := getApp(t, cl, app)
	if !got.Status.Ready || got.Status.ClientID != "AbC123xyz" {
		t.Errorf("Status = ready %v, clientId %q; want ready with the admin's id", got.Status.Ready, got.Status.ClientID)
	}
	if got.Status.Issuer != importedIssuer || got.Status.JWKSURL != importedJWKS {
		t.Errorf("Status issuer/jwksUrl = %q / %q, want the record's %q / %q",
			got.Status.Issuer, got.Status.JWKSURL, importedIssuer, importedJWKS)
	}
	if got.Status.AdminURL != "" {
		t.Errorf("Status.AdminURL = %q, want empty: AE administers nothing here", got.Status.AdminURL)
	}
	var cm corev1.ConfigMap
	if err := cl.Get(context.Background(), types.NamespacedName{Namespace: "ns", Name: "web-oauth"}, &cm); err != nil {
		t.Fatalf("get oauth ConfigMap: %v", err)
	}
	if cm.Data["client_id"] != "AbC123xyz" || cm.Data["jwks_url"] != importedJWKS {
		t.Errorf("oauth ConfigMap = %#v", cm.Data)
	}
}

// An app registered on a ThunderID before the install's setting became
// imported keeps that record when it becomes ready, so its delete can still
// report the client left behind there.
func TestImported_ReadyKeepsAnEarlierThunderIDRecord(t *testing.T) {
	app := newApp("ns", "web", v1alpha1.IDPApplicationSpec{Scopes: "openid", ClientID: "AbC123xyz"})
	app.Status.AdminURL = testAdminURL
	r, cl, _ := newImportedReconciler(t, importedBindingFor(testOrg, testEnv, importedIssuer, importedJWKS), app)

	if _, err := r.Reconcile(context.Background(), reqFor(app)); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	got := getApp(t, cl, app)
	if !got.Status.Ready {
		t.Fatal("Status.Ready = false, want true")
	}
	if got.Status.AdminURL != testAdminURL {
		t.Errorf("Status.AdminURL = %q, want the earlier %q kept", got.Status.AdminURL, testAdminURL)
	}
}

// A client id taken away again returns the app to waiting and clears the
// outputs, rather than leaving the old id published.
func TestImported_AClearedClientIDWaitsAgain(t *testing.T) {
	app := newApp("ns", "web", v1alpha1.IDPApplicationSpec{Scopes: "openid", ClientID: "AbC123xyz"})
	r, cl, _ := newImportedReconciler(t, importedBindingFor(testOrg, testEnv, importedIssuer, importedJWKS), app)
	if _, err := r.Reconcile(context.Background(), reqFor(app)); err != nil {
		t.Fatalf("first Reconcile: %v", err)
	}

	cleared := getApp(t, cl, app)
	cleared.Spec.ClientID = ""
	if err := cl.Update(context.Background(), &cleared); err != nil {
		t.Fatalf("clear spec.clientId: %v", err)
	}
	if _, err := r.Reconcile(context.Background(), reqFor(app)); err != nil {
		t.Fatalf("second Reconcile: %v", err)
	}
	got := getApp(t, cl, app)
	if got.Status.Ready || got.Status.ClientID != "" {
		t.Errorf("Status = ready %v, clientId %q; want waiting with no id", got.Status.Ready, got.Status.ClientID)
	}
	var cm corev1.ConfigMap
	err := cl.Get(context.Background(), types.NamespacedName{Namespace: "ns", Name: "web" + oauthConfigMapSuffix}, &cm)
	if !apierrors.IsNotFound(err) {
		t.Errorf("the ConfigMap of the cleared client is still published (get err = %v): %v", err, cm.Data)
	}
}

// Deleting an imported app releases it without a call: its client is the
// IdP admin's, and there is no credential to delete with.
func TestImported_DeletionReleasesTheCRWithoutACall(t *testing.T) {
	now := metav1.Now()
	app := newApp("ns", "web", v1alpha1.IDPApplicationSpec{ClientID: "AbC123xyz"})
	app.DeletionTimestamp = &now
	app.Finalizers = []string{idpAppFinalizer}
	r, cl, f := newImportedReconciler(t, importedBindingFor(testOrg, testEnv, importedIssuer, importedJWKS), app)

	if _, err := r.Reconcile(context.Background(), reqFor(app)); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if len(f.configs) != 0 {
		t.Errorf("an admin client was built to delete an imported app: %#v", f.configs)
	}
	var got v1alpha1.IDPApplication
	err := cl.Get(context.Background(), reqFor(app).NamespacedName, &got)
	if err == nil && containsFinalizer(got.Finalizers, idpAppFinalizer) {
		t.Errorf("finalizer still present: %#v", got.Finalizers)
	} else if err != nil && !apierrors.IsNotFound(err) {
		t.Fatalf("get CR: %v", err)
	}
}

// A record written for the other mode is refused, naming both values.
func TestResolveTarget_RefusesARecordWrittenForTheOtherMode(t *testing.T) {
	cases := []struct {
		name    string
		objects string
		record  []client.Object
		want    string
	}{
		{"imported operator, ThunderID record", ObjectsImported,
			bindingFor(testOrg, testEnv, testIssuer, testAdminURL, "s"), `objects="thunder"`},
		{"thunder operator, imported record", ObjectsThunder,
			[]client.Object{importedBindingFor(testOrg, testEnv, importedIssuer, importedJWKS)}, `objects="imported"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, _, _ := newReconcilerWithFactory(t, &adminFactory{}, tc.record...)
			r.Objects = tc.objects
			_, err := r.resolveTarget(context.Background(), testOrg, testEnv)
			if err == nil {
				t.Fatal("resolveTarget accepted a record written for the other mode")
			}
			if !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), tc.objects) {
				t.Errorf("error = %q, want it to name %s and the setting %q", err, tc.want, tc.objects)
			}
		})
	}
}

// An imported record must carry the JWKS address: there is no ThunderID path
// to derive it from.
func TestResolveTarget_ImportedRecordNeedsAJWKSURL(t *testing.T) {
	r, _, _ := newImportedReconciler(t, importedBindingFor(testOrg, testEnv, importedIssuer, ""))
	_, err := r.resolveTarget(context.Background(), testOrg, testEnv)
	if err == nil || !strings.Contains(err.Error(), keyJWKSURL) {
		t.Errorf("error = %v, want one naming %q", err, keyJWKSURL)
	}
}

// A ThunderID record that carries a JWKS address is published as is; one that
// does not keeps ThunderID's own path.
func TestIDPTarget_JWKSURL(t *testing.T) {
	if got := (idpTarget{Issuer: testIssuer}).jwksURL(); got != testIssuer+"/oauth2/jwks" {
		t.Errorf("jwksURL() without a record value = %q", got)
	}
	if got := (idpTarget{Issuer: testIssuer, JWKSURL: importedJWKS}).jwksURL(); got != importedJWKS {
		t.Errorf("jwksURL() with a record value = %q, want %q", got, importedJWKS)
	}
}

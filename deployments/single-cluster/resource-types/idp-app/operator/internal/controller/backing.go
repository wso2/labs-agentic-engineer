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

	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/log"

	v1alpha1 "github.com/wso2/aep/idp-app-operator/api/v1alpha1"
)

// The values of the operator's objects setting (ENVIRONMENT_IDP_OBJECTS): who
// creates the objects on the environment's IdP. It is one setting for the
// whole install, the same one aep-api reads.
const (
	// ObjectsThunder: AE creates them on a ThunderID it administers, with the
	// admin credential the binding record names.
	ObjectsThunder = "thunder"
	// ObjectsImported: the IdP's admin creates them by hand, and AE holds no
	// credential for the IdP.
	ObjectsImported = "imported"
)

// waitingForClientID is the status message of an imported app whose sign-in
// client id has not been given yet.
const waitingForClientID = "waiting for the sign-in client id: the IdP's admin creates the client " +
	"and enters its id"

// backing is how an app gets its sign-in client on the IdP that serves it.
type backing interface {
	// ensure returns the app's client id. A non-empty waiting says why the
	// client is not there yet, which is not an error: the app stays not ready
	// until something changes.
	ensure(ctx context.Context, app *v1alpha1.IDPApplication, target idpTarget) (clientID, waiting string, err error)
	// syncOrigins lets the browser origins of every app in (org, env) call the
	// IdP, where the operator owns that setting.
	syncOrigins(ctx context.Context, target idpTarget, org, env string) error
	// remove takes a CR under deletion that still holds the finalizer, removes
	// what the operator created for it, and releases it.
	remove(ctx context.Context, app *v1alpha1.IDPApplication) (ctrl.Result, error)
}

// backing returns the backing for the operator's objects setting.
func (r *Reconciler) backing() backing {
	if r.objects() == ObjectsImported {
		return importedBacking{r: r}
	}
	return thunderBacking{r: r}
}

// objects is the operator's setting, with the empty value read as thunder.
func (r *Reconciler) objects() string {
	if r.Objects == "" {
		return ObjectsThunder
	}
	return r.Objects
}

// thunderBacking registers the app's client on a ThunderID AE administers.
type thunderBacking struct{ r *Reconciler }

func (b thunderBacking) ensure(ctx context.Context, app *v1alpha1.IDPApplication, target idpTarget) (string, string, error) {
	desired, err := b.r.buildDesiredApp(ctx, app)
	if err != nil {
		return "", "", err
	}
	clientID, err := b.r.clientFor(target).EnsureApplication(ctx, desired)
	return clientID, "", err
}

func (b thunderBacking) syncOrigins(ctx context.Context, target idpTarget, org, env string) error {
	return b.r.syncBrowserOrigins(ctx, target, org, env)
}

func (b thunderBacking) remove(ctx context.Context, app *v1alpha1.IDPApplication) (ctrl.Result, error) {
	return b.r.removeFromThunder(ctx, app)
}

// importedBacking takes the client the IdP's admin created: its id is the
// app's spec.clientId. It calls nothing on the IdP. The redirect addresses
// and browser origins are the admin's to set on the client.
type importedBacking struct{ r *Reconciler }

func (importedBacking) ensure(_ context.Context, app *v1alpha1.IDPApplication, _ idpTarget) (string, string, error) {
	if app.Spec.ClientID == "" {
		return "", waitingForClientID, nil
	}
	return app.Spec.ClientID, "", nil
}

func (importedBacking) syncOrigins(context.Context, idpTarget, string, string) error { return nil }

// remove releases the CR: its client is the IdP admin's, and there is no
// credential to delete with. An app registered on a ThunderID before the
// install's setting became imported is reported, since its client stays there.
func (b importedBacking) remove(ctx context.Context, app *v1alpha1.IDPApplication) (ctrl.Result, error) {
	if app.Status.AdminURL != "" {
		log.FromContext(ctx).Error(nil, "deleting an IDPApplication registered on a ThunderID before the install's "+
			"objects setting became imported — the application is left behind on that instance",
			"thunderApp", clientIDForApp(app), "registeredOn", app.Status.AdminURL)
	}
	return b.r.dropFinalizer(ctx, app)
}

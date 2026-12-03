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

package projects

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/wso2/aep/aep-api/internal/clients/openchoreo"
	"github.com/wso2/aep/aep-api/internal/clients/openchoreo/mocks"
	"github.com/wso2/aep/aep-api/internal/gen"
	"github.com/wso2/aep/aep-api/internal/spec"
)

// UNIT tier for the deploy-verdict sign-in wait: DeploymentState is not
// Ready for a web-app that declares a consumer-URL CRT until the
// IDPApplication CR carries the SPA callback. Seam is
// DeploymentService.DeploymentState; OC status, origin, patch, catalog, and
// IDPApplication CR are fakes. Design parse is the real ArtifactStore.

const (
	idpAppWaitOrg     = "acme"
	idpAppWaitProject = "proj"
	idpAppWaitWeb     = "web"
	idpAppWaitAPI     = "api"
	idpAppWaitDep     = "idp"
	// Origin fixture with a trailing slash — the wait must trim before joining /callback.
	idpAppWaitOrigin   = "http://web.local/"
	idpAppWaitCallback = "http://web.local/callback"
	idpAppWaitPending  = "https://pending.invalid/callback"
	// Known-good OC names: ExternalResourceName("proj","idp") /
	// ExternalResourceBindingName("proj","idp","default").
	// idpAppWaitCRName is the Resource name on openchoreo.dev/resource, not
	// the rendered object name r-<resource>-default-<hash8>.
	idpAppWaitCRName      = "proj-idp"
	idpAppWaitBindingName = "proj-idp-default"
)

// fakeIDPAppReader is a hand double of IDPApplicationReader.
type fakeIDPAppReader struct {
	view     *IDPApplicationView
	err      error
	resource string
	env      string
	gets     int
}

func (f *fakeIDPAppReader) FindByResource(_ context.Context, resourceName, environment string) (*IDPApplicationView, error) {
	f.gets++
	f.resource = resourceName
	f.env = environment
	return f.view, f.err
}

// fakeMarkerCatalog is a hand double of resourceMarkerCatalog. idp-app
// carries EnvConfig; postgres-cnpg does not — the wait keys on the marker,
// never the type name.
type fakeMarkerCatalog struct {
	byName map[string]ConsumerURLMarker
	err    error
}

func (f *fakeMarkerCatalog) MarkersByName(context.Context) (map[string]ConsumerURLMarker, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.byName, nil
}

func idpAppWaitCatalog() *fakeMarkerCatalog {
	return &fakeMarkerCatalog{byName: map[string]ConsumerURLMarker{
		"idp-app":       {EnvConfig: "redirectUris", Path: "/callback"},
		"postgres-cnpg": {},
	}}
}

func webAppWithPlatformResource(name, depName, resourceType string) string {
	return "{\n  \"name\": \"" + name + "\",\n  \"type\": \"web-application\",\n  \"description\": \"SPA.\",\n  \"" + "depend" + "encies\": [\n    {\"kind\": \"platform-resource\", \"name\": \"" + depName + "\", \"resourceType\": \"" + resourceType + "\"}\n  ]\n}\n"
}

func serviceWithPlatformResource(name, depName, resourceType string) string {
	return "{\n  \"name\": \"" + name + "\",\n  \"type\": \"service\",\n  \"description\": \"API.\",\n  \"" + "depend" + "encies\": [\n    {\"kind\": \"platform-resource\", \"name\": \"" + depName + "\", \"resourceType\": \"" + resourceType + "\"}\n  ]\n}\n"
}

func ocReadySummary() *openchoreo.ReleaseBindingSummary {
	return &openchoreo.ReleaseBindingSummary{ReadyStatus: "True"}
}

type idpAppWaitOpts struct {
	component  string
	designBody string
	origin     string
	summary    *openchoreo.ReleaseBindingSummary
	cr         *IDPApplicationView
	patchErr   error
	idpAppErr  error
}

type idpAppWaitHarness struct {
	svc     *DeploymentService
	oc      *mocks.ComponentClientMock
	rc      *mocks.ResourceClientMock
	idpApps *fakeIDPAppReader
}

func newIDPAppWaitHarness(t *testing.T, opts idpAppWaitOpts) *idpAppWaitHarness {
	t.Helper()
	if opts.component == "" {
		opts.component = idpAppWaitWeb
	}
	if opts.summary == nil {
		opts.summary = ocReadySummary()
	}
	oc := &mocks.ComponentClientMock{
		GetReleaseBindingStatusFunc: func(context.Context, string, string, string, string) (*openchoreo.ReleaseBindingSummary, error) {
			return opts.summary, nil
		},
		ListDeploymentsFunc: func(_ context.Context, _, _, componentName string) (*gen.DeploymentList, error) {
			if opts.origin != "" && componentName == opts.component {
				return &gen.DeploymentList{Items: []gen.Deployment{{EndpointURL: opts.origin}}}, nil
			}
			return &gen.DeploymentList{}, nil
		},
	}
	rc := &mocks.ResourceClientMock{
		PatchBindingEnvironmentConfigsFunc: func(context.Context, string, string, map[string]string) error {
			return opts.patchErr
		},
	}
	idpApps := &fakeIDPAppReader{view: opts.cr, err: opts.idpAppErr}
	svc := newTestDeploymentService(oc, traitStoreWith(map[string]string{
		spec.DesignRootFile:                             traitRootMd(),
		"components/" + opts.component + "/design.json": opts.designBody,
	}))
	svc.SetResourceCatalog(idpAppWaitCatalog())
	svc.SetResourceClient(rc)
	svc.SetIDPApplicationReader(idpApps)
	return &idpAppWaitHarness{svc: svc, oc: oc, rc: rc, idpApps: idpApps}
}

func (h *idpAppWaitHarness) state(t *testing.T, component string) (ready, failed bool) {
	t.Helper()
	got, err := h.svc.DeploymentState(context.Background(), idpAppWaitOrg, idpAppWaitProject, []string{component})
	if err != nil {
		t.Fatalf("DeploymentState: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("want 1 component, got %d", len(got))
	}
	return got[0].Ready, got[0].Failed
}

func assertRedirectPatch(t *testing.T, rc *mocks.ResourceClientMock, wantCallback string, wantN int) {
	t.Helper()
	calls := rc.PatchBindingEnvironmentConfigsCalls()
	if len(calls) != wantN {
		t.Fatalf("want %d PatchBindingEnvironmentConfigs call(s), got %d", wantN, len(calls))
	}
	last := calls[wantN-1]
	if last.OrgID != idpAppWaitOrg {
		t.Errorf("patch org = %q, want %q", last.OrgID, idpAppWaitOrg)
	}
	if last.BindingName != idpAppWaitBindingName {
		t.Errorf("patch binding = %q, want %q", last.BindingName, idpAppWaitBindingName)
	}
	if got := last.Configs["redirectUris"]; got != wantCallback {
		t.Errorf("patch redirectUris = %q, want %q", got, wantCallback)
	}
	if len(last.Configs) != 1 {
		t.Errorf("patch configs = %+v, want only redirectUris", last.Configs)
	}
}

// patchedCallbacks returns the callback set the LAST registration wrote, split
// back out of the comma-joined field.
func patchedCallbacks(t *testing.T, h *idpAppWaitHarness) []string {
	t.Helper()
	calls := h.rc.PatchBindingEnvironmentConfigsCalls()
	if len(calls) == 0 {
		return nil
	}
	raw := calls[len(calls)-1].Configs["redirectUris"]
	if raw == "" {
		return nil
	}
	return strings.Split(raw, ",")
}

// assertVerdictDidNotConsultIDPApp is the narrower claim for a component whose
// OpenChoreo verdict already decided the answer: the WAIT never reads the CR.
//
// It does not claim the callback registration was skipped, and that is the
// point. Registration is PROJECT-scoped — it writes the whole set of web-app
// callbacks onto a shared dependency — so it cannot be gated on one component's
// verdict. A failed release in particular must not de-register anything: the
// previous release is usually still serving at the same URL, and dropping its
// callback would sign users out of an app that works.
func assertVerdictDidNotConsultIDPApp(t *testing.T, h *idpAppWaitHarness) {
	t.Helper()
	if h.idpApps.gets != 0 {
		t.Errorf("IDPApplication GET called %d time(s); the verdict must not consult the CR", h.idpApps.gets)
	}
}

// assertNoIDPAppConsult is the total claim: nothing about this dependency was
// read or written. Only a WITHDRAWING component earns it — it is leaving, so it
// is neither registered nor waited on.
func assertNoIDPAppConsult(t *testing.T, h *idpAppWaitHarness) {
	t.Helper()
	if n := len(h.rc.PatchBindingEnvironmentConfigsCalls()); n != 0 {
		t.Errorf("patch called %d time(s); wait must not consult the IDPApplication CR", n)
	}
	if h.idpApps.gets != 0 {
		t.Errorf("IDPApplication GET called %d time(s); wait must not consult the IDPApplication CR", h.idpApps.gets)
	}
	if n := len(h.oc.ListDeploymentsCalls()); n != 0 {
		t.Errorf("ListDeployments called %d time(s); wait must not resolve origin", n)
	}
}

func webAppIDPAppOpts(origin string, cr *IDPApplicationView) idpAppWaitOpts {
	return idpAppWaitOpts{
		component:  idpAppWaitWeb,
		designBody: webAppWithPlatformResource(idpAppWaitWeb, idpAppWaitDep, "idp-app"),
		origin:     origin,
		cr:         cr,
	}
}

func matchingIDPAppCR() *IDPApplicationView {
	return &IDPApplicationView{
		RedirectURIs:       idpAppWaitCallback,
		Ready:              true,
		Generation:         2,
		ObservedGeneration: 2,
	}
}

func placeholderIDPAppCR() *IDPApplicationView {
	return &IDPApplicationView{
		RedirectURIs:       idpAppWaitPending,
		Ready:              true,
		Generation:         1,
		ObservedGeneration: 1,
	}
}

// OpenChoreo Ready is not deployed while the IDPApplication CR still has the placeholder
// callback. The wait must patch origin+/callback and leave Ready false.
func TestDeploymentState_WebAppIDPAppPlaceholderIsNotReady(t *testing.T) {
	t.Parallel()
	h := newIDPAppWaitHarness(t, webAppIDPAppOpts(idpAppWaitOrigin, placeholderIDPAppCR()))

	ready, failed := h.state(t, idpAppWaitWeb)
	if ready {
		t.Fatal("Ready=true while IDPApplication CR still has the placeholder callback")
	}
	if failed {
		t.Fatal("placeholder mismatch must stay pending, not Failed")
	}
	assertRedirectPatch(t, h.rc, idpAppWaitCallback, 1)
	if h.idpApps.gets != 1 || h.idpApps.resource != idpAppWaitCRName || h.idpApps.env != testWriteTarget {
		t.Errorf("IDPApplication FindByResource = %d %s/%s, want 1 %s/%s", h.idpApps.gets, h.idpApps.resource, h.idpApps.env, idpAppWaitCRName, testWriteTarget)
	}
}

func TestDeploymentState_WebAppIDPAppCRNotReadyIsPending(t *testing.T) {
	t.Parallel()
	h := newIDPAppWaitHarness(t, webAppIDPAppOpts(idpAppWaitOrigin, &IDPApplicationView{
		RedirectURIs:       idpAppWaitCallback,
		Ready:              false,
		Generation:         2,
		ObservedGeneration: 2,
	}))
	ready, failed := h.state(t, idpAppWaitWeb)
	if ready || failed {
		t.Fatalf("ready/failed = %v/%v; CR Ready=false must stay pending", ready, failed)
	}
	assertRedirectPatch(t, h.rc, idpAppWaitCallback, 1)
}

func TestDeploymentState_WebAppIDPAppStaleObservedGenerationIsPending(t *testing.T) {
	t.Parallel()
	h := newIDPAppWaitHarness(t, webAppIDPAppOpts(idpAppWaitOrigin, &IDPApplicationView{
		RedirectURIs:       idpAppWaitCallback,
		Ready:              true,
		Generation:         3,
		ObservedGeneration: 2,
	}))
	ready, failed := h.state(t, idpAppWaitWeb)
	if ready || failed {
		t.Fatalf("ready/failed = %v/%v; stale observedGeneration must stay pending", ready, failed)
	}
	assertRedirectPatch(t, h.rc, idpAppWaitCallback, 1)
}

func TestDeploymentState_WebAppIDPAppMissingCRIsPending(t *testing.T) {
	t.Parallel()
	h := newIDPAppWaitHarness(t, webAppIDPAppOpts(idpAppWaitOrigin, nil))
	ready, failed := h.state(t, idpAppWaitWeb)
	if ready || failed {
		t.Fatalf("ready/failed = %v/%v; missing CR must stay pending", ready, failed)
	}
	assertRedirectPatch(t, h.rc, idpAppWaitCallback, 1)
}

func TestDeploymentState_WebAppIDPAppEmptyOriginIsPending(t *testing.T) {
	t.Parallel()
	h := newIDPAppWaitHarness(t, webAppIDPAppOpts("", matchingIDPAppCR()))
	ready, failed := h.state(t, idpAppWaitWeb)
	if ready || failed {
		t.Fatalf("ready/failed = %v/%v; empty origin must stay pending", ready, failed)
	}
	if n := len(h.rc.PatchBindingEnvironmentConfigsCalls()); n != 0 {
		t.Errorf("empty origin must not patch, got %d call(s)", n)
	}
	if h.idpApps.gets != 0 {
		t.Errorf("empty origin must not GET the CR, got %d", h.idpApps.gets)
	}
}

// Matching callback + CR ready at that generation is the wait's green.
func TestDeploymentState_WebAppIDPAppCallbackReady(t *testing.T) {
	t.Parallel()
	h := newIDPAppWaitHarness(t, webAppIDPAppOpts(idpAppWaitOrigin, matchingIDPAppCR()))
	ready, failed := h.state(t, idpAppWaitWeb)
	if !ready || failed {
		t.Fatalf("ready/failed = %v/%v; matching CR must be Ready", ready, failed)
	}
	assertRedirectPatch(t, h.rc, idpAppWaitCallback, 1)
}

// Rebuild with the same origin re-patches (idempotent at the client) and stays
// Ready when the CR already matches.
func TestDeploymentState_WebAppIDPAppRebuildSameOriginRepatchesAndStaysReady(t *testing.T) {
	t.Parallel()
	h := newIDPAppWaitHarness(t, webAppIDPAppOpts(idpAppWaitOrigin, matchingIDPAppCR()))
	for i := 0; i < 2; i++ {
		ready, failed := h.state(t, idpAppWaitWeb)
		if !ready || failed {
			t.Fatalf("pass %d: ready/failed = %v/%v; same-origin rebuild must stay Ready", i+1, ready, failed)
		}
	}
	assertRedirectPatch(t, h.rc, idpAppWaitCallback, 2)
}

// A new origin patches the new callback and stays pending until the CR matches it.
func TestDeploymentState_WebAppIDPAppNewOriginPendingUntilCRMatches(t *testing.T) {
	t.Parallel()
	const newOrigin = "http://web-v2.local/"
	const newCallback = "http://web-v2.local/callback"
	h := newIDPAppWaitHarness(t, webAppIDPAppOpts(newOrigin, matchingIDPAppCR())) // CR still has the old callback
	ready, failed := h.state(t, idpAppWaitWeb)
	if ready || failed {
		t.Fatalf("ready/failed = %v/%v; new origin must stay pending until CR matches", ready, failed)
	}
	assertRedirectPatch(t, h.rc, newCallback, 1)

	h.idpApps.view = &IDPApplicationView{
		RedirectURIs:       newCallback,
		Ready:              true,
		Generation:         4,
		ObservedGeneration: 4,
	}
	ready, failed = h.state(t, idpAppWaitWeb)
	if !ready || failed {
		t.Fatalf("after CR match: ready/failed = %v/%v; want Ready", ready, failed)
	}
	assertRedirectPatch(t, h.rc, newCallback, 2)
}

// Service/API components never enter the wait, even when they declare idp-app.
func TestDeploymentState_ServiceWithIDPAppSkipsWait(t *testing.T) {
	t.Parallel()
	h := newIDPAppWaitHarness(t, idpAppWaitOpts{
		component:  idpAppWaitAPI,
		designBody: serviceWithPlatformResource(idpAppWaitAPI, idpAppWaitDep, "idp-app"),
		origin:     idpAppWaitOrigin,
		cr:         placeholderIDPAppCR(),
	})
	ready, failed := h.state(t, idpAppWaitAPI)
	if !ready || failed {
		t.Fatalf("ready/failed = %v/%v; service OC-Ready must be Ready without sign-in wait", ready, failed)
	}
	assertNoIDPAppConsult(t, h)
}

// A web-app whose only platform-resource has no ConsumerURLEnvConfig skips the wait.
func TestDeploymentState_WebAppPostgresOnlySkipsWait(t *testing.T) {
	t.Parallel()
	h := newIDPAppWaitHarness(t, idpAppWaitOpts{
		component:  idpAppWaitWeb,
		designBody: webAppWithPlatformResource(idpAppWaitWeb, "orders-db", "postgres-cnpg"),
		origin:     idpAppWaitOrigin,
		cr:         placeholderIDPAppCR(),
	})
	ready, failed := h.state(t, idpAppWaitWeb)
	if !ready || failed {
		t.Fatalf("ready/failed = %v/%v; postgres-only web-app must be Ready without sign-in wait", ready, failed)
	}
	assertNoIDPAppConsult(t, h)
}

func TestDeploymentState_IDPAppPatchErrorSurfaces(t *testing.T) {
	t.Parallel()
	h := newIDPAppWaitHarness(t, idpAppWaitOpts{
		component:  idpAppWaitWeb,
		designBody: webAppWithPlatformResource(idpAppWaitWeb, idpAppWaitDep, "idp-app"),
		origin:     idpAppWaitOrigin,
		cr:         matchingIDPAppCR(),
		patchErr:   errors.New("patch boom"),
	})
	_, err := h.svc.DeploymentState(context.Background(), idpAppWaitOrg, idpAppWaitProject, []string{idpAppWaitWeb})
	if err == nil {
		t.Fatal("want patch error from DeploymentState, got nil")
	}
	if h.idpApps.gets != 0 {
		t.Errorf("GET after a patch error: %d call(s)", h.idpApps.gets)
	}
}

func TestDeploymentState_IDPAppGetErrorSurfaces(t *testing.T) {
	t.Parallel()
	h := newIDPAppWaitHarness(t, idpAppWaitOpts{
		component:  idpAppWaitWeb,
		designBody: webAppWithPlatformResource(idpAppWaitWeb, idpAppWaitDep, "idp-app"),
		origin:     idpAppWaitOrigin,
		idpAppErr:  errors.New("get boom"),
	})
	_, err := h.svc.DeploymentState(context.Background(), idpAppWaitOrg, idpAppWaitProject, []string{idpAppWaitWeb})
	if err == nil {
		t.Fatal("want CR GET error from DeploymentState, got nil")
	}
	assertRedirectPatch(t, h.rc, idpAppWaitCallback, 1)
}

// Split-plane: the CRD is not on this kube API. The wait still patches the
// callback onto the binding, then lets OpenChoreo Ready stand.
func TestDeploymentState_IDPAppAPIMissingIsReady(t *testing.T) {
	t.Parallel()
	h := newIDPAppWaitHarness(t, idpAppWaitOpts{
		component:  idpAppWaitWeb,
		designBody: webAppWithPlatformResource(idpAppWaitWeb, idpAppWaitDep, "idp-app"),
		origin:     idpAppWaitOrigin,
		idpAppErr:  ErrIDPApplicationAPIMissing,
	})
	ready, failed := h.state(t, idpAppWaitWeb)
	if !ready || failed {
		t.Fatalf("ready/failed = %v/%v; missing IDPApplication API must not block OC Ready", ready, failed)
	}
	assertRedirectPatch(t, h.rc, idpAppWaitCallback, 1)
}

// OpenChoreo advertises https://host:443/; the CR / browser omit the default port.
func TestDeploymentState_WebAppIDPAppDefaultPortCallbackMatches(t *testing.T) {
	t.Parallel()
	const origin = "https://web.example.com:443/"
	const callback = "https://web.example.com:443/callback"
	h := newIDPAppWaitHarness(t, webAppIDPAppOpts(origin, &IDPApplicationView{
		RedirectURIs:       "https://web.example.com/callback",
		Ready:              true,
		Generation:         2,
		ObservedGeneration: 2,
	}))
	ready, failed := h.state(t, idpAppWaitWeb)
	if !ready || failed {
		t.Fatalf("ready/failed = %v/%v; :443 callback must match portless CR", ready, failed)
	}
	assertRedirectPatch(t, h.rc, callback, 1)
}

func TestDeploymentState_FailedOCDoesNotConsultIDPApp(t *testing.T) {
	t.Parallel()
	h := newIDPAppWaitHarness(t, idpAppWaitOpts{
		component:  idpAppWaitWeb,
		designBody: webAppWithPlatformResource(idpAppWaitWeb, idpAppWaitDep, "idp-app"),
		origin:     idpAppWaitOrigin,
		summary:    &openchoreo.ReleaseBindingSummary{ReadyStatus: "False", ReadyReason: "RenderingFailed"},
		cr:         matchingIDPAppCR(),
	})
	ready, failed := h.state(t, idpAppWaitWeb)
	if ready || !failed {
		t.Fatalf("ready/failed = %v/%v; OC Failed must stay Failed", ready, failed)
	}
	assertVerdictDidNotConsultIDPApp(t, h)
	// The project-scoped registration still runs, and still carries this app's
	// callback: a release that failed to render has not taken the previous one
	// off the air.
	if got := patchedCallbacks(t, h); len(got) != 1 || got[0] != idpAppWaitCallback {
		t.Fatalf("registered callbacks = %v; a failed release must not de-register the live one", got)
	}
}

func TestDeploymentState_UndeployDoesNotConsultIDPApp(t *testing.T) {
	t.Parallel()
	h := newIDPAppWaitHarness(t, idpAppWaitOpts{
		component:  idpAppWaitWeb,
		designBody: webAppWithPlatformResource(idpAppWaitWeb, idpAppWaitDep, "idp-app"),
		origin:     idpAppWaitOrigin,
		summary:    &openchoreo.ReleaseBindingSummary{Undeploy: true},
		cr:         placeholderIDPAppCR(),
	})
	ready, failed := h.state(t, idpAppWaitWeb)
	if !ready || failed {
		t.Fatalf("ready/failed = %v/%v; Undeploy must stay that verdict", ready, failed)
	}
	assertNoIDPAppConsult(t, h)
}

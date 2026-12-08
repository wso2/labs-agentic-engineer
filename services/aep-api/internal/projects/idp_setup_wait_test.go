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

// The deploy pass under an environment IdP its admin runs (Sign-in setup,
// #1007), through DeploymentService.DeploymentState.

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/wso2/aep/aep-api/internal/gen"

	"github.com/wso2/aep/aep-api/internal/platform/idpobjects"
)

type fakeAddressBook struct {
	clientIDs map[string]string
	confirmed *idpobjects.Addresses
	recorded  []idpobjects.Addresses
}

func (f *fakeAddressBook) ClientIDs(context.Context, string, string, string) (map[string]string, error) {
	return f.clientIDs, nil
}

func (f *fakeAddressBook) RecordAddresses(_ context.Context, _, _, _ string, a idpobjects.Addresses) (*idpobjects.Addresses, error) {
	f.recorded = append(f.recorded, a)
	return f.confirmed, nil
}

const tryItCB = "https://tryit.example.com/callback"

func confirmedFor(apps ...idpobjects.WebApp) *idpobjects.Addresses {
	return &idpobjects.Addresses{WebApps: apps, TryItCallback: tryItCB}
}

var (
	adminApp = idpobjects.WebApp{Component: sharedAdmin, Dependency: idpAppWaitDep, Callback: sharedAdminCB, SignOut: "http://admin.local"}
	guestApp = idpobjects.WebApp{Component: sharedGuest, Dependency: idpAppWaitDep, Callback: sharedGuestCB, SignOut: "http://guest.local"}
)

func importedHarness(t *testing.T, book *fakeAddressBook, cr *IDPApplicationView) *sharedDepHarness {
	t.Helper()
	h := newSharedDepHarness(t, twoWebAppsOneDep(), bothOrigins(), cr)
	h.svc.SetTryItCallbackURL("https://tryit.example.com/callback")
	h.svc.SetIdpAddressBook(book)
	return h
}

func TestDeploymentState_ImportedWebAppsWaitForTheirAddressesToBeConfirmed(t *testing.T) {
	t.Parallel()
	book := &fakeAddressBook{clientIDs: map[string]string{idpAppWaitDep: "8f2c1a0e"}}
	h := importedHarness(t, book, crWith(sharedBothCB+",https://tryit.example.com/callback"))

	states := h.state(t, sharedAdmin, sharedGuest)

	for _, name := range []string{sharedAdmin, sharedGuest} {
		if st := states[name]; st.Ready || !st.AwaitingIdpAddresses || !strings.Contains(st.Reason, "Sign-in setup") {
			t.Errorf("%s = %+v, want held only for its addresses", name, st)
		}
	}
	if len(book.recorded) != 1 || len(book.recorded[0].WebApps) != 2 {
		t.Fatalf("recorded = %+v, want both web apps' addresses", book.recorded)
	}
	admin := book.recorded[0].WebApps[0]
	if admin.Component != sharedAdmin || admin.Callback != sharedAdminCB || admin.SignOut != "http://admin.local" {
		t.Errorf("admin's addresses = %+v, want its callback and bare origin", admin)
	}
	if book.recorded[0].TryItCallback != "https://tryit.example.com/callback" {
		t.Errorf("Try it callback = %q", book.recorded[0].TryItCallback)
	}
	calls := h.rc.PatchBindingEnvironmentConfigsCalls()
	if len(calls) != 1 || calls[0].Configs["clientId"] != "8f2c1a0e" {
		t.Fatalf("patch = %+v, want the entered client id set beside the callbacks", calls)
	}
}

func TestDeploymentState_ImportedConfirmedAddressesAreReady(t *testing.T) {
	t.Parallel()
	book := &fakeAddressBook{clientIDs: map[string]string{idpAppWaitDep: "8f2c1a0e"}, confirmed: confirmedFor(adminApp, guestApp)}
	h := importedHarness(t, book, crWith(sharedBothCB+",https://tryit.example.com/callback"))

	for name, st := range h.state(t, sharedAdmin, sharedGuest) {
		if !st.Ready || st.AwaitingIdpAddresses {
			t.Errorf("%s = %+v, want ready once the addresses are confirmed", name, st)
		}
	}
}

func TestDeploymentState_ImportedWithNoClientIDSaysWhereToEnterIt(t *testing.T) {
	t.Parallel()
	book := &fakeAddressBook{}
	h := importedHarness(t, book, &IDPApplicationView{Ready: false})

	st := h.state(t, sharedAdmin)[sharedAdmin]
	if st.Ready || st.AwaitingIdpAddresses || !strings.Contains(st.Reason, "entered on Sign-in setup") {
		t.Fatalf("state = %+v, want held for the client id, with where it is entered", st)
	}
}

func TestDeploymentState_ImportedConfirmsEachWebAppOnItsOwn(t *testing.T) {
	t.Parallel()
	// admin was confirmed before; guest is new and has no address yet.
	book := &fakeAddressBook{clientIDs: map[string]string{idpAppWaitDep: "8f2c1a0e"}, confirmed: confirmedFor(adminApp)}
	h := newSharedDepHarness(t, twoWebAppsOneDep(), map[string]string{sharedAdmin: sharedAdminOrigin}, crWith(sharedAdminCB+","+tryItCB))
	h.svc.SetTryItCallbackURL(tryItCB)
	h.svc.SetIdpAddressBook(book)

	states := h.state(t, sharedAdmin, sharedGuest)
	if st := states[sharedAdmin]; !st.Ready || st.AwaitingIdpAddresses {
		t.Errorf("admin = %+v, want ready: its addresses were confirmed, whatever guest's are", st)
	}
	if st := states[sharedGuest]; st.Ready || st.AwaitingIdpAddresses {
		t.Errorf("guest = %+v, want pending for its URL, not yet for its addresses", st)
	}
	if len(book.recorded) != 1 || len(book.recorded[0].WebApps) != 1 || book.recorded[0].WebApps[0] != adminApp {
		t.Fatalf("recorded = %+v, want the web app that has an address", book.recorded)
	}
}

func TestDeploymentState_ImportedFailsTheReadWhenAWebAppsURLCannotBeRead(t *testing.T) {
	t.Parallel()
	book := &fakeAddressBook{clientIDs: map[string]string{idpAppWaitDep: "8f2c1a0e"}}
	h := importedHarness(t, book, crWith(sharedBothCB))
	h.oc.ListDeploymentsFunc = func(context.Context, string, string, string) (*gen.DeploymentList, error) {
		return nil, errors.New("openchoreo unavailable")
	}
	if _, err := h.svc.DeploymentState(context.Background(), idpAppWaitOrg, idpAppWaitProject, []string{sharedAdmin}); err == nil {
		t.Fatal("a URL that could not be read was taken for a web app with no address")
	}
	if len(book.recorded) != 0 {
		t.Fatalf("recorded = %+v, want nothing from a failed read", book.recorded)
	}
}

func TestDeploymentState_ImportedWithNoSignInWebAppRecordsAnEmptyList(t *testing.T) {
	t.Parallel()
	book := &fakeAddressBook{}
	h := newSharedDepHarness(t, map[string]string{sharedAdmin: plainWebApp(sharedAdmin)}, bothOrigins(), nil)
	h.svc.SetIdpAddressBook(book)

	h.state(t, sharedAdmin)
	if len(book.recorded) != 1 || len(book.recorded[0].WebApps) != 0 {
		t.Fatalf("recorded = %+v, want one empty list, so a withdrawn web app leaves the card", book.recorded)
	}
}

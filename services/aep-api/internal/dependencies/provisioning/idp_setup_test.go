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

package provisioning

// Provisioning under an environment IdP its admin runs (Sign-in setup, #1007).

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/wso2/aep/aep-api/internal/clients/openchoreo"
	"github.com/wso2/aep/aep-api/internal/contracts/taskmeta"
	"github.com/wso2/aep/aep-api/internal/platform/idpobjects"
	"github.com/wso2/aep/aep-api/internal/platform/ocname"
	"github.com/wso2/aep/aep-api/internal/sourcecontrol"
	"github.com/wso2/aep/aep-api/internal/spec"
)

type fakeIdpSetups struct {
	state    IdpObjectsState
	recorded []idpobjects.List
}

func (f *fakeIdpSetups) RecordObjects(_ context.Context, _, _, _, version string, list idpobjects.List) error {
	f.recorded = append(f.recorded, list)
	f.state.Version = version
	f.state.List = list
	return nil
}

func (f *fakeIdpSetups) ObjectsState(context.Context, string, string, string) (IdpObjectsState, error) {
	return f.state, nil
}

type recordingPatcher struct{ patched map[string]map[string]string }

func (p *recordingPatcher) PatchBindingEnvironmentConfigs(_ context.Context, _, name string, configs map[string]string) error {
	if p.patched == nil {
		p.patched = map[string]map[string]string{}
	}
	p.patched[name] = configs
	return nil
}

type countingWaker struct{ woken int }

func (w *countingWaker) WakeIdpObjects(context.Context, string, string) error {
	w.woken++
	return nil
}

func importedList() idpobjects.List {
	return idpobjects.List{
		Clients:   []idpobjects.Client{{Dependency: "user-auth", Scopes: []string{"openid"}}},
		Roles:     []idpobjects.Role{{Role: "Trainer", SuggestedName: "workouts/Trainer", Scopes: []string{"w:plans:write"}, Groups: []string{"Trainers"}}},
		TestUsers: []idpobjects.TestUser{{Role: "Trainer", SuggestedUsername: "test-trainer"}},
	}
}

func importedService(roles RolesEnsurer, issues *fakeIssues, setups *fakeIdpSetups, patcher *recordingPatcher) *Service {
	return NewService(Deps{
		Issues: issues, Roles: roles, IdpSetups: setups, BindingPatcher: patcher,
		WriteTargets: staticWriteTarget{env: testWriteTarget},
	})
}

func TestIdpSetup_TheRolesGateWaitsOpenAndSaysWhatTheAdminCreates(t *testing.T) {
	roles := &fakeRolesEnsurer{declared: true}
	issues := newFakeIssues(nil)
	setups := &fakeIdpSetups{state: IdpObjectsState{Version: "v1", List: importedList()}}

	if f := importedService(roles, issues, setups, nil).ensureRolesGate(context.Background(), "acme", "workouts", "v1", 7); f != nil {
		t.Fatalf("an unconfirmed list failed the build: %+v", f)
	}
	if len(issues.created) != 1 || len(issues.closed) != 0 {
		t.Fatalf("created %d, closed %v; want one gate, left open", len(issues.created), issues.closed)
	}
	if roles.ensureCalls != 0 {
		t.Fatal("the ensure ran before a person confirmed the list")
	}
	comments := allComments(issues)
	if len(comments) != 1 || !strings.Contains(comments[0], "Sign-in setup") || !strings.Contains(comments[0], "`Trainer`") {
		t.Fatalf("comments = %q, want one saying what the admin creates and where to enter it", comments)
	}

	// A retry of the same build says it once.
	importedService(roles, issues, setups, nil).ensureRolesGate(context.Background(), "acme", "workouts", "v1", 7)
	if got := len(allComments(issues)); got != 1 {
		t.Fatalf("a retry commented again: %d comments", got)
	}
}

func TestIdpSetup_AConfirmedListPublishesTheEnteredLoginsAndCloses(t *testing.T) {
	roles := &fakeRolesEnsurer{declared: true, outcome: RolesEnsureOutcome{
		Credentials: []RolesCredential{{Username: "jane@acme.example", Password: "pw", Roles: []string{"Trainer"}}},
	}}
	issues := newFakeIssues(nil)
	setups := &fakeIdpSetups{state: IdpObjectsState{Version: "v1", Confirmed: true,
		ClientIDs: map[string]string{"user-auth": "8f2c1a0e"}, List: importedList()}}

	if f := importedService(roles, issues, setups, nil).ensureRolesGate(context.Background(), "acme", "workouts", "v1", 7); f != nil {
		t.Fatalf("failure: %+v", f)
	}
	if len(issues.closed) != 1 {
		t.Fatalf("closed = %v, want the gate closed", issues.closed)
	}
	if logins := allComments(issues)[0]; !strings.Contains(logins, "jane@acme.example") || !strings.Contains(logins, "8f2c1a0e") {
		t.Fatalf("published = %q, want the entered login and the entered client id", logins)
	}
}

func TestIdpSetup_TheListIsRecordedEvenWithoutRoles(t *testing.T) {
	setups := &fakeIdpSetups{}
	svc := NewService(Deps{
		IdpSetups: setups, Markers: endUserAuthMarkers(), SecurityJSON: &fakeSecurityJSON{},
		WriteTargets: staticWriteTarget{env: testWriteTarget},
		Design: fakeProjectDesign{byProject: map[string][]spec.DesignComponent{
			"workouts": {{Name: "web", Dependencies: []spec.Dependency{
				{Kind: spec.DependencyKindPlatformResource, Name: "user-auth", ResourceType: "idp-app"},
			}}},
		}},
	})
	if f := svc.recordIdpObjects(context.Background(), "acme", "workouts", testWriteTarget, "v1"); f != nil {
		t.Fatalf("failure: %+v", f)
	}
	if len(setups.recorded) != 1 || len(setups.recorded[0].Clients) != 1 || len(setups.recorded[0].Roles) != 0 {
		t.Fatalf("recorded = %+v, want one list with the sign-in client only", setups.recorded)
	}
}

func TestIdpSetup_ReleaseSetsTheClientIDsAndClosesTheGate(t *testing.T) {
	roles := &fakeRolesEnsurer{declared: true, outcome: RolesEnsureOutcome{
		Credentials: []RolesCredential{{Username: "jane@acme.example", Password: "pw", Roles: []string{"Trainer"}}},
	}}
	gate := sourcecontrol.IssueInfo{Number: 41, State: "open",
		Labels: withGateVersion(platformGateLabels(rolesGate), "v1")}
	issues := newFakeIssues([]sourcecontrol.IssueInfo{gate})
	setups := &fakeIdpSetups{state: IdpObjectsState{Version: "v1", Confirmed: true,
		ClientIDs: map[string]string{"user-auth": "8f2c1a0e"}, List: importedList()}}
	patcher := &recordingPatcher{}

	if err := importedService(roles, issues, setups, patcher).ReleaseObjects(context.Background(), "acme", "workouts"); err != nil {
		t.Fatalf("ReleaseObjects: %v", err)
	}
	binding := ocname.ExternalResourceBindingName("workouts", "user-auth", testWriteTarget)
	if got := patcher.patched[binding]["clientId"]; got != "8f2c1a0e" {
		t.Fatalf("clientId on %s = %q, want the entered one", binding, got)
	}
	if _, closed := issues.closed[41]; !closed {
		t.Fatalf("closed = %v, want the version's roles gate closed", issues.closed)
	}
}

func TestResourceWatcher_ASignInBindingWaitingForItsClientIDIsNeverStale(t *testing.T) {
	gate := provisionGateIssue(11, "orders-db")
	issues := newFakeIssues([]sourcecontrol.IssueInfo{gate})
	execs := &fakeExecStore{}
	bindings := &fakeBindings{byName: map[string]*openchoreo.ResourceReleaseBinding{"o-orders-db-default": {}}}
	svc := newTestService(issues, execs, fakeDesign{comps: designWithDeps()}, &fakeExtProv{}, &fakePlatProv{}, bindings)
	if err := svc.Provision(context.Background(), "org", "proj", "orders-db", nil, nil); err != nil {
		t.Fatalf("Provision: %v", err)
	}
	setups := &fakeIdpSetups{state: IdpObjectsState{List: idpobjects.List{Clients: []idpobjects.Client{{Dependency: "orders-db"}}}}}
	patcher := &recordingPatcher{}
	waker := &countingWaker{}
	svc.idpSetups, svc.patcher, svc.idpWaker = setups, patcher, waker

	w := NewResourceWatcher(svc, nil, time.Second)
	w.now = func() time.Time { return time.Unix(1000, 0).Add(3 * time.Hour) }
	if err := w.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if r := latestProvisionRow(execs); r.Status != string(taskmeta.ExecRunning) {
		t.Fatalf("a sign-in binding waiting for a person was failed: %s", r.Status)
	}

	// The person enters the id: it is set on the binding, which goes Ready.
	setups.state.ClientIDs = map[string]string{"orders-db": "8f2c1a0e"}
	bindings.byName["o-orders-db-default"] = readyBinding("client_id")
	if err := w.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(patcher.patched) != 1 {
		t.Fatalf("patched = %v, want the client id set on the binding", patcher.patched)
	}
	if r := latestProvisionRow(execs); r.Status != string(taskmeta.ExecSucceeded) || waker.woken != 1 {
		t.Fatalf("status %s, woken %d; want the row finished and the runs woken", r.Status, waker.woken)
	}
}

func TestIdpSetup_ANewPasswordOnAClosedGateIsPublishedWithoutClosingAgain(t *testing.T) {
	roles := &fakeRolesEnsurer{declared: true, outcome: RolesEnsureOutcome{
		Credentials: []RolesCredential{{Username: "jane@acme.example", Password: "new-pw", Roles: []string{"Trainer"}}},
	}}
	gate := sourcecontrol.IssueInfo{Number: 41, State: "closed",
		Labels: withGateVersion(platformGateLabels(rolesGate), "v1")}
	issues := newFakeIssues([]sourcecontrol.IssueInfo{gate})
	setups := &fakeIdpSetups{state: IdpObjectsState{Version: "v1", Confirmed: true, List: importedList()}}

	if err := importedService(roles, issues, setups, nil).ReleaseObjects(context.Background(), "acme", "workouts"); err != nil {
		t.Fatalf("ReleaseObjects: %v", err)
	}
	if comments := issues.comments[41]; len(comments) != 1 || !strings.Contains(comments[0], "new-pw") {
		t.Fatalf("comments on the gate = %q, want the logins published again", comments)
	}
	if _, closed := issues.closed[41]; closed {
		t.Fatal("a closed gate was closed a second time")
	}
}

func TestIdpSetup_ASignInGateSaysWhatTheAdminCreatesForIt(t *testing.T) {
	note := signInNote(importedList(), provisionDep{name: "user-auth", resourceType: "idp-app"})
	if !strings.Contains(note, "`openid`") || !strings.Contains(note, "Sign-in setup") {
		t.Fatalf("note = %q, want the client's scopes and where its id is entered", note)
	}
	if signInNote(importedList(), provisionDep{name: "orders-db"}) != "" {
		t.Fatal("a dependency with no sign-in client got the note")
	}
}

type failingClose struct{ *fakeIssues }

func (failingClose) CloseIssue(context.Context, string, string, int, string) error {
	return errors.New("github unavailable")
}

func TestIdpSetup_ReleaseFailsWhenTheGateCannotClose(t *testing.T) {
	roles := &fakeRolesEnsurer{declared: true, outcome: RolesEnsureOutcome{
		Credentials: []RolesCredential{{Username: "jane@acme.example", Password: "pw", Roles: []string{"Trainer"}}},
	}}
	gate := sourcecontrol.IssueInfo{Number: 41, State: "open", Labels: withGateVersion(platformGateLabels(rolesGate), "v1")}
	issues := newFakeIssues([]sourcecontrol.IssueInfo{gate})
	setups := &fakeIdpSetups{state: IdpObjectsState{Version: "v1", Confirmed: true, List: importedList()}}
	svc := NewService(Deps{Issues: failingClose{issues}, Roles: roles, IdpSetups: setups, WriteTargets: staticWriteTarget{env: testWriteTarget}})

	if err := svc.ReleaseObjects(context.Background(), "acme", "workouts"); err == nil {
		t.Fatal("a gate that did not close reported success: the person would not know to submit again")
	}
}

func TestIdpSetup_TheEnteredClientIDIsPublishedOverTheBindings(t *testing.T) {
	roles := &fakeRolesEnsurer{declared: true, outcome: RolesEnsureOutcome{
		Credentials: []RolesCredential{{Username: "jane@acme.example", Password: "pw", Roles: []string{"Trainer"}}},
	}}
	issues := newFakeIssues(nil)
	setups := &fakeIdpSetups{state: IdpObjectsState{Version: "v1", Confirmed: true,
		ClientIDs: map[string]string{"user-auth": "new-client"}, List: importedList()}}
	binding := ocname.ExternalResourceBindingName("workouts", "user-auth", testWriteTarget)
	svc := NewService(Deps{
		Issues: issues, Roles: roles, IdpSetups: setups, Markers: endUserAuthMarkers(),
		WriteTargets: staticWriteTarget{env: testWriteTarget},
		Design: fakeProjectDesign{byProject: map[string][]spec.DesignComponent{
			"workouts": {{Name: "web", Dependencies: []spec.Dependency{
				{Kind: spec.DependencyKindPlatformResource, Name: "user-auth", ResourceType: "idp-app"},
			}}},
		}},
		// The binding still publishes the previous id: the new one is being set.
		Bindings: &fakeBindings{byName: map[string]*openchoreo.ResourceReleaseBinding{
			binding: {Status: &openchoreo.ResourceReleaseBindingStatus{
				Outputs: []openchoreo.ResolvedOutput{{Name: "client_id", Value: "old-client"}},
			}},
		}},
	})
	if f := svc.ensureRolesGate(context.Background(), "acme", "workouts", "v1", 7); f != nil {
		t.Fatalf("failure: %+v", f)
	}
	logins := allComments(issues)[0]
	if !strings.Contains(logins, "new-client") || strings.Contains(logins, "old-client") {
		t.Fatalf("published = %q, want the entered client id, not the binding's previous one", logins)
	}
}

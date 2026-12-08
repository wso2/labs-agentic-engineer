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

package identity_test

// DB tier for the Sign-in setup store (#1007): the conditional confirmations
// and the logins a person enters, against a real migrated Postgres.

import (
	"context"
	"errors"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/wso2/aep/aep-api/internal/identity"
	"github.com/wso2/aep/aep-api/internal/platform/dbtest"
	"github.com/wso2/aep/aep-api/internal/platform/idpobjects"
)

var setupA = identity.SetupKey{OrgID: orgA, ProjectID: projectA, Environment: "default"}

func newSetupStores(t *testing.T) (identity.SetupStore, identity.Store) {
	t.Helper()
	setups, users, _ := newSetupStoresDB(t)
	return setups, users
}

func newSetupStoresDB(t *testing.T) (identity.SetupStore, identity.Store, *gorm.DB) {
	t.Helper()
	db := dbtest.New(t)
	cipher := newCipher(t, newKey(t))
	return identity.NewSetupStore(db, cipher), identity.NewStore(db, cipher), db
}

func listWith(roles ...string) idpobjects.List {
	l := idpobjects.List{Clients: []idpobjects.Client{{Dependency: "sso", Scopes: []string{"openid"}}}}
	for _, r := range roles {
		l.Roles = append(l.Roles, idpobjects.Role{Role: r, SuggestedName: "proj-a/" + r})
		l.TestUsers = append(l.TestUsers, idpobjects.TestUser{Role: r, SuggestedUsername: "test-" + r})
	}
	return l
}

func record(t *testing.T, s identity.SetupStore, key identity.SetupKey, list idpobjects.List) string {
	t.Helper()
	if err := s.RecordObjects(context.Background(), key, "v1", list); err != nil {
		t.Fatalf("RecordObjects: %v", err)
	}
	return idpobjects.Revision(list)
}

func TestSetupStore_SubmitConfirmsTheListAndSealsTheLogins(t *testing.T) {
	ctx := context.Background()
	setups, users := newSetupStores(t)
	rev := record(t, setups, setupA, listWith("Viewer"))

	err := setups.SubmitObjects(ctx, setupA, identity.ObjectsSubmission{
		Revision:  rev,
		ClientIDs: map[string]string{"sso": "client-1"},
		Logins:    []identity.Login{{Role: "Viewer", Username: "viewer@acme.example", Password: "s3cret"}},
		By:        "Sam Lee", At: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("SubmitObjects: %v", err)
	}
	got, err := setups.GetSetup(ctx, setupA)
	if err != nil || got == nil {
		t.Fatalf("GetSetup = %v, %v", got, err)
	}
	if !got.ObjectsConfirmed() || got.ClientIDs["sso"] != "client-1" || got.ObjectsConfirmedBy != "Sam Lee" {
		t.Fatalf("setup = %+v, want the list confirmed with the client id and who confirmed it", got)
	}
	if got.ConfirmedObjects == nil || len(got.ConfirmedObjects.Roles) != 1 {
		t.Fatalf("confirmed list = %+v, want a copy of the list", got.ConfirmedObjects)
	}
	password, err := users.RevealTestUserPassword(ctx, devA, "viewer@acme.example")
	if err != nil || password != "s3cret" {
		t.Fatalf("reveal = %q, %v; want the entered password back", password, err)
	}
	user, _ := users.GetTestUser(ctx, devA, "viewer@acme.example")
	if user == nil || user.ThunderUserID != "" {
		t.Fatalf("user = %+v, want an entered login with no directory id", user)
	}
	refs, _ := users.ListProjectRefs(ctx, devA, projectA)
	if len(refs) != 1 || refs[0].RoleName != "Viewer" {
		t.Fatalf("refs = %+v, want the project's login for Viewer", refs)
	}
}

func TestSetupStore_ASubmitAgainstAnOldListIsStaleAndStoresNothing(t *testing.T) {
	ctx := context.Background()
	setups, users := newSetupStores(t)
	old := record(t, setups, setupA, listWith("Viewer"))
	record(t, setups, setupA, listWith("Viewer", "Editor"))

	err := setups.SubmitObjects(ctx, setupA, identity.ObjectsSubmission{
		Revision: old,
		Logins:   []identity.Login{{Role: "Viewer", Username: "viewer@acme.example", Password: "s3cret"}},
		At:       time.Now().UTC(),
	})
	if !errors.Is(err, identity.ErrStaleRevision) {
		t.Fatalf("SubmitObjects = %v, want ErrStaleRevision", err)
	}
	if user, _ := users.GetTestUser(ctx, devA, "viewer@acme.example"); user != nil {
		t.Fatalf("a stale submit stored a login: %+v", user)
	}
}

func TestSetupStore_ABlankPasswordKeepsTheStoredOne(t *testing.T) {
	ctx := context.Background()
	setups, users := newSetupStores(t)
	rev := record(t, setups, setupA, listWith("Viewer"))
	submit := func(password string) {
		t.Helper()
		if err := setups.SubmitObjects(ctx, setupA, identity.ObjectsSubmission{
			Revision: rev,
			Logins:   []identity.Login{{Role: "Viewer", Username: "viewer@acme.example", Password: password}},
			At:       time.Now().UTC(),
		}); err != nil {
			t.Fatalf("SubmitObjects(%q): %v", password, err)
		}
	}
	submit("first")
	submit("")
	if password, _ := users.RevealTestUserPassword(ctx, devA, "viewer@acme.example"); password != "first" {
		t.Fatalf("password = %q, want the stored one kept", password)
	}
}

func TestSetupStore_ARemovedRolesLoginIsDroppedUnlessAnotherProjectUsesIt(t *testing.T) {
	ctx := context.Background()
	setups, users := newSetupStores(t)
	setupB := identity.SetupKey{OrgID: orgA, ProjectID: projectB, Environment: "default"}
	revA := record(t, setups, setupA, listWith("Viewer", "Deputy"))
	revB := record(t, setups, setupB, listWith("Deputy"))
	login := func(role, user string) identity.Login {
		return identity.Login{Role: role, Username: user, Password: "pw-" + user}
	}
	if err := setups.SubmitObjects(ctx, setupA, identity.ObjectsSubmission{Revision: revA, At: time.Now().UTC(),
		Logins: []identity.Login{login("Viewer", "viewer"), login("Deputy", "deputy")}}); err != nil {
		t.Fatal(err)
	}
	if err := setups.SubmitObjects(ctx, setupB, identity.ObjectsSubmission{Revision: revB, At: time.Now().UTC(),
		Logins: []identity.Login{login("Deputy", "deputy")}}); err != nil {
		t.Fatal(err)
	}

	// A's next version drops Deputy: A's ref goes, the account stays for B.
	revA2 := record(t, setups, setupA, listWith("Viewer"))
	if err := setups.SubmitObjects(ctx, setupA, identity.ObjectsSubmission{Revision: revA2, At: time.Now().UTC(),
		Logins: []identity.Login{{Role: "Viewer", Username: "viewer"}}}); err != nil {
		t.Fatal(err)
	}
	if user, _ := users.GetTestUser(ctx, devA, "deputy"); user == nil {
		t.Fatal("the login project B still uses was dropped")
	}
	// B drops it too, for another role: now nothing uses it, and it goes.
	revB2 := record(t, setups, setupB, listWith("Viewer"))
	if err := setups.SubmitObjects(ctx, setupB, identity.ObjectsSubmission{Revision: revB2, At: time.Now().UTC(),
		Logins: []identity.Login{login("Viewer", "viewer-b")}}); err != nil {
		t.Fatal(err)
	}
	if user, _ := users.GetTestUser(ctx, devA, "deputy"); user != nil {
		t.Fatalf("an entered login no project uses was kept: %+v", user)
	}
}

func TestSetupStore_ANewListKeepsTheConfirmationOfTheOldOne(t *testing.T) {
	ctx := context.Background()
	setups, _ := newSetupStores(t)
	rev := record(t, setups, setupA, listWith("Viewer"))
	if err := setups.SubmitObjects(ctx, setupA, identity.ObjectsSubmission{Revision: rev, At: time.Now().UTC(),
		ClientIDs: map[string]string{"sso": "client-1"},
		Logins:    []identity.Login{{Role: "Viewer", Username: "viewer", Password: "pw"}}}); err != nil {
		t.Fatal(err)
	}
	record(t, setups, setupA, listWith("Viewer", "Editor"))

	got, _ := setups.GetSetup(ctx, setupA)
	if got.ObjectsConfirmed() {
		t.Fatal("a changed list reads as confirmed")
	}
	if got.ConfirmedObjects == nil || len(got.ConfirmedObjects.Roles) != 1 || got.ClientIDs["sso"] != "client-1" {
		t.Fatalf("setup = %+v, want the old confirmation and client id kept to mark against", got)
	}
	// The same list again, as the next version builds it, stays confirmed.
	record(t, setups, setupA, listWith("Viewer"))
	if got, _ := setups.GetSetup(ctx, setupA); !got.ObjectsConfirmed() {
		t.Fatal("an unchanged list on the next version is not confirmed")
	}
	if err := setups.ClearObjectsConfirmation(ctx, setupA); err != nil {
		t.Fatal(err)
	}
	if got, _ := setups.GetSetup(ctx, setupA); got.ObjectsConfirmed() {
		t.Fatal("a cleared confirmation still reads as confirmed")
	}
}

func TestSetupStore_AddressesConfirmOnlyAtTheirRevision(t *testing.T) {
	ctx := context.Background()
	setups, _ := newSetupStores(t)
	if got, _ := setups.GetSetup(ctx, setupA); got != nil {
		t.Fatalf("GetSetup before anything = %+v, want nil", got)
	}
	first := idpobjects.Addresses{WebApps: []idpobjects.WebApp{{Component: "web", Dependency: "sso", Callback: "https://web/callback", SignOut: "https://web"}}}
	if err := setups.RecordAddresses(ctx, setupA, first); err != nil {
		t.Fatal(err)
	}
	rev := idpobjects.AddressesRevision(first, nil)
	if err := setups.ConfirmAddresses(ctx, setupA, "other", "Sam Lee", time.Now().UTC()); !errors.Is(err, identity.ErrStaleRevision) {
		t.Fatalf("ConfirmAddresses(stale) = %v, want ErrStaleRevision", err)
	}
	if err := setups.ConfirmAddresses(ctx, setupA, rev, "Sam Lee", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if got, _ := setups.GetSetup(ctx, setupA); !got.AddressesConfirmed() || got.AddressesConfirmedBy != "Sam Lee" {
		t.Fatalf("setup = %+v, want the addresses confirmed", got)
	}
	second := first
	second.WebApps = append(append([]idpobjects.WebApp{}, first.WebApps...), idpobjects.WebApp{Component: "admin", Dependency: "sso"})
	if err := setups.RecordAddresses(ctx, setupA, second); err != nil {
		t.Fatal(err)
	}
	if got, _ := setups.GetSetup(ctx, setupA); got.AddressesConfirmed() {
		t.Fatal("a new web app's addresses read as confirmed")
	}
}

func TestSetupStore_AnEmptyListWaitsForNobody(t *testing.T) {
	ctx := context.Background()
	setups, _ := newSetupStores(t)
	record(t, setups, setupA, listWith("Viewer"))
	if got, _ := setups.GetSetup(ctx, setupA); !got.AwaitsObjects() {
		t.Fatal("an unconfirmed list does not wait")
	}
	if err := setups.RecordObjects(ctx, setupA, "v2", idpobjects.List{}); err != nil {
		t.Fatal(err)
	}
	if got, _ := setups.GetSetup(ctx, setupA); got.AwaitsObjects() || got.ObjectsRevision != "" {
		t.Fatalf("setup = %+v, want an empty list that waits for nobody", got)
	}
}

func TestSetupStore_AChangedClientIDNeedsTheAddressesConfirmedAgain(t *testing.T) {
	ctx := context.Background()
	setups, _ := newSetupStores(t)
	rev := record(t, setups, setupA, listWith())
	submit := func(id string) {
		t.Helper()
		if err := setups.SubmitObjects(ctx, setupA, identity.ObjectsSubmission{Revision: rev, At: time.Now().UTC(),
			ClientIDs: map[string]string{"sso": id}}); err != nil {
			t.Fatal(err)
		}
	}
	submit("client-1")
	web := idpobjects.Addresses{WebApps: []idpobjects.WebApp{{Component: "web", Dependency: "sso", Callback: "https://web/callback", SignOut: "https://web"}}}
	if err := setups.RecordAddresses(ctx, setupA, web); err != nil {
		t.Fatal(err)
	}
	before, _ := setups.GetSetup(ctx, setupA)
	if err := setups.ConfirmAddresses(ctx, setupA, before.AddressesRevision, "Sam Lee", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	submit("client-1")
	if got, _ := setups.GetSetup(ctx, setupA); !got.AddressesConfirmed() {
		t.Fatal("the same client id unconfirmed the addresses")
	}
	submit("client-2")
	if got, _ := setups.GetSetup(ctx, setupA); got.AddressesConfirmed() || got.ConfirmedAddresses != nil {
		t.Fatalf("setup = %+v, want the addresses unconfirmed on the new client", got)
	}
	// A confirmation read before the client changed no longer matches.
	if err := setups.ConfirmAddresses(ctx, setupA, before.AddressesRevision, "Sam Lee", time.Now().UTC()); !errors.Is(err, identity.ErrStaleRevision) {
		t.Fatalf("confirming the old client's revision = %v, want ErrStaleRevision", err)
	}
}

func TestStore_ADeletedProjectForgetsItsSignInSetupAndEnteredLogins(t *testing.T) {
	ctx := context.Background()
	setups, users := newSetupStores(t)
	setupB := identity.SetupKey{OrgID: orgA, ProjectID: projectB, Environment: "default"}
	revA := record(t, setups, setupA, listWith("Viewer", "Deputy"))
	revB := record(t, setups, setupB, listWith("Deputy"))
	if err := setups.SubmitObjects(ctx, setupA, identity.ObjectsSubmission{Revision: revA, At: time.Now().UTC(),
		Logins: []identity.Login{{Role: "Viewer", Username: "viewer", Password: "pw"}, {Role: "Deputy", Username: "deputy", Password: "pw"}}}); err != nil {
		t.Fatal(err)
	}
	if err := setups.SubmitObjects(ctx, setupB, identity.ObjectsSubmission{Revision: revB, At: time.Now().UTC(),
		Logins: []identity.Login{{Role: "Deputy", Username: "deputy"}}}); err != nil {
		t.Fatal(err)
	}
	if err := users.ForgetProjectSignIn(ctx, devA, projectA); err != nil {
		t.Fatal(err)
	}
	if got, _ := setups.GetSetup(ctx, setupA); got != nil {
		t.Errorf("setup = %+v, want the deleted project's sign-in setup gone", got)
	}
	if u, _ := users.GetTestUser(ctx, devA, "viewer"); u != nil {
		t.Error("the deleted project's own login was kept")
	}
	if u, _ := users.GetTestUser(ctx, devA, "deputy"); u == nil {
		t.Error("a login another project uses was dropped")
	}
	if refs, _ := users.ListProjectRefs(ctx, devA, projectA); len(refs) != 0 {
		t.Errorf("refs = %+v, want none left for the deleted project", refs)
	}
}

func TestStore_ForgettingAnEnteredLoginClearsTheConfirmationsItServed(t *testing.T) {
	ctx := context.Background()
	setups, users := newSetupStores(t)
	rev := record(t, setups, setupA, listWith("Viewer"))
	if err := setups.SubmitObjects(ctx, setupA, identity.ObjectsSubmission{Revision: rev, At: time.Now().UTC(),
		Logins: []identity.Login{{Role: "Viewer", Username: "viewer", Password: "pw"}}}); err != nil {
		t.Fatal(err)
	}
	refs, err := users.ForgetEnteredLogin(ctx, devA, "viewer")
	if err != nil || len(refs) != 1 {
		t.Fatalf("ForgetEnteredLogin = %v, %v; want the one reference it had", refs, err)
	}
	if u, _ := users.GetTestUser(ctx, devA, "viewer"); u != nil {
		t.Error("the login was kept")
	}
	if got, _ := setups.GetSetup(ctx, setupA); got.ObjectsConfirmed() {
		t.Error("the list it was entered for is still confirmed")
	}
}

// The writes that add or drop a reference to an entered login are serialized
// per (org, environment): a submit waits while another transaction holds the
// lock, so a login cannot be dropped as unreferenced while a reference to it
// is being written.
func TestStore_EnteredLoginWritesAreSerializedPerEnvironment(t *testing.T) {
	ctx := context.Background()
	setups, _, db := newSetupStoresDB(t)
	rev := record(t, setups, setupA, listWith("Viewer"))

	holder := db.Begin()
	if err := holder.Exec("SELECT pg_advisory_xact_lock(hashtext(?))", "sign-in-setup|"+orgA+"|default").Error; err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- setups.SubmitObjects(ctx, setupA, identity.ObjectsSubmission{Revision: rev, At: time.Now().UTC(),
			Logins: []identity.Login{{Role: "Viewer", Username: "viewer", Password: "pw"}}})
	}()
	select {
	case err := <-done:
		holder.Rollback()
		t.Fatalf("the submit ran while the lock was held (err %v)", err)
	case <-time.After(300 * time.Millisecond):
	}
	holder.Rollback()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("SubmitObjects after the lock was released: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the submit never ran after the lock was released")
	}
}

// The ordering the lock exists for: one project drops a login while another
// writes a reference to it. Whichever runs first, the login a project still
// references survives.
func TestStore_ALoginAnotherProjectIsTakingUpSurvivesATeardown(t *testing.T) {
	ctx := context.Background()
	setups, users, db := newSetupStoresDB(t)
	setupB := identity.SetupKey{OrgID: orgA, ProjectID: projectB, Environment: "default"}
	revA := record(t, setups, setupA, listWith("Viewer"))
	revB := record(t, setups, setupB, listWith("Viewer"))
	if err := setups.SubmitObjects(ctx, setupA, identity.ObjectsSubmission{Revision: revA, At: time.Now().UTC(),
		Logins: []identity.Login{{Role: "Viewer", Username: "shared", Password: "pw"}}}); err != nil {
		t.Fatal(err)
	}

	// Both start while the lock is held, so neither has run when it is released.
	holder := db.Begin()
	if err := holder.Exec("SELECT pg_advisory_xact_lock(hashtext(?))", "sign-in-setup|"+orgA+"|default").Error; err != nil {
		t.Fatal(err)
	}
	errs := make(chan error, 2)
	go func() { errs <- users.ForgetProjectSignIn(ctx, devA, projectA) }()
	go func() {
		errs <- setups.SubmitObjects(ctx, setupB, identity.ObjectsSubmission{Revision: revB, At: time.Now().UTC(),
			Logins: []identity.Login{{Role: "Viewer", Username: "shared", Password: "pw-b"}}})
	}()
	time.Sleep(200 * time.Millisecond)
	holder.Rollback()
	for range 2 {
		select {
		case err := <-errs:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("a write never ran after the lock was released")
		}
	}

	if u, _ := users.GetTestUser(ctx, devA, "shared"); u == nil {
		t.Fatal("the login project B references was dropped")
	}
	if refs, _ := users.ListProjectRefs(ctx, devA, projectB); len(refs) != 1 || refs[0].Username != "shared" {
		t.Fatalf("project B's refs = %+v, want its login", refs)
	}
}

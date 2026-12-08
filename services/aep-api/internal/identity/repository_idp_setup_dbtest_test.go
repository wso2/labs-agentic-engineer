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
// A changed client id unconfirms only the web apps on that client.
func TestSetupStore_AChangedClientIDKeepsTheOtherClientsWebAppsConfirmed(t *testing.T) {
	ctx := context.Background()
	setups, _ := newSetupStores(t)
	list := listWith()
	list.Clients = append(list.Clients, idpobjects.Client{Dependency: "staff-sso", Scopes: []string{"openid"}})
	rev := record(t, setups, setupA, list)
	submit := func(ids map[string]string) {
		t.Helper()
		if err := setups.SubmitObjects(ctx, setupA, identity.ObjectsSubmission{Revision: rev, At: time.Now().UTC(), ClientIDs: ids}); err != nil {
			t.Fatal(err)
		}
	}
	submit(map[string]string{"sso": "client-1", "staff-sso": "staff-1"})
	web := idpobjects.WebApp{Component: "web", Dependency: "sso", Callback: "https://web/callback", SignOut: "https://web"}
	admin := idpobjects.WebApp{Component: "admin", Dependency: "staff-sso", Callback: "https://admin/callback", SignOut: "https://admin"}
	if err := setups.RecordAddresses(ctx, setupA, idpobjects.Addresses{WebApps: []idpobjects.WebApp{web, admin}}); err != nil {
		t.Fatal(err)
	}
	before, _ := setups.GetSetup(ctx, setupA)
	if err := setups.ConfirmAddresses(ctx, setupA, before.AddressesRevision, "Sam Lee", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}

	submit(map[string]string{"sso": "client-1", "staff-sso": "staff-2"})
	got, _ := setups.GetSetup(ctx, setupA)
	if got.AddressesConfirmed() {
		t.Fatal("the addresses are confirmed on a client nobody confirmed them on")
	}
	if !got.ConfirmedAddresses.Confirmed(web, "") {
		t.Fatalf("confirmed = %+v, want the web app on the unchanged client still confirmed", got.ConfirmedAddresses)
	}
	if got.ConfirmedAddresses.Confirmed(admin, "") {
		t.Fatalf("confirmed = %+v, want the web app on the changed client unconfirmed", got.ConfirmedAddresses)
	}
}

// A confirmation waits for a write that holds the lock, such as a client id
// change, and is stale when that write changed the addresses' revision.
func TestSetupStore_AnAddressConfirmationWaitsForAClientIDChange(t *testing.T) {
	ctx := context.Background()
	setups, _, db := newSetupStoresDB(t)
	rev := record(t, setups, setupA, listWith())
	if err := setups.SubmitObjects(ctx, setupA, identity.ObjectsSubmission{Revision: rev, At: time.Now().UTC(),
		ClientIDs: map[string]string{"sso": "client-1"}}); err != nil {
		t.Fatal(err)
	}
	web := idpobjects.Addresses{WebApps: []idpobjects.WebApp{{Component: "web", Dependency: "sso", Callback: "https://web/callback", SignOut: "https://web"}}}
	if err := setups.RecordAddresses(ctx, setupA, web); err != nil {
		t.Fatal(err)
	}
	read, _ := setups.GetSetup(ctx, setupA)

	// A client id change that has taken the lock, as SubmitObjects does, and
	// not yet written: the row itself is not locked.
	change := db.Begin()
	defer change.Rollback()
	lockSignInSetup(t, change)

	done := make(chan error, 1)
	go func() {
		done <- setups.ConfirmAddresses(ctx, setupA, read.AddressesRevision, "Sam Lee", time.Now().UTC())
	}()
	awaitLockWaiter(t, db)
	if err := change.Model(&identity.IdpSetup{}).Where("org_id = ? AND project_id = ?", orgA, projectA).
		Update("addresses_revision", idpobjects.AddressesRevision(web, map[string]string{"sso": "client-2"})).Error; err != nil {
		t.Fatal(err)
	}
	if err := change.Commit().Error; err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, identity.ErrStaleRevision) {
			t.Fatalf("ConfirmAddresses = %v, want ErrStaleRevision", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the confirmation never ran after the change committed")
	}
	if got, _ := setups.GetSetup(ctx, setupA); got.ConfirmedAddresses != nil {
		t.Fatalf("confirmed = %+v, want nothing confirmed on the old client", got.ConfirmedAddresses)
	}
}

func TestStore_EnteredLoginWritesAreSerializedPerEnvironment(t *testing.T) {
	ctx := context.Background()
	setups, _, db := newSetupStoresDB(t)
	rev := record(t, setups, setupA, listWith("Viewer"))

	holder := db.Begin()
	lockSignInSetup(t, holder)
	done := make(chan error, 1)
	go func() {
		done <- setups.SubmitObjects(ctx, setupA, identity.ObjectsSubmission{Revision: rev, At: time.Now().UTC(),
			Logins: []identity.Login{{Role: "Viewer", Username: "viewer", Password: "pw"}}})
	}()
	awaitLockWaiter(t, db)
	select {
	case err := <-done:
		holder.Rollback()
		t.Fatalf("the submit ran while the lock was held (err %v)", err)
	default:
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

// The ordering the lock exists for: project B writes a reference to a login
// while project A's teardown would drop it. B's write holds the lock, so the
// teardown waits for it, then sees B's reference and keeps the login.
func TestStore_ALoginAnotherProjectIsTakingUpSurvivesATeardown(t *testing.T) {
	ctx := context.Background()
	setups, users, db := newSetupStoresDB(t)
	revA := record(t, setups, setupA, listWith("Viewer"))
	if err := setups.SubmitObjects(ctx, setupA, identity.ObjectsSubmission{Revision: revA, At: time.Now().UTC(),
		Logins: []identity.Login{{Role: "Viewer", Username: "shared", Password: "pw"}}}); err != nil {
		t.Fatal(err)
	}

	// B's write, holding the lock as SubmitObjects does, not yet committed.
	writeB := db.Begin()
	defer writeB.Rollback()
	lockSignInSetup(t, writeB)
	if err := writeB.Create(&identity.TestUserRef{OrgID: orgA, Environment: "default", ProjectID: projectB,
		Username: "shared", RoleName: "Viewer"}).Error; err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() { done <- users.ForgetProjectSignIn(ctx, devA, projectA) }()
	awaitLockWaiter(t, db)
	select {
	case err := <-done:
		t.Fatalf("the teardown ran while B's write held the lock (err %v)", err)
	default:
	}
	if err := writeB.Commit().Error; err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the teardown never ran after B's write committed")
	}

	if u, _ := users.GetTestUser(ctx, devA, "shared"); u == nil {
		t.Fatal("the login project B references was dropped")
	}
	if refs, _ := users.ListProjectRefs(ctx, devA, projectB); len(refs) != 1 || refs[0].Username != "shared" {
		t.Fatalf("project B's refs = %+v, want its login", refs)
	}
	if refs, _ := users.ListProjectRefs(ctx, devA, projectA); len(refs) != 0 {
		t.Fatalf("project A's refs = %+v, want none after its teardown", refs)
	}
}

// lockSignInSetup takes, in tx, the lock the store's Sign-in setup writes take
// for orgA's default environment.
func lockSignInSetup(t *testing.T, tx *gorm.DB) {
	t.Helper()
	if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtext(?))", "sign-in-setup|"+orgA+"|default").Error; err != nil {
		t.Fatal(err)
	}
}

// awaitLockWaiter returns once a session is waiting for an advisory lock: the
// write under test is blocked, not merely slow to start.
func awaitLockWaiter(t *testing.T, db *gorm.DB) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var waiting int64
		if err := db.Raw("SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND NOT granted").Scan(&waiting).Error; err != nil {
			t.Fatal(err)
		}
		if waiting > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("no session waited for the lock")
}

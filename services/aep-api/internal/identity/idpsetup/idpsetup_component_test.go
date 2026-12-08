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

// COMPONENT tier: Sign-in setup through the real handler chain (faked auth,
// contract validation, the tenant gate, the strict handler) over the real
// stores on a migrated Postgres. Only the waker is faked.
package idpsetup_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/wso2/aep/aep-api/internal/edge"
	"github.com/wso2/aep/aep-api/internal/gen"
	"github.com/wso2/aep/aep-api/internal/identity"
	identityhttpapi "github.com/wso2/aep/aep-api/internal/identity/httpapi"
	"github.com/wso2/aep/aep-api/internal/platform/auth"
	"github.com/wso2/aep/aep-api/internal/platform/componenttest"
	"github.com/wso2/aep/aep-api/internal/platform/dbtest"
	"github.com/wso2/aep/aep-api/internal/platform/idpobjects"
	"github.com/wso2/aep/aep-api/internal/platform/secrets"
)

const (
	org     = "acme"
	project = "expenses"
	env     = "development"
	tryIt   = "https://tryit.example.com/callback"
	base    = "/api/v1/projects/" + project + "/idp-setup"
)

type fakeWaker struct {
	objects, addresses int
	err                error
}

func (w *fakeWaker) ObjectsConfirmed(context.Context, string, string) error {
	w.objects++
	return w.err
}

func (w *fakeWaker) AddressesConfirmed(context.Context, string, string) error {
	w.addresses++
	return w.err
}

type fixture struct {
	h      *componenttest.Harness
	setups identity.SetupStore
	users  identity.Store
	waker  *fakeWaker
}

func newFixture(t *testing.T, imported bool) *fixture {
	t.Helper()
	db := dbtest.New(t)
	cipher, err := secrets.NewColumnCipher([]byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{setups: identity.NewSetupStore(db, cipher), users: identity.NewStore(db, cipher), waker: &fakeWaker{}}
	handlers, err := identityhttpapi.New(identity.Deps{
		Panel: identity.NewPanelService(nil, f.users),
		Setup: identity.NewSetupService(f.setups, f.users, writeTarget{}, imported, tryIt, f.waker),
	})
	if err != nil {
		t.Fatal(err)
	}
	f.h = componenttest.New(t, componenttest.Options{Deps: edge.Deps{Identity: handlers}})
	return f
}

func (f *fixture) as() *componenttest.Req {
	return f.h.AsOrg(org).With(func(c *auth.Claims) { c.Name = "Sam Lee" })
}

func list() idpobjects.List {
	return idpobjects.List{
		Clients: []idpobjects.Client{{Dependency: "company-sso", Scopes: []string{"openid", "acme:claims:read"}}},
		Scopes:  []idpobjects.Scope{{Name: "acme:claims:read"}},
		Roles: []idpobjects.Role{
			{Role: "Employee", SuggestedName: "expenses/Employee", Scopes: []string{"acme:claims:read"}, Groups: []string{"Employees"}},
			{Role: "Approver", SuggestedName: "expenses/Approver", Scopes: []string{}, Groups: []string{}},
		},
		TestUsers: []idpobjects.TestUser{{Role: "Employee", SuggestedUsername: "test-employee"}, {Role: "Approver", SuggestedUsername: "test-approver"}},
	}
}

func (f *fixture) record(t *testing.T, l idpobjects.List) string {
	t.Helper()
	if err := f.setups.RecordObjects(context.Background(), identity.SetupKey{OrgID: org, ProjectID: project, Environment: env}, "v1", l); err != nil {
		t.Fatal(err)
	}
	return idpobjects.Revision(l)
}

func view(t *testing.T, body string) gen.IdpSetupView {
	t.Helper()
	var v gen.IdpSetupView
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatalf("decode: %v\n%s", err, body)
	}
	return v
}

func submission(rev, employeePassword string) string {
	return `{"revision":"` + rev + `","clientIds":[{"dependency":"company-sso","clientId":"8f2c1a0e"}],` +
		`"logins":[{"role":"Employee","username":"jane@acme.example","password":"` + employeePassword + `"},` +
		`{"role":"Approver","username":"priya@acme.example","password":"pw-2"}]}`
}

func TestGet_UnderThunderThereIsNothingToSetUp(t *testing.T) {
	f := newFixture(t, false)
	resp := f.as().Get(base + "?environment=" + env)
	if resp.Code != 200 {
		t.Fatalf("got %d %s", resp.Code, resp.Body)
	}
	if v := view(t, resp.Body.String()); v.Applies || v.Objects != nil {
		t.Fatalf("view = %+v, want applies false and nothing else", v)
	}
	if resp := f.as().Put(base+"/objects?environment="+env, submission("x", "pw")); resp.Code != 409 {
		t.Fatalf("PUT under thunder = %d, want 409", resp.Code)
	}
}

func TestGet_UnderThunderReadsNothingEvenWithNoEnvironment(t *testing.T) {
	f := newFixture(t, false)
	resp := f.as().Get(base)
	if resp.Code != 200 || view(t, resp.Body.String()).Applies {
		t.Fatalf("GET = %d %s, want applies false without resolving an environment", resp.Code, resp.Body)
	}
}

func TestGet_BeforeAnyBuildListsNothingYet(t *testing.T) {
	f := newFixture(t, true)
	v := view(t, f.as().Get(base+"?environment="+env).Body.String())
	if !v.Applies || v.Objects != nil {
		t.Fatalf("view = %+v, want applies and no list", v)
	}
	if v.Addresses == nil || v.Addresses.State != gen.IdpAddressesStateNotDeployed || v.Addresses.TryItCallback != tryIt {
		t.Fatalf("addresses = %+v, want not-deployed with the Try it callback", v.Addresses)
	}
}

func TestPut_ConfirmsTheListStoresTheLoginsAndWakesTheBuild(t *testing.T) {
	f := newFixture(t, true)
	rev := f.record(t, list())

	resp := f.as().Put(base+"/objects?environment="+env, submission(rev, "pw-1"))
	if resp.Code != 200 {
		t.Fatalf("PUT = %d %s", resp.Code, resp.Body)
	}
	if strings.Contains(resp.Body.String(), "pw-1") {
		t.Fatal("the response carries a password")
	}
	o := view(t, resp.Body.String()).Objects
	if o == nil || o.State != gen.IdpObjectsStateConfirmed || o.ConfirmedBy != "Sam Lee" || o.Clients[0].ClientID != "8f2c1a0e" {
		t.Fatalf("objects = %+v, want confirmed by Sam Lee with the client id", o)
	}
	if u := o.TestUsers[0]; u.Username != "jane@acme.example" || !u.PasswordStored {
		t.Fatalf("Employee's login = %+v, want the username and a stored password", u)
	}
	if f.waker.objects != 1 {
		t.Fatalf("waker called %d times, want once", f.waker.objects)
	}
}

func TestPut_RefusesWhatCannotBePublished(t *testing.T) {
	f := newFixture(t, true)
	rev := f.record(t, list())
	body := `{"revision":"` + rev + `","clientIds":[{"dependency":"company-sso","clientId":""}],` +
		`"logins":[{"role":"Employee","username":"jane doe","password":"pw"},{"role":"Approver","username":"priya","password":"a|b"}]}`

	resp := f.as().Put(base+"/objects?environment="+env, body)
	if resp.Code != 400 {
		t.Fatalf("PUT = %d %s, want 400", resp.Code, resp.Body)
	}
	for _, field := range []string{"clientIds.company-sso", "logins.Employee.username", "logins.Approver.password"} {
		if !strings.Contains(resp.Body.String(), field) {
			t.Errorf("400 does not name %s: %s", field, resp.Body)
		}
	}
	if f.waker.objects != 0 {
		t.Fatal("a refused submit woke the build")
	}
}

func TestPut_AStaleRevisionIsAConflict(t *testing.T) {
	f := newFixture(t, true)
	old := f.record(t, list())
	changed := list()
	changed.Roles = changed.Roles[:1]
	changed.TestUsers = changed.TestUsers[:1]
	f.record(t, changed)

	resp := f.as().Put(base+"/objects?environment="+env, submission(old, "pw"))
	if resp.Code != 409 || !strings.Contains(resp.Body.String(), `"conflict"`) {
		t.Fatalf("PUT = %d %s, want 409 conflict", resp.Code, resp.Body)
	}
}

func TestPut_ABlankPasswordKeepsOnlyThisProjectsOwnLogin(t *testing.T) {
	f := newFixture(t, true)
	ctx := context.Background()
	// Another project already stored a login under this username.
	other := identity.SetupKey{OrgID: org, ProjectID: "other", Environment: env}
	if err := f.setups.RecordObjects(ctx, other, "v1", list()); err != nil {
		t.Fatal(err)
	}
	if err := f.setups.SubmitObjects(ctx, other, identity.ObjectsSubmission{
		Revision: idpobjects.Revision(list()),
		Logins:   []identity.Login{{Role: "Employee", Username: "jane@acme.example", Password: "theirs"}, {Role: "Approver", Username: "x", Password: "y"}},
	}); err != nil {
		t.Fatal(err)
	}
	rev := f.record(t, list())

	resp := f.as().Put(base+"/objects?environment="+env, submission(rev, ""))
	if resp.Code != 400 || !strings.Contains(resp.Body.String(), "logins.Employee.password") {
		t.Fatalf("PUT = %d %s, want 400 on Employee's password", resp.Code, resp.Body)
	}

	// Once this project stored its own, a blank one keeps it.
	if resp := f.as().Put(base+"/objects?environment="+env, submission(rev, "mine")); resp.Code != 200 {
		t.Fatalf("PUT = %d %s", resp.Code, resp.Body)
	}
	if resp := f.as().Put(base+"/objects?environment="+env, submission(rev, "")); resp.Code != 200 {
		t.Fatalf("PUT with a blank password for this project's own login = %d %s", resp.Code, resp.Body)
	}
	if got, _ := f.users.RevealTestUserPassword(ctx, identity.Scope{OrgID: org, Environment: env}, "jane@acme.example"); got != "mine" {
		t.Fatalf("password = %q, want the one this project stored kept", got)
	}
}

func TestPut_AChangedListIsMarkedAgainstTheConfirmedOne(t *testing.T) {
	f := newFixture(t, true)
	rev := f.record(t, list())
	if resp := f.as().Put(base+"/objects?environment="+env, submission(rev, "pw")); resp.Code != 200 {
		t.Fatal(resp.Body)
	}
	next := list()
	next.Roles = []idpobjects.Role{next.Roles[0], {Role: "Finance", SuggestedName: "expenses/Finance", Scopes: []string{}, Groups: []string{}}}
	next.TestUsers = []idpobjects.TestUser{next.TestUsers[0], {Role: "Finance", SuggestedUsername: "test-finance"}}
	f.record(t, next)

	o := view(t, f.as().Get(base+"?environment="+env).Body.String()).Objects
	marks := map[string]gen.IdpChange{}
	for _, r := range o.Roles {
		marks[r.Role] = r.Change
	}
	if o.State != gen.IdpObjectsStateUnconfirmed || marks["Employee"] != "unchanged" || marks["Finance"] != "new" || marks["Approver"] != "removed" {
		t.Fatalf("state %s, role marks %v; want unconfirmed, Employee unchanged, Finance new, Approver removed", o.State, marks)
	}
}

func TestConfirmAddresses_OnlyOnceAWebAppIsDeployed(t *testing.T) {
	f := newFixture(t, true)
	key := identity.SetupKey{OrgID: org, ProjectID: project, Environment: env}
	if resp := f.as().Post(base+"/addresses/confirmation?environment="+env, `{"revision":"x"}`); resp.Code != 409 {
		t.Fatalf("confirm before a deploy = %d, want 409", resp.Code)
	}
	addresses := idpobjects.Addresses{TryItCallback: tryIt, WebApps: []idpobjects.WebApp{{Component: "web", Dependency: "company-sso", Callback: "https://web/callback", SignOut: "https://web"}}}
	if err := f.setups.RecordAddresses(context.Background(), key, addresses); err != nil {
		t.Fatal(err)
	}
	a := view(t, f.as().Get(base+"?environment="+env).Body.String()).Addresses
	if a.State != gen.IdpAddressesStateUnconfirmed || len(a.WebApps) != 1 {
		t.Fatalf("addresses = %+v, want one web app waiting", a)
	}
	resp := f.as().Post(base+"/addresses/confirmation?environment="+env, `{"revision":"`+a.Revision+`"}`)
	if resp.Code != 200 || view(t, resp.Body.String()).Addresses.State != gen.IdpAddressesStateConfirmed {
		t.Fatalf("confirm = %d %s", resp.Code, resp.Body)
	}
	if f.waker.addresses != 1 {
		t.Fatalf("waker called %d times, want once", f.waker.addresses)
	}
}

func TestPut_SavedButNotPassedOnIsABadGateway(t *testing.T) {
	f := newFixture(t, true)
	f.waker.err = errors.New("gate unreachable")
	rev := f.record(t, list())
	resp := f.as().Put(base+"/objects?environment="+env, submission(rev, "pw"))
	if resp.Code != 502 {
		t.Fatalf("PUT = %d %s, want 502", resp.Code, resp.Body)
	}
	// Submitting again retries; what was stored is kept.
	f.waker.err = nil
	if resp := f.as().Put(base+"/objects?environment="+env, submission(rev, "")); resp.Code != 200 {
		t.Fatalf("retry = %d %s", resp.Code, resp.Body)
	}
}

// writeTarget answers every project's write target as the fixture's env.
type writeTarget struct{}

func (writeTarget) Resolve(context.Context, string, string) (string, error) { return env, nil }

func TestGet_NoEnvironmentMeansTheProjectsFirst(t *testing.T) {
	f := newFixture(t, true)
	f.record(t, list())
	v := view(t, f.as().Get(base).Body.String())
	if v.Environment != env || v.Objects == nil {
		t.Fatalf("view = %+v, want the write target's list", v)
	}
}

func TestPut_RefusesAClientIDThatCannotBeConfigured(t *testing.T) {
	f := newFixture(t, true)
	rev := f.record(t, list())
	body := strings.Replace(submission(rev, "pw"), `"clientId":"8f2c1a0e"`, `"clientId":"8f2c<1a0e>"`, 1)
	if resp := f.as().Put(base+"/objects?environment="+env, body); resp.Code != 400 || !strings.Contains(resp.Body.String(), "clientIds.company-sso") {
		t.Fatalf("PUT = %d %s, want 400 on the client id", resp.Code, resp.Body)
	}
}

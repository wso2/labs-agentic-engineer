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

package idpobjects

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"testing"

	"github.com/wso2/aep/aep-api/internal/platform/securityspec"
)

func expenseDoc(t *testing.T) *securityspec.Document {
	t.Helper()
	raw, err := os.ReadFile("../securityspec/testdata/expense-tracker.json")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := securityspec.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func roleName(role string) string { return "acme/" + role }

func TestBuild_ListsWhatTheAdminCreates(t *testing.T) {
	list := Build(expenseDoc(t), "acme:", []string{"company-sso"}, roleName)

	if len(list.Clients) != 1 || list.Clients[0].Dependency != "company-sso" {
		t.Fatalf("clients = %+v, want one for company-sso", list.Clients)
	}
	if got, want := list.Clients[0].Scopes[:5], securityspec.OIDCScopes; !reflect.DeepEqual(got, want) {
		t.Errorf("client scopes start %v, want the OIDC scopes %v", got, want)
	}
	if got := list.Clients[0].Scopes[5]; got != "acme:claims:read" {
		t.Errorf("first catalog scope on the client = %q, want it prefixed", got)
	}
	if got := list.Scopes[0]; got.Name != "acme:claims:read" || got.Description != "See own claims" {
		t.Errorf("first scope = %+v, want the prefixed handle with its action's prose", got)
	}
	if got := list.Scopes[len(list.Scopes)-1]; got.Name != "acme:reports:export" {
		t.Errorf("last scope = %+v, want declaration order", got)
	}
	employee := list.Roles[0]
	if employee.Role != "Employee" || employee.SuggestedName != "acme/Employee" ||
		!reflect.DeepEqual(employee.Scopes, []string{"acme:claims:read", "acme:claims:submit"}) ||
		!reflect.DeepEqual(employee.Groups, []string{"Employees"}) {
		t.Errorf("Employee = %+v", employee)
	}
	want := []TestUser{{Role: "Employee", SuggestedUsername: "test-employee"}, {Role: "Approver", SuggestedUsername: "test-approver"}}
	if !reflect.DeepEqual(list.TestUsers, want) {
		t.Errorf("test users = %+v, want one per role %+v", list.TestUsers, want)
	}
}

func TestBuild_WithoutSecurityDocumentListsOnlyTheClients(t *testing.T) {
	list := Build(nil, "acme:", []string{"company-sso"}, roleName)
	if len(list.Clients) != 1 || !reflect.DeepEqual(list.Clients[0].Scopes, securityspec.OIDCScopes) {
		t.Fatalf("clients = %+v, want one asking only for the OIDC scopes", list.Clients)
	}
	if len(list.Scopes)+len(list.Roles)+len(list.TestUsers) != 0 {
		t.Fatalf("list = %+v, want only the client", list)
	}
	if list.Empty() {
		t.Fatal("a list with a client is not empty")
	}
	if !Build(nil, "", nil, roleName).Empty() {
		t.Fatal("a list with nothing in it is empty")
	}
}

func TestRevision_FollowsTheContentOnly(t *testing.T) {
	a := Build(expenseDoc(t), "acme:", []string{"company-sso"}, roleName)
	b := Build(expenseDoc(t), "acme:", []string{"company-sso"}, roleName)
	if Revision(a) != Revision(b) {
		t.Fatal("the same list read twice has two revisions")
	}
	c := Build(expenseDoc(t), "other:", []string{"company-sso"}, roleName)
	if Revision(a) == Revision(c) {
		t.Fatal("a list with other scope names has the same revision")
	}
}

func TestDiff_MarksAgainstTheConfirmedList(t *testing.T) {
	confirmed := List{
		Clients:   []Client{{Dependency: "sso", Scopes: []string{"openid"}}},
		Scopes:    []Scope{{Name: "p:a:read"}, {Name: "p:a:gone"}},
		Roles:     []Role{{Role: "Viewer", Scopes: []string{"p:a:read"}}, {Role: "Deputy"}},
		TestUsers: []TestUser{{Role: "Viewer", SuggestedUsername: "test-viewer"}, {Role: "Deputy", SuggestedUsername: "test-deputy"}},
	}
	current := List{
		Clients:   []Client{{Dependency: "sso", Scopes: []string{"openid", "p:a:read"}}},
		Scopes:    []Scope{{Name: "p:a:read"}, {Name: "p:a:new"}},
		Roles:     []Role{{Role: "Viewer", Scopes: []string{"p:a:read"}}, {Role: "Editor"}},
		TestUsers: []TestUser{{Role: "Viewer", SuggestedUsername: "test-viewer"}, {Role: "Editor", SuggestedUsername: "test-editor"}},
	}
	m := Diff(current, &confirmed)

	check := func(what string, got, want Change) {
		t.Helper()
		if got != want {
			t.Errorf("%s = %q, want %q", what, got, want)
		}
	}
	check("client sso", m.Clients["sso"], Changed)
	check("scope read", m.Scopes["p:a:read"], Unchanged)
	check("scope new", m.Scopes["p:a:new"], New)
	check("role Viewer", m.Roles["Viewer"], Unchanged)
	check("role Editor", m.Roles["Editor"], New)
	check("user Editor", m.TestUsers["Editor"], New)
	if got := fmt.Sprint(m.Removed.Scopes, m.Removed.Roles, m.Removed.TestUsers); got != "[{p:a:gone }] [{Deputy  [] []}] [{Deputy test-deputy}]" {
		t.Errorf("removed = %s", got)
	}
}

func TestDiff_NothingConfirmedMarksNothing(t *testing.T) {
	m := Diff(List{Roles: []Role{{Role: "Viewer"}}}, nil)
	if len(m.Roles) != 0 || len(m.Removed.Roles) != 0 {
		t.Fatalf("marks = %+v, want none: there is no confirmed list to mark against", m)
	}
}

func TestList_RoundTripsThroughJSON(t *testing.T) {
	a := Build(expenseDoc(t), "acme:", []string{"company-sso"}, roleName)
	raw, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	var b List
	if err := json.Unmarshal(raw, &b); err != nil {
		t.Fatal(err)
	}
	if Revision(a) != Revision(b) {
		t.Fatal("a stored list reads back with another revision")
	}
}

func TestAddresses_ANewWebAppIsANewRevisionMarkedNew(t *testing.T) {
	web := WebApp{Component: "web", Dependency: "sso", Callback: "https://web/callback", SignOut: "https://web"}
	confirmed := Addresses{WebApps: []WebApp{web}, TryItCallback: "https://tryit/cb"}
	current := Addresses{WebApps: []WebApp{web, {Component: "admin", Dependency: "sso", Callback: "https://admin/callback", SignOut: "https://admin"}}, TryItCallback: "https://tryit/cb"}

	if AddressesRevision(current, nil) == AddressesRevision(confirmed, nil) {
		t.Fatal("addresses with another web app have the same revision")
	}
	if AddressesRevision(confirmed, map[string]string{"sso": "a"}) == AddressesRevision(confirmed, map[string]string{"sso": "b"}) {
		t.Fatal("the same addresses on another client have the same revision")
	}
	marks := DiffAddresses(current, &confirmed)
	if marks["web/sso"] != Unchanged || marks["admin/sso"] != New {
		t.Fatalf("marks = %v, want web unchanged and admin new", marks)
	}
	if len(DiffAddresses(current, nil)) != 0 {
		t.Fatal("with nothing confirmed, nothing is marked")
	}
}

func TestAddresses_WithoutClientsKeepsTheWebAppsOnTheOtherClients(t *testing.T) {
	web := WebApp{Component: "web", Dependency: "sso", Callback: "https://web/callback", SignOut: "https://web"}
	admin := WebApp{Component: "admin", Dependency: "staff-sso", Callback: "https://admin/callback", SignOut: "https://admin"}
	a := Addresses{WebApps: []WebApp{web, admin}, TryItCallback: "https://tryit/cb"}

	kept := a.WithoutClients(map[string]bool{"staff-sso": true})
	if !kept.Confirmed(web, "https://tryit/cb") || kept.Confirmed(admin, "https://tryit/cb") {
		t.Fatalf("kept = %+v, want web confirmed and admin not", kept)
	}
	if len(a.WebApps) != 2 {
		t.Fatal("WithoutClients changed the addresses it was called on")
	}
}

func TestBuild_ATestUserMayNameItsRoleInAnotherCase(t *testing.T) {
	raw, err := os.ReadFile("../securityspec/testdata/expense-tracker.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	// The design declares Employee; its test user references it as employee.
	doc["testUsers"].([]any)[0].(map[string]any)["roles"] = []any{"employee"}
	raw, _ = json.Marshal(doc)
	parsed, err := securityspec.Parse(raw)
	if err != nil {
		t.Fatalf("a lower-case role reference is refused: %v", err)
	}
	list := Build(parsed, "", nil, roleName)
	if len(list.TestUsers) == 0 || list.TestUsers[0].Role != "Employee" || list.TestUsers[0].SuggestedUsername != "test-employee" {
		t.Fatalf("test users = %+v, want Employee's own login, declared name kept", list.TestUsers)
	}
}

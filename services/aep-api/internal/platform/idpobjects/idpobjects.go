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

// Package idpobjects is the list of objects a project's design needs on an
// environment IdP that its admin runs (`environment.idp.objects: imported`):
// the sign-in clients and the scopes they ask for, the scopes, the roles and
// one test user per role. The admin creates them; AE only shows the list
// (Sign-in setup, #1007) and waits until a person hands back what was made.
//
// It is pure: the design's security document, the install's scope prefix, the
// design's sign-in dependencies and the rule that names a role on the IdP go in,
// and the list, its revision and its marks against the confirmed list come out.
package idpobjects

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"slices"
	"strings"

	"github.com/wso2/aep/aep-api/internal/platform/securityspec"
)

// List is what the admin creates, in the design's order.
type List struct {
	Clients   []Client   `json:"clients"`
	Scopes    []Scope    `json:"scopes"`
	Roles     []Role     `json:"roles"`
	TestUsers []TestUser `json:"testUsers"`
}

// Client is one sign-in client, for one sign-in dependency of the design.
type Client struct {
	Dependency string   `json:"dependency"`
	Scopes     []string `json:"scopes"`
}

// Scope is one scope, named as the IdP names it (securityspec.ScopeName).
type Scope struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// Role is one role: its name in the design, a name for it on the IdP, the
// scopes it grants and the groups that hold it.
type Role struct {
	Role          string   `json:"role"`
	SuggestedName string   `json:"suggestedName"`
	Scopes        []string `json:"scopes"`
	Groups        []string `json:"groups"`
}

// TestUser is the test user of one user role, so validation can sign in as it.
type TestUser struct {
	Role              string `json:"role"`
	SuggestedUsername string `json:"suggestedUsername"`
}

// HasClient reports whether the list has a sign-in client for dependency.
func (l List) HasClient(dependency string) bool {
	for _, c := range l.Clients {
		if c.Dependency == dependency {
			return true
		}
	}
	return false
}

// Empty reports a list with nothing for the admin to create.
func (l List) Empty() bool {
	return len(l.Clients)+len(l.Scopes)+len(l.Roles)+len(l.TestUsers) == 0
}

// Build lists what the design needs on the IdP. doc is nil for a design with
// no security document: its sign-in clients still need creating.
func Build(doc *securityspec.Document, scopePrefix string, signInDeps []string, roleName func(string) string) List {
	clientScopes := slices.Clone(securityspec.OIDCScopes)
	list := List{}
	if doc != nil {
		plan := securityspec.Plan(doc)
		for _, resource := range plan.Catalog {
			for _, action := range resource.Actions {
				name := securityspec.ScopeName(scopePrefix, resource.Handle+":"+action.Handle)
				description := action.Description
				if description == "" {
					description = resource.Description
				}
				list.Scopes = append(list.Scopes, Scope{Name: name, Description: description})
				clientScopes = append(clientScopes, name)
			}
		}
		for _, role := range plan.Roles {
			scopes := make([]string, 0, len(plan.Grants[role.Name]))
			for _, handle := range plan.Grants[role.Name] {
				scopes = append(scopes, securityspec.ScopeName(scopePrefix, handle))
			}
			list.Roles = append(list.Roles, Role{
				Role:          role.Name,
				SuggestedName: roleName(role.Name),
				Scopes:        scopes,
				Groups:        append([]string{}, role.AssignTo...),
			})
			if role.RoleKind() != securityspec.KindUser {
				continue
			}
			if user := firstHolder(plan.Users, role.Name); user != "" {
				list.TestUsers = append(list.TestUsers, TestUser{Role: role.Name, SuggestedUsername: user})
			}
		}
	}
	for _, dep := range signInDeps {
		list.Clients = append(list.Clients, Client{Dependency: dep, Scopes: clientScopes})
	}
	return list
}

// firstHolder is the first planned account that holds role: the plan puts the
// design's own test users first, then the ones the platform supplies.
func firstHolder(users []securityspec.PlannedUser, role string) string {
	for _, u := range users {
		for _, r := range u.Roles {
			// A design may reference a role in another case than it declares
			// it, as securityspec.Plan allows.
			if strings.EqualFold(r, role) {
				return u.Username
			}
		}
	}
	return ""
}

// Revision is the list's fingerprint. It follows the content only, so the same
// list built for the next version keeps its revision, and stays confirmed. An
// empty list has none: a version that needs nothing on the IdP has nothing to
// confirm.
func Revision(l List) string {
	if l.Empty() {
		return ""
	}
	return fingerprint(l)
}

// ClientIDConfig is the sign-in resource type's environment config that takes
// the client id the admin created (deployments/.../idp-app/resourcetype.yaml).
const ClientIDConfig = "clientId"

// Addresses is what the admin adds to the sign-in clients once web apps are
// deployed: each web app's sign-in callback and sign-out return, and the Try it
// callback every client carries.
type Addresses struct {
	WebApps       []WebApp `json:"webApps"`
	TryItCallback string   `json:"tryItCallback,omitempty"`
}

// WebApp is one deployed web app's addresses on one sign-in client.
type WebApp struct {
	Component  string `json:"component"`
	Dependency string `json:"dependency"`
	Callback   string `json:"callback"`
	SignOut    string `json:"signOut"`
}

// Key names a web app's entry: one web app may use two sign-in clients.
func (w WebApp) Key() string { return w.Component + "/" + w.Dependency }

// Confirmed reports whether a person confirmed this web app's addresses as
// they stand: the confirmed addresses hold the same entry and the same Try it
// callback.
func (a *Addresses) Confirmed(w WebApp, tryItCallback string) bool {
	if a == nil || a.TryItCallback != tryItCallback {
		return false
	}
	for _, c := range a.WebApps {
		if c == w {
			return true
		}
	}
	return false
}

// WithoutClients is the addresses less the web apps on the given sign-in
// clients (by dependency): a client whose id changed is another client, and
// its web apps' addresses are not on it yet.
func (a Addresses) WithoutClients(deps map[string]bool) Addresses {
	kept := Addresses{TryItCallback: a.TryItCallback}
	for _, w := range a.WebApps {
		if !deps[w.Dependency] {
			kept.WebApps = append(kept.WebApps, w)
		}
	}
	return kept
}

// AddressesRevision is the addresses' fingerprint on the clients they are
// added to: a new address (another web app, a changed origin) or another
// client id is one the person has not confirmed yet.
func AddressesRevision(a Addresses, clientIDs map[string]string) string {
	return fingerprint(struct {
		Addresses Addresses         `json:"addresses"`
		ClientIDs map[string]string `json:"clientIds"`
	}{a, clientIDs})
}

// DiffAddresses marks each web app against the confirmed addresses, keyed by
// WebApp.Key; empty when nothing was confirmed.
func DiffAddresses(current Addresses, confirmed *Addresses) map[string]Change {
	marks := map[string]Change{}
	if confirmed != nil {
		mark(current.WebApps, confirmed.WebApps, WebApp.Key, marks)
	}
	return marks
}

func fingerprint(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		// Lists and addresses hold only strings and slices of them.
		panic("idpobjects: marshal: " + err.Error())
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// Change is how an item differs from the confirmed list.
type Change string

const (
	New       Change = "new"
	Changed   Change = "changed"
	Unchanged Change = "unchanged"
	Removed   Change = "removed"
)

// Marks is each item of a list marked against the confirmed one, keyed by the
// item's name, and the confirmed items the list no longer has.
type Marks struct {
	Clients   map[string]Change
	Scopes    map[string]Change
	Roles     map[string]Change
	TestUsers map[string]Change
	Removed   List
}

// Diff marks current against confirmed. With nothing confirmed there is
// nothing to mark against, and every map is empty.
func Diff(current List, confirmed *List) Marks {
	m := Marks{
		Clients:   map[string]Change{},
		Scopes:    map[string]Change{},
		Roles:     map[string]Change{},
		TestUsers: map[string]Change{},
	}
	if confirmed == nil {
		return m
	}
	m.Removed.Clients = mark(current.Clients, confirmed.Clients, func(c Client) string { return c.Dependency }, m.Clients)
	m.Removed.Scopes = mark(current.Scopes, confirmed.Scopes, func(s Scope) string { return s.Name }, m.Scopes)
	m.Removed.Roles = mark(current.Roles, confirmed.Roles, func(r Role) string { return r.Role }, m.Roles)
	m.Removed.TestUsers = mark(current.TestUsers, confirmed.TestUsers, func(u TestUser) string { return u.Role }, m.TestUsers)
	return m
}

// mark fills marks for current's items and answers confirmed's items that
// current no longer has.
func mark[T any](current, confirmed []T, key func(T) string, marks map[string]Change) []T {
	before := make(map[string]T, len(confirmed))
	for _, item := range confirmed {
		before[key(item)] = item
	}
	seen := make(map[string]bool, len(current))
	for _, item := range current {
		k := key(item)
		seen[k] = true
		switch old, ok := before[k]; {
		case !ok:
			marks[k] = New
		case reflect.DeepEqual(old, item):
			marks[k] = Unchanged
		default:
			marks[k] = Changed
		}
	}
	var removed []T
	for _, item := range confirmed {
		if !seen[key(item)] {
			removed = append(removed, item)
		}
	}
	return removed
}

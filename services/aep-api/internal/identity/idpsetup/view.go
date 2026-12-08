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

package idpsetup

import (
	"github.com/wso2/aep/aep-api/internal/gen"
	"github.com/wso2/aep/aep-api/internal/identity"
	"github.com/wso2/aep/aep-api/internal/platform/idpobjects"
)

// toView projects a setup onto the wire: the list with each item marked
// against the confirmed one (and the confirmed items it no longer has, marked
// removed), what was entered, and the addresses.
func toView(environment string, v identity.SetupView, tryItCallback string) gen.IdpSetupView {
	out := gen.IdpSetupView{Applies: true, Environment: environment, Addresses: notDeployed(tryItCallback)}
	s := v.Setup
	if s == nil {
		return out
	}
	if s.ObjectsRevision != "" {
		out.Objects = objectsView(s, v.Logins)
	}
	if s.Addresses != nil && len(s.Addresses.WebApps) > 0 {
		out.Addresses = addressesView(s)
	}
	return out
}

func notDeployed(tryItCallback string) *gen.IdpAddresses {
	return &gen.IdpAddresses{State: gen.IdpAddressesStateNotDeployed, WebApps: []gen.IdpWebAppAddresses{}, TryItCallback: tryItCallback}
}

func objectsView(s *identity.IdpSetup, logins map[string]identity.LoginState) *gen.IdpObjects {
	m := idpobjects.Diff(s.Objects, s.ConfirmedObjects)
	o := &gen.IdpObjects{
		Version:     s.ObjectsVersion,
		Revision:    s.ObjectsRevision,
		State:       gen.IdpObjectsStateUnconfirmed,
		ConfirmedAt: s.ObjectsConfirmedAt,
		ConfirmedBy: s.ObjectsConfirmedBy,
		Clients:     []gen.IdpClient{},
		Scopes:      []gen.IdpScope{},
		Roles:       []gen.IdpRole{},
		TestUsers:   []gen.IdpTestUser{},
	}
	if s.ObjectsConfirmed() {
		o.State = gen.IdpObjectsStateConfirmed
	}
	client := func(c idpobjects.Client, change idpobjects.Change) gen.IdpClient {
		return gen.IdpClient{Dependency: c.Dependency, Scopes: nonNil(c.Scopes), ClientID: s.ClientIDs[c.Dependency], Change: gen.IdpChange(change)}
	}
	for _, c := range s.Objects.Clients {
		o.Clients = append(o.Clients, client(c, m.Clients[c.Dependency]))
	}
	for _, c := range m.Removed.Clients {
		o.Clients = append(o.Clients, client(c, idpobjects.Removed))
	}
	scope := func(sc idpobjects.Scope, change idpobjects.Change) gen.IdpScope {
		return gen.IdpScope{Name: sc.Name, Description: sc.Description, Change: gen.IdpChange(change)}
	}
	for _, sc := range s.Objects.Scopes {
		o.Scopes = append(o.Scopes, scope(sc, m.Scopes[sc.Name]))
	}
	for _, sc := range m.Removed.Scopes {
		o.Scopes = append(o.Scopes, scope(sc, idpobjects.Removed))
	}
	role := func(r idpobjects.Role, change idpobjects.Change) gen.IdpRole {
		return gen.IdpRole{Role: r.Role, SuggestedName: r.SuggestedName, Scopes: nonNil(r.Scopes), Groups: nonNil(r.Groups), Change: gen.IdpChange(change)}
	}
	for _, r := range s.Objects.Roles {
		o.Roles = append(o.Roles, role(r, m.Roles[r.Role]))
	}
	for _, r := range m.Removed.Roles {
		o.Roles = append(o.Roles, role(r, idpobjects.Removed))
	}
	user := func(u idpobjects.TestUser, change idpobjects.Change) gen.IdpTestUser {
		login := logins[u.Role]
		return gen.IdpTestUser{Role: u.Role, SuggestedUsername: u.SuggestedUsername, Username: login.Username, PasswordStored: login.PasswordStored, Change: gen.IdpChange(change)}
	}
	for _, u := range s.Objects.TestUsers {
		o.TestUsers = append(o.TestUsers, user(u, m.TestUsers[u.Role]))
	}
	for _, u := range m.Removed.TestUsers {
		o.TestUsers = append(o.TestUsers, user(u, idpobjects.Removed))
	}
	return o
}

func addressesView(s *identity.IdpSetup) *gen.IdpAddresses {
	marks := idpobjects.DiffAddresses(*s.Addresses, s.ConfirmedAddresses)
	a := &gen.IdpAddresses{
		Revision:      s.AddressesRevision,
		State:         gen.IdpAddressesStateUnconfirmed,
		TryItCallback: s.Addresses.TryItCallback,
		WebApps:       make([]gen.IdpWebAppAddresses, 0, len(s.Addresses.WebApps)),
		ConfirmedAt:   s.AddressesConfirmedAt,
		ConfirmedBy:   s.AddressesConfirmedBy,
	}
	if s.AddressesConfirmed() {
		a.State = gen.IdpAddressesStateConfirmed
	}
	for _, w := range s.Addresses.WebApps {
		a.WebApps = append(a.WebApps, gen.IdpWebAppAddresses{
			Component: w.Component, Dependency: w.Dependency, Callback: w.Callback, SignOut: w.SignOut,
			Change: gen.IdpChange(marks[w.Key()]),
		})
	}
	return a
}

func nonNil(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

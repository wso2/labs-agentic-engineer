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

// idp_setup_wait.go — the deploy pass under an environment IdP its admin runs
// (`environment.idp.objects: imported`, Sign-in setup #1007).
//
// The admin keeps the sign-in client, so AE cannot put a web app's addresses
// on it. The pass records them for Sign-in setup to show, and holds a web app
// that is otherwise up until a person confirms they are on the client
// (delivery.ComponentDeploy.AwaitingIdpAddresses, which the deploy stage parks
// on). It also sets the entered client id on each sign-in binding on every
// pass, which repairs it after a re-provision rewrites the binding's configs.

import (
	"context"
	"log/slog"
	"sort"

	"github.com/wso2/aep/aep-api/internal/delivery"
	"github.com/wso2/aep/aep-api/internal/platform/idpobjects"
)

// IdpAddressBook is Sign-in setup's record as the deploy pass reads and writes
// it. Set only when the environment IdP is its admin's.
type IdpAddressBook interface {
	// ClientIDs is the client id a person entered per sign-in dependency.
	ClientIDs(ctx context.Context, orgID, projectID, environment string) (map[string]string, error)
	// RecordAddresses stores the web apps' addresses and answers whether a
	// person confirmed them as they stand.
	RecordAddresses(ctx context.Context, orgID, projectID, environment string, addresses idpobjects.Addresses) (confirmed bool, err error)
}

// SetIdpAddressBook wires Sign-in setup's record. Nil (the default) means AE
// administers the environment IdP, and the pass behaves as it always has.
func (s *DeploymentService) SetIdpAddressBook(book IdpAddressBook) {
	if s != nil {
		s.idpAddresses = book
	}
}

// idpSetupState is what one pass knows of Sign-in setup.
type idpSetupState struct {
	// clientIDs is the entered client id per sign-in dependency.
	clientIDs map[string]string
	// addressesConfirmed says a person confirmed the web apps' addresses as
	// this pass reads them.
	addressesConfirmed bool
}

// readIdpSetup records the pass's addresses and reads what was entered. The
// addresses are recorded only once every web app has an address: a partial
// list would ask a person to confirm what is about to change.
func (s *DeploymentService) readIdpSetup(ctx context.Context, orgID, projectID string, pass *idpAppPass) error {
	if s.idpAddresses == nil || pass == nil {
		return nil
	}
	ids, err := s.idpAddresses.ClientIDs(ctx, orgID, projectID, pass.environment)
	if err != nil {
		return err
	}
	pass.idp = &idpSetupState{clientIDs: ids}
	addresses, complete := pass.addresses(s.tryItCallbackURL)
	if !complete {
		return nil
	}
	confirmed, err := s.idpAddresses.RecordAddresses(ctx, orgID, projectID, pass.environment, addresses)
	if err != nil {
		return err
	}
	pass.idp.addressesConfirmed = confirmed
	return nil
}

// addresses is every web app's addresses on every sign-in client it uses, in a
// stable order, and whether every one of them has resolved.
func (p *idpAppPass) addresses(tryItCallback string) (idpobjects.Addresses, bool) {
	out := idpobjects.Addresses{TryItCallback: tryItCallback}
	complete := true
	for i := range p.deps {
		dep := &p.deps[i]
		components := make([]string, 0, len(dep.declaredBy))
		for component := range dep.declaredBy {
			components = append(components, component)
		}
		sort.Strings(components)
		for _, component := range components {
			callback := dep.byComponent[component]
			if callback == "" {
				complete = false
				continue
			}
			out.WebApps = append(out.WebApps, idpobjects.WebApp{
				Component: component, Dependency: dep.name,
				Callback: callback, SignOut: callback[:len(callback)-len(dep.marker.Path)],
			})
		}
	}
	sort.SliceStable(out.WebApps, func(i, j int) bool { return out.WebApps[i].Key() < out.WebApps[j].Key() })
	return out, complete && len(out.WebApps) > 0
}

// clientIDConfig is the sign-in resource type's environment config that takes
// the admin's client id.
const clientIDConfig = "clientId"

// withClientID adds the entered client id to a sign-in binding's patch.
func (p *idpAppPass) withClientID(dependency string, configs map[string]string) map[string]string {
	if p.idp == nil {
		return configs
	}
	if id := p.idp.clientIDs[dependency]; id != "" {
		configs[clientIDConfig] = id
	}
	return configs
}

// holdForClientID is the hold a web app gets when its sign-in client has no id
// entered yet: the person's step, not a registration AE is still making.
func (p *idpAppPass) holdForClientID(dependency string) string {
	if p.idp == nil || p.idp.clientIDs[dependency] != "" {
		return ""
	}
	return "waiting: the client id of the sign-in client for " + dependency +
		" is entered on Sign-in setup, after the IdP's admin creates it"
}

// awaitAddresses holds a web app that is otherwise up until a person confirms
// its addresses are on the admin's sign-in client.
func (p *idpAppPass) awaitAddresses(ctx context.Context, componentName string, st *delivery.ComponentDeploy) {
	if p.idp == nil || p.idp.addressesConfirmed {
		return
	}
	st.Ready = false
	st.AwaitingIdpAddresses = true
	st.Reason = "waiting: a person confirms on Sign-in setup that this web app's addresses are on the sign-in client"
	slog.InfoContext(ctx, "deployment: holding for the web app's addresses to be confirmed", "component", componentName)
}

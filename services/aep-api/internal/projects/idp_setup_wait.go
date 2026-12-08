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
// it: the entered client ids, and the web apps' addresses. Set only when the
// environment IdP is its admin's.
type IdpAddressBook interface {
	// ClientIDs is the client id a person entered per sign-in dependency.
	ClientIDs(ctx context.Context, orgID, projectID, environment string) (map[string]string, error)
	// RecordAddresses stores the web apps' addresses and answers the addresses
	// as a person last confirmed them (nil when never).
	RecordAddresses(ctx context.Context, orgID, projectID, environment string, addresses idpobjects.Addresses) (confirmed *idpobjects.Addresses, err error)
}

// SetIdpAddressBook wires Sign-in setup's record. Nil (the default) means AE
// administers the environment IdP, and the pass behaves as it always has.
func (s *DeploymentService) SetIdpAddressBook(book IdpAddressBook) {
	if s != nil {
		s.idpAddresses = book
	}
}

// signInSetup is what one pass knows of Sign-in setup.
type signInSetup struct {
	// clientIDs is the entered client id per sign-in dependency.
	clientIDs map[string]string
	// confirmed is the addresses as a person last confirmed them; nil when
	// never.
	confirmed *idpobjects.Addresses
	// tryItCallback is the Try it callback the addresses carry.
	tryItCallback string
}

// readIdpSetup records the addresses of every web app that has one, and reads
// what was entered and confirmed. A web app still without an address is
// recorded once it has one: each is confirmed on its own, so one still rolling
// out does not hold another.
//
// With no sign-in web app left (pass is nil: the last one was withdrawn), the
// empty list is recorded, so the card leaves it.
func (s *DeploymentService) readIdpSetup(ctx context.Context, orgID, projectID, environment string, pass *idpAppPass) error {
	if s.idpAddresses == nil {
		return nil
	}
	if pass == nil {
		_, err := s.idpAddresses.RecordAddresses(ctx, orgID, projectID, environment, idpobjects.Addresses{TryItCallback: s.tryItCallbackURL})
		return err
	}
	ids, err := s.idpAddresses.ClientIDs(ctx, orgID, projectID, pass.environment)
	if err != nil {
		return err
	}
	pass.signIn = &signInSetup{clientIDs: ids, tryItCallback: s.tryItCallbackURL}
	// Recorded even with no web app: one that was withdrawn must leave the
	// card, which then reads "not deployed".
	addresses := pass.addresses(s.tryItCallbackURL)
	confirmed, err := s.idpAddresses.RecordAddresses(ctx, orgID, projectID, pass.environment, addresses)
	if err != nil {
		return err
	}
	pass.signIn.confirmed = confirmed
	return nil
}

// addresses is the addresses of every web app that has one, on every sign-in
// client it uses, in a stable order.
func (p *idpAppPass) addresses(tryItCallback string) idpobjects.Addresses {
	out := idpobjects.Addresses{TryItCallback: tryItCallback}
	for i := range p.deps {
		for _, w := range p.deps[i].webApps() {
			out.WebApps = append(out.WebApps, w)
		}
	}
	sort.SliceStable(out.WebApps, func(i, j int) bool { return out.WebApps[i].Key() < out.WebApps[j].Key() })
	return out
}

// webApps is the addresses of each web app that uses this dependency and has
// an address.
func (d *consumerDep) webApps() []idpobjects.WebApp {
	out := make([]idpobjects.WebApp, 0, len(d.byComponent))
	for component, callback := range d.byComponent {
		out = append(out, idpobjects.WebApp{
			Component: component, Dependency: d.name, Callback: callback, SignOut: d.origins[component],
		})
	}
	return out
}

// withClientID adds the entered client id to a sign-in binding's patch. The
// deploy pass sets it on every poll because a re-provision rewrites the
// binding's configs while a run deploys; provisioning's readiness watcher sets
// it before the first deploy, while the binding is still provisioning.
func (p *idpAppPass) withClientID(dependency string, configs map[string]string) map[string]string {
	if p.signIn == nil {
		return configs
	}
	if id := p.signIn.clientIDs[dependency]; id != "" {
		configs[idpobjects.ClientIDConfig] = id
	}
	return configs
}

// holdForClientID is the hold a web app gets when its sign-in client has no id
// entered yet: the person's step, not a registration AE is still making.
func (p *idpAppPass) holdForClientID(dependency string) string {
	if p.signIn == nil || p.signIn.clientIDs[dependency] != "" {
		return ""
	}
	return "waiting: the client id of the sign-in client for " + dependency +
		" is entered on Sign-in setup, after the IdP's admin creates it"
}

// applyAddressesWait holds a web app that is up and answers until a person
// confirms its addresses on each sign-in client it uses: one whose addresses
// are new or changed since they were last confirmed.
func (p *idpAppPass) applyAddressesWait(ctx context.Context, componentName string, st *delivery.ComponentDeploy) {
	if p == nil || p.signIn == nil || st == nil || !st.Ready || st.Failed {
		return
	}
	for i := range p.deps {
		dep := &p.deps[i]
		callback := dep.byComponent[componentName]
		if callback == "" {
			continue
		}
		w := idpobjects.WebApp{Component: componentName, Dependency: dep.name, Callback: callback, SignOut: dep.origins[componentName]}
		if p.signIn.confirmed.Confirmed(w, p.signIn.tryItCallback) {
			continue
		}
		st.Ready = false
		st.AwaitingIdpAddresses = true
		st.Reason = "waiting: a person confirms on Sign-in setup that this web app's addresses are on the sign-in client"
		slog.InfoContext(ctx, "deployment: holding for the web app's addresses to be confirmed", "component", componentName)
		return
	}
}

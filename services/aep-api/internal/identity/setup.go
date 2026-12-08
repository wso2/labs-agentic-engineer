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

package identity

// setup.go — Sign-in setup (#1007): what a person hands AE when the
// environment's IdP is its admin's (`environment.idp.objects: imported`).
//
// A build lists what the admin must create (provisioning records it through
// SetupStore.RecordObjects) and waits; a person enters the client ids and one
// login per role here and confirms, and the build goes on (SetupWaker). After a
// web app's first deploy the build waits again, until the person confirms its
// addresses are on the client.
//
// The logins are test users like the ones AE creates: sealed passwords in
// test_users, the project's references in test_user_refs. What tells them
// apart is that AE holds no directory account for them (an empty
// ThunderUserID), so nothing here ever calls the IdP.

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/wso2/aep/aep-api/internal/platform/idpobjects"
)

// SetupWaker tells the rest of the platform that a person handed something
// over: the build waiting on it can go on.
//
// ADAPTER: internal/app maps it onto provisioning (publish the logins on the
// roles gate, set the client ids on the sign-in bindings) and the run
// supervisor (wake the waiting runs).
type SetupWaker interface {
	ObjectsConfirmed(ctx context.Context, orgID, projectID string) error
	AddressesConfirmed(ctx context.Context, orgID, projectID string) error
}

// SetupService serves Sign-in setup.
type SetupService struct {
	setups SetupStore
	users  Store
	// targets names a project's write target: the environment a build lists
	// for, and the one a request that names none means.
	targets WriteTargets
	// imported is the install's `environment.idp.objects: imported`. Under
	// `thunder` AE administers the IdP and there is nothing to set up.
	imported bool
	// tryItCallback is the Try it app's callback, which every client carries.
	tryItCallback string
	waker         SetupWaker
	now           func() time.Time
}

// WriteTargets names a project's write target environment.
type WriteTargets interface {
	Resolve(ctx context.Context, orgID, projectID string) (string, error)
}

// NewSetupService builds the service.
func NewSetupService(setups SetupStore, users Store, targets WriteTargets, imported bool, tryItCallback string, waker SetupWaker) *SetupService {
	return &SetupService{setups: setups, users: users, targets: targets, imported: imported, tryItCallback: tryItCallback, waker: waker, now: time.Now}
}

// Environment is the environment a request means: the one it names, or the
// project's write target (its first environment, the one a build lists for).
func (s *SetupService) Environment(ctx context.Context, orgID, projectID, named string) (string, error) {
	if named = strings.TrimSpace(named); named != "" || s.targets == nil {
		return named, nil
	}
	return s.targets.Resolve(ctx, orgID, projectID)
}

// Enabled reports whether the service can be served at all.
func (s *SetupService) Enabled() bool { return s != nil && s.setups != nil && s.users != nil }

// IdpImported reports whether this install's environment IdP is its admin's,
// which is the only install Sign-in setup applies to.
func (s *SetupService) IdpImported() bool { return s.imported }

// TryItCallback is the Try it app's callback.
func (s *SetupService) TryItCallback() string { return s.tryItCallback }

// LoginState is what AE holds for one role's login. The password itself never
// leaves the store here.
type LoginState struct {
	Username       string
	PasswordStored bool
}

// SetupView is one project's setup on one environment.
type SetupView struct {
	// Setup is nil before any build or deploy recorded anything.
	Setup *IdpSetup
	// Logins is the project's stored login per role.
	Logins map[string]LoginState
}

// View reads the setup.
func (s *SetupService) View(ctx context.Context, key SetupKey) (SetupView, error) {
	setup, err := s.setups.GetSetup(ctx, key)
	if err != nil {
		return SetupView{}, err
	}
	logins, err := s.logins(ctx, key)
	if err != nil {
		return SetupView{}, err
	}
	return SetupView{Setup: setup, Logins: logins}, nil
}

func (s *SetupService) logins(ctx context.Context, key SetupKey) (map[string]LoginState, error) {
	refs, err := s.users.ListProjectRefs(ctx, key.scope(), key.ProjectID)
	if err != nil {
		return nil, err
	}
	out := make(map[string]LoginState, len(refs))
	for _, ref := range refs {
		user, err := s.users.GetTestUser(ctx, key.scope(), ref.Username)
		if err != nil {
			return nil, err
		}
		out[ref.RoleName] = LoginState{Username: ref.Username, PasswordStored: user != nil && user.PasswordSealed != ""}
	}
	return out, nil
}

// ErrNothingListed refuses a submit for a project no build listed objects for.
var ErrNothingListed = errors.New("identity: no build has listed what to set up yet")

// ErrNotDeployed refuses a confirmation before any web app was deployed.
var ErrNotDeployed = errors.New("identity: no web app is deployed yet, so there is no address to confirm")

// FieldError is one refused field of a submit.
type FieldError struct{ Field, Message string }

// InvalidSubmission is a submit refused field by field.
type InvalidSubmission struct{ Fields []FieldError }

func (e *InvalidSubmission) Error() string {
	parts := make([]string, 0, len(e.Fields))
	for _, f := range e.Fields {
		parts = append(parts, f.Field+": "+f.Message)
	}
	return "identity: invalid sign-in setup: " + strings.Join(parts, "; ")
}

// ReleaseError is a submit that was stored but could not be passed on to the
// waiting build. Submitting the same values again retries it.
type ReleaseError struct{ Err error }

func (e *ReleaseError) Error() string {
	return "identity: sign-in setup saved, but not passed on: " + e.Err.Error()
}
func (e *ReleaseError) Unwrap() error { return e.Err }

// SubmitObjectsInput is what a person submits for the objects.
type SubmitObjectsInput struct {
	Revision  string
	ClientIDs map[string]string
	Logins    []Login
	By        string
}

// SubmitObjects stores the client ids and logins and confirms the list, then
// lets the waiting build go on.
func (s *SetupService) SubmitObjects(ctx context.Context, key SetupKey, in SubmitObjectsInput) error {
	setup, err := s.setups.GetSetup(ctx, key)
	if err != nil {
		return err
	}
	if setup == nil || setup.ObjectsRevision == "" {
		return ErrNothingListed
	}
	if setup.ObjectsRevision != in.Revision {
		return ErrStaleRevision
	}
	current, err := s.logins(ctx, key)
	if err != nil {
		return err
	}
	clientIDs, logins, fields := s.check(ctx, key, setup.Objects, in, current)
	if len(fields) > 0 {
		return &InvalidSubmission{Fields: fields}
	}
	if err := s.setups.SubmitObjects(ctx, key, ObjectsSubmission{
		Revision: in.Revision, ClientIDs: clientIDs, Logins: logins, By: in.By, At: s.now().UTC(),
	}); err != nil {
		return err
	}
	if s.waker != nil {
		if err := s.waker.ObjectsConfirmed(ctx, key.OrgID, key.ProjectID); err != nil {
			return &ReleaseError{Err: err}
		}
	}
	return nil
}

// check validates a submit against the list, and answers the client ids and
// logins to store: exactly one per live client and per role's test user.
func (s *SetupService) check(ctx context.Context, key SetupKey, list idpobjects.List, in SubmitObjectsInput, current map[string]LoginState) (map[string]string, []Login, []FieldError) {
	var fields []FieldError
	refuse := func(field, message string) { fields = append(fields, FieldError{Field: field, Message: message}) }

	clientIDs := make(map[string]string, len(list.Clients))
	for _, c := range list.Clients {
		id := strings.TrimSpace(in.ClientIDs[c.Dependency])
		field := "clientIds." + c.Dependency
		switch {
		case id == "":
			refuse(field, "Enter the client id.")
		case !clientIDPattern.MatchString(id):
			refuse(field, "A client id is letters, digits and . _ - : / @, up to 256 of them.")
		default:
			clientIDs[c.Dependency] = id
		}
	}
	for dep := range in.ClientIDs {
		if !list.HasClient(dep) {
			refuse("clientIds."+dep, "The list has no client for this dependency.")
		}
	}

	byRole := make(map[string]Login, len(in.Logins))
	for _, l := range in.Logins {
		if _, dup := byRole[l.Role]; dup {
			refuse("logins."+l.Role, "One login per role.")
		}
		byRole[l.Role] = l
	}
	seen := map[string]string{}
	logins := make([]Login, 0, len(list.TestUsers))
	for _, u := range list.TestUsers {
		l := byRole[u.Role]
		delete(byRole, u.Role)
		username := strings.TrimSpace(l.Username)
		field := "logins." + u.Role
		switch {
		case username == "":
			refuse(field+".username", "Enter the username.")
			continue
		case !cellSafe(username, false):
			refuse(field+".username", "A username has no spaces, backticks or pipes.")
			continue
		}
		if other, dup := seen[username]; dup {
			refuse(field+".username", fmt.Sprintf("%s already uses this login: each role needs its own.", other))
			continue
		}
		seen[username] = u.Role
		if l.Password != "" && !cellSafe(l.Password, true) {
			refuse(field+".password", "A password has no line breaks, backticks or pipes.")
			continue
		}
		existing, err := s.users.GetTestUser(ctx, key.scope(), username)
		if err != nil {
			refuse(field+".username", "Could not read the stored login.")
			continue
		}
		if existing != nil && !existing.Entered() {
			refuse(field+".username", "This is an account AE created on a directory; enter another.")
			continue
		}
		if l.Password == "" && !s.keepsStoredPassword(current, username, existing) {
			refuse(field+".password", "Enter the password.")
			continue
		}
		logins = append(logins, Login{Role: u.Role, Username: username, Password: l.Password})
	}
	for role := range byRole {
		refuse("logins."+role, "The list has no test user for this role.")
	}
	return clientIDs, logins, fields
}

// keepsStoredPassword reports whether a blank password may keep the stored
// one: only for a login THIS project already uses, so no project can publish
// another project's stored password by naming its username.
func (s *SetupService) keepsStoredPassword(current map[string]LoginState, username string, existing *TestUser) bool {
	if existing == nil || existing.PasswordSealed == "" {
		return false
	}
	for _, login := range current {
		if login.Username == username {
			return true
		}
	}
	return false
}

// clientIDPattern is what a client id may hold: it is written into the sign-in
// binding's configuration and published in the logins' trailer.
var clientIDPattern = regexp.MustCompile(`^[A-Za-z0-9._:/@-]{1,256}$`)

// cellSafe reports a value that can sit in a cell of the published logins
// table (provisioning renderTestUserLogins), whose reader is an agent: no
// backtick or pipe, no control character, and no space unless spaces are
// allowed. Every value is a single line.
func cellSafe(v string, spaces bool) bool {
	if len(v) > 256 {
		return false
	}
	for _, r := range v {
		if r == '`' || r == '|' || unicode.IsControl(r) || (!spaces && unicode.IsSpace(r)) {
			return false
		}
	}
	return true
}

// ConfirmAddresses confirms the web apps' addresses at revision, then lets the
// waiting build go on.
func (s *SetupService) ConfirmAddresses(ctx context.Context, key SetupKey, revision, by string) error {
	setup, err := s.setups.GetSetup(ctx, key)
	if err != nil {
		return err
	}
	if setup == nil || setup.Addresses == nil || len(setup.Addresses.WebApps) == 0 {
		return ErrNotDeployed
	}
	if err := s.setups.ConfirmAddresses(ctx, key, revision, by, s.now().UTC()); err != nil {
		return err
	}
	if s.waker != nil {
		if err := s.waker.AddressesConfirmed(ctx, key.OrgID, key.ProjectID); err != nil {
			return &ReleaseError{Err: err}
		}
	}
	return nil
}

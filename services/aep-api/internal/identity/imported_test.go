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

// The ensure and the Security panel when the environment's IdP is its admin's
// (ENVIRONMENT_IDP_OBJECTS=imported, Sign-in setup #1007): nothing is created,
// and the logins are the ones a person entered.

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

// enteredHarness is a harness whose resolver answers as an imported IdP does,
// with a login entered for each given role.
func enteredHarness(t *testing.T, roles []string, entered map[string]string) *harness {
	t.Helper()
	h := newHarness(rolesJSON(t, roles))
	h.targets.err = fmt.Errorf("%s: %w", Scope{OrgID: testOrg, Environment: testEnvironment}, ErrObjectsImported)
	scope := Scope{OrgID: testOrg, Environment: testEnvironment}
	var refs []TestUserRef
	for role, username := range entered {
		if err := h.store.UpsertTestUser(context.Background(), TestUser{OrgID: testOrg, Environment: testEnvironment, Username: username, RoleName: role}, "pw-"+username); err != nil {
			t.Fatal(err)
		}
		refs = append(refs, TestUserRef{Username: username, RoleName: role})
	}
	if err := h.store.ReplaceProjectRefs(context.Background(), scope, testProject, refs); err != nil {
		t.Fatal(err)
	}
	return h
}

func TestEnsureForTag_ImportedPublishesTheEnteredLoginsAndCreatesNothing(t *testing.T) {
	h := enteredHarness(t, []string{"Employee", "Approver"}, map[string]string{"Employee": "jane@acme.example", "Approver": "priya@acme.example"})

	result := h.run(t)

	if !result.Imported || result.Issuer != testIssuer || len(result.Credentials) != 2 {
		t.Fatalf("result = %+v, want two entered logins at the issuer", result)
	}
	if c := result.Credentials[0]; c.Username != "jane@acme.example" || c.Password != "pw-jane@acme.example" || c.Roles[0] != "Employee" {
		t.Errorf("first credential = %+v, want Employee's entered login", c)
	}
	if len(h.dir.groups) != 0 {
		t.Errorf("the directory was written under imported: %v", h.dir.groups)
	}
}

func TestEnsureForTag_ImportedWithoutALoginForARoleFails(t *testing.T) {
	h := enteredHarness(t, []string{"Employee", "Approver"}, map[string]string{"Employee": "jane@acme.example"})
	_, _, err := h.svc.EnsureForTag(context.Background(), testOrg, testProject, testTag)
	if err == nil || errors.Is(err, ErrObjectsImported) {
		t.Fatalf("EnsureForTag = %v, want an error naming the role with no login", err)
	}
}

func TestPanel_AnEnteredLoginIsRotatedOnSignInSetupNotHere(t *testing.T) {
	h := enteredHarness(t, []string{"Employee"}, map[string]string{"Employee": "jane@acme.example"})
	p := NewPanelService(h.targets, h.store)
	if _, err := p.Rotate(context.Background(), testOrg, testProject, "jane@acme.example"); !errors.Is(err, ErrEnteredLogin) {
		t.Fatalf("Rotate = %v, want ErrEnteredLogin", err)
	}
}

type recordingSetups struct {
	SetupStore
	cleared []SetupKey
}

func (r *recordingSetups) ClearObjectsConfirmation(_ context.Context, key SetupKey) error {
	r.cleared = append(r.cleared, key)
	return nil
}

func TestPanel_DeletingAnEnteredLoginForgetsItAndItsConfirmation(t *testing.T) {
	h := enteredHarness(t, []string{"Employee"}, map[string]string{"Employee": "jane@acme.example"})
	p := NewPanelService(h.targets, h.store)
	setups := &recordingSetups{}
	p.SetSetupStore(setups)

	if _, err := p.Delete(context.Background(), testOrg, testProject, "jane@acme.example"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, ok := h.store.user(Scope{OrgID: testOrg, Environment: testEnvironment}, "jane@acme.example"); ok {
		t.Error("the entered login was kept")
	}
	if len(setups.cleared) != 1 || setups.cleared[0].ProjectID != testProject {
		t.Errorf("cleared = %+v, want this project's confirmation cleared", setups.cleared)
	}
}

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

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wso2/aep/aep-api/internal/platform/idpobjects"
	"github.com/wso2/aep/aep-api/internal/platform/secrets"
)

// SetupKey names one project's Sign-in setup on one environment.
type SetupKey struct {
	OrgID, ProjectID, Environment string
}

func (k SetupKey) scope() Scope { return Scope{OrgID: k.OrgID, Environment: k.Environment} }

func (k SetupKey) String() string { return k.OrgID + "/" + k.ProjectID + "@" + k.Environment }

// ErrStaleRevision refuses a submit or a confirmation made against a list or
// addresses that changed since they were read.
var ErrStaleRevision = errors.New("identity: the sign-in setup changed since it was read")

// Login is one role's login as a person submits it. An empty Password keeps
// the stored one.
type Login struct {
	Role, Username, Password string
}

// ObjectsSubmission is what a person hands over for the list at Revision.
type ObjectsSubmission struct {
	Revision  string
	ClientIDs map[string]string
	// Logins is the complete set for the list's live roles: a role the list no
	// longer has gets none, and its login is dropped.
	Logins []Login
	By     string
	At     time.Time
}

// SetupStore persists Sign-in setups. Every write is conditional where a
// person's read could be stale.
type SetupStore interface {
	// GetSetup returns the setup, or nil when no build recorded one.
	GetSetup(ctx context.Context, key SetupKey) (*IdpSetup, error)
	// RecordObjects stores the list a build made, leaving the confirmation and
	// what was entered alone. An empty list has no revision: nothing waits.
	RecordObjects(ctx context.Context, key SetupKey, version string, list idpobjects.List) error
	// SubmitObjects stores the client ids and logins and confirms the list, in
	// one transaction, or answers ErrStaleRevision when the list moved on.
	SubmitObjects(ctx context.Context, key SetupKey, in ObjectsSubmission) error
	// ClearObjectsConfirmation forgets the confirmation, so the next build waits
	// for a person again.
	ClearObjectsConfirmation(ctx context.Context, key SetupKey) error
	// RecordAddresses stores the addresses a deploy pass read.
	RecordAddresses(ctx context.Context, key SetupKey, addresses idpobjects.Addresses) error
	// ConfirmAddresses confirms the addresses at revision, or answers
	// ErrStaleRevision.
	ConfirmAddresses(ctx context.Context, key SetupKey, revision, by string, at time.Time) error
}

// NewSetupStore builds the Sign-in setup store. cipher seals the logins'
// passwords, as NewStore's does.
func NewSetupStore(db *gorm.DB, cipher *secrets.ColumnCipher) SetupStore {
	return &setupStore{store: &store{db: db, cipher: cipher}}
}

type setupStore struct{ *store }

func (s *setupStore) keyed(ctx context.Context, key SetupKey) *gorm.DB {
	return s.db.WithContext(ctx).Model(&IdpSetup{}).
		Where("org_id = ? AND project_id = ? AND environment = ?", key.OrgID, key.ProjectID, key.Environment)
}

func (s *setupStore) GetSetup(ctx context.Context, key SetupKey) (*IdpSetup, error) {
	var row IdpSetup
	err := s.keyed(ctx, key).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get sign-in setup %s: %w", key, err)
	}
	return &row, nil
}

func (s *setupStore) RecordObjects(ctx context.Context, key SetupKey, version string, list idpobjects.List) error {
	row := IdpSetup{
		OrgID: key.OrgID, ProjectID: key.ProjectID, Environment: key.Environment,
		ObjectsVersion: version, ObjectsRevision: idpobjects.Revision(list), Objects: list,
		UpdatedAt: time.Now().UTC(),
	}
	err := s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "org_id"}, {Name: "project_id"}, {Name: "environment"}},
		DoUpdates: clause.AssignmentColumns([]string{"objects_version", "objects_revision", "objects", "updated_at"}),
	}).Create(&row).Error
	if err != nil {
		return fmt.Errorf("record sign-in objects %s: %w", key, err)
	}
	return nil
}

func (s *setupStore) SubmitObjects(ctx context.Context, key SetupKey, in ObjectsSubmission) error {
	scope := key.scope()
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockSignInSetup(tx, scope); err != nil {
			return err
		}
		var previous map[string]string
		var row IdpSetup
		if err := tx.Where("org_id = ? AND project_id = ? AND environment = ?", key.OrgID, key.ProjectID, key.Environment).
			Limit(1).Find(&row).Error; err != nil {
			return fmt.Errorf("read sign-in setup %s: %w", key, err)
		}
		previous = row.ClientIDs
		res := tx.Model(&IdpSetup{}).
			Where("org_id = ? AND project_id = ? AND environment = ? AND objects_revision = ?",
				key.OrgID, key.ProjectID, key.Environment, in.Revision).
			Updates(map[string]any{
				"confirmed_objects_revision": gorm.Expr("objects_revision"),
				"confirmed_objects":          gorm.Expr("objects"),
				"objects_confirmed_at":       in.At,
				"objects_confirmed_by":       in.By,
				"client_ids":                 clientIDsJSON(in.ClientIDs),
				"updated_at":                 in.At,
			})
		if res.Error != nil {
			return fmt.Errorf("confirm sign-in objects %s: %w", key, res.Error)
		}
		if res.RowsAffected == 0 {
			return ErrStaleRevision
		}
		// The addresses' revision covers the client ids, so a confirmation read
		// before a client changed no longer matches. A changed client id is
		// another client: its web apps' addresses are confirmed on it again,
		// and the web apps on the other clients stay confirmed.
		addressUpdates := map[string]any{}
		if row.Addresses != nil {
			addressUpdates["addresses_revision"] = idpobjects.AddressesRevision(*row.Addresses, in.ClientIDs)
		}
		if changed := changedClients(previous, in.ClientIDs); len(changed) > 0 && row.ConfirmedAddresses != nil {
			addressUpdates["confirmed_addresses_revision"] = ""
			addressUpdates["confirmed_addresses"] = confirmedAddressesJSON(row.ConfirmedAddresses.WithoutClients(changed))
		}
		if len(addressUpdates) > 0 {
			if err := tx.Model(&IdpSetup{}).
				Where("org_id = ? AND project_id = ? AND environment = ?", key.OrgID, key.ProjectID, key.Environment).
				Updates(addressUpdates).Error; err != nil {
				return fmt.Errorf("update the addresses' revision %s: %w", key, err)
			}
		}

		var before []TestUserRef
		if err := tx.Where("org_id = ? AND environment = ? AND project_id = ?", key.OrgID, key.Environment, key.ProjectID).
			Find(&before).Error; err != nil {
			return fmt.Errorf("read refs %s: %w", key, err)
		}
		st := &store{db: tx, cipher: s.cipher}
		for _, login := range in.Logins {
			if err := st.writeLogin(ctx, scope, login); err != nil {
				return err
			}
		}
		refs := make([]TestUserRef, 0, len(in.Logins))
		kept := map[string]bool{}
		for _, login := range in.Logins {
			refs = append(refs, TestUserRef{Username: login.Username, RoleName: login.Role})
			kept[login.Username] = true
		}
		if err := st.ReplaceProjectRefs(ctx, scope, key.ProjectID, refs); err != nil {
			return err
		}
		// A login this project no longer uses is AE's record of an account on
		// the admin's IdP: dropped once no other project uses it either.
		for _, ref := range before {
			if kept[ref.Username] {
				continue
			}
			if err := st.dropUnreferencedLogin(ctx, scope, ref.Username); err != nil {
				return err
			}
		}
		return nil
	})
}

// writeLogin stores one entered login: a new account with its sealed password,
// or, when Password is empty, the stored account with only its role refreshed.
func (s *store) writeLogin(ctx context.Context, scope Scope, login Login) error {
	if login.Password == "" {
		res := s.scoped(ctx, scope).Model(&TestUser{}).Where("username = ?", login.Username).
			Update("role_name", login.Role)
		if res.Error != nil {
			return fmt.Errorf("refresh login %q on %s: %w", login.Username, scope, res.Error)
		}
		if res.RowsAffected == 0 {
			return fmt.Errorf("refresh login %q on %s: %w", login.Username, scope, ErrNoPassword)
		}
		return nil
	}
	return s.UpsertTestUser(ctx, TestUser{
		OrgID: scope.OrgID, Environment: scope.Environment,
		Username: login.Username, RoleName: login.Role, CreatedAt: time.Now().UTC(),
	}, login.Password)
}

// dropUnreferencedLogin forgets an entered login no project references any
// more. A login AE created on a directory (it has a directory id) is never
// touched here.
//
// One statement, so a reference another submission commits between a count and
// a delete cannot lose its login.
func (s *store) dropUnreferencedLogin(ctx context.Context, scope Scope, username string) error {
	err := s.scoped(ctx, scope).
		Where("username = ? AND thunder_user_id = ''", username).
		Where("NOT EXISTS (SELECT 1 FROM test_user_refs r WHERE r.org_id = test_users.org_id " +
			"AND r.environment = test_users.environment AND r.username = test_users.username)").
		Delete(&TestUser{}).Error
	if err != nil {
		return fmt.Errorf("drop login %q on %s: %w", username, scope, err)
	}
	return nil
}

// ForgetProjectSignIn forgets a deleted project's Sign-in setup, its
// references, and every login a person entered that no other project
// references any more. Accounts AE created on a directory are left: they are
// shared and additive.
func (s *store) ForgetProjectSignIn(ctx context.Context, scope Scope, projectID string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockSignInSetup(tx, scope); err != nil {
			return err
		}
		if err := tx.Where("org_id = ? AND project_id = ? AND environment = ?", scope.OrgID, projectID, scope.Environment).
			Delete(&IdpSetup{}).Error; err != nil {
			return fmt.Errorf("forget the sign-in setup of %s/%s: %w", scope, projectID, err)
		}
		st := &store{db: tx, cipher: s.cipher}
		var refs []TestUserRef
		if err := tx.Where("org_id = ? AND environment = ? AND project_id = ?", scope.OrgID, scope.Environment, projectID).
			Find(&refs).Error; err != nil {
			return fmt.Errorf("read refs of %s/%s: %w", scope, projectID, err)
		}
		if err := st.ReplaceProjectRefs(ctx, scope, projectID, nil); err != nil {
			return err
		}
		for _, ref := range refs {
			if err := st.dropUnreferencedLogin(ctx, scope, ref.Username); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *setupStore) ClearObjectsConfirmation(ctx context.Context, key SetupKey) error {
	err := s.keyed(ctx, key).Updates(map[string]any{
		"confirmed_objects_revision": "",
		"updated_at":                 time.Now().UTC(),
	}).Error
	if err != nil {
		return fmt.Errorf("clear sign-in confirmation %s: %w", key, err)
	}
	return nil
}

func (s *setupStore) RecordAddresses(ctx context.Context, key SetupKey, addresses idpobjects.Addresses) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Under the lock a submit takes, so the revision is computed on the
		// client ids as they stand.
		if err := lockSignInSetup(tx, key.scope()); err != nil {
			return err
		}
		var current IdpSetup
		if err := tx.Where("org_id = ? AND project_id = ? AND environment = ?", key.OrgID, key.ProjectID, key.Environment).
			Limit(1).Find(&current).Error; err != nil {
			return fmt.Errorf("read sign-in setup %s: %w", key, err)
		}
		row := IdpSetup{
			OrgID: key.OrgID, ProjectID: key.ProjectID, Environment: key.Environment,
			AddressesRevision: idpobjects.AddressesRevision(addresses, current.ClientIDs), Addresses: &addresses,
			UpdatedAt: time.Now().UTC(),
		}
		err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "org_id"}, {Name: "project_id"}, {Name: "environment"}},
			DoUpdates: clause.AssignmentColumns([]string{"addresses_revision", "addresses", "updated_at"}),
		}).Create(&row).Error
		if err != nil {
			return fmt.Errorf("record sign-in addresses %s: %w", key, err)
		}
		return nil
	})
}

func (s *setupStore) ConfirmAddresses(ctx context.Context, key SetupKey, revision, by string, at time.Time) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Under the lock a submit takes: a confirmation that waited for a
		// client id change no longer matches the revision, so it is stale.
		if err := lockSignInSetup(tx, key.scope()); err != nil {
			return err
		}
		res := tx.Model(&IdpSetup{}).
			Where("org_id = ? AND project_id = ? AND environment = ? AND addresses_revision = ?",
				key.OrgID, key.ProjectID, key.Environment, revision).
			Updates(map[string]any{
				"confirmed_addresses_revision": gorm.Expr("addresses_revision"),
				"confirmed_addresses":          gorm.Expr("addresses"),
				"addresses_confirmed_at":       at,
				"addresses_confirmed_by":       by,
				"updated_at":                   at,
			})
		if res.Error != nil {
			return fmt.Errorf("confirm sign-in addresses %s: %w", key, res.Error)
		}
		if res.RowsAffected == 0 {
			return ErrStaleRevision
		}
		return nil
	})
}

// clientIDsJSON writes the client ids through the column's serializer, which a
// map[string]any update would bypass.
func clientIDsJSON(ids map[string]string) any {
	if ids == nil {
		ids = map[string]string{}
	}
	raw, _ := json.Marshal(ids) // a map of strings always marshals
	return gorm.Expr("?::jsonb", string(raw))
}

// changedClients names the sign-in clients whose id was replaced or removed: a
// client id entered for the first time changes no client the addresses were
// confirmed on.
func changedClients(previous, next map[string]string) map[string]bool {
	changed := map[string]bool{}
	for dep, id := range previous {
		if id != "" && next[dep] != id {
			changed[dep] = true
		}
	}
	return changed
}

// confirmedAddressesJSON is the confirmed addresses as a jsonb value, NULL when
// no web app is left confirmed.
func confirmedAddressesJSON(a idpobjects.Addresses) any {
	if len(a.WebApps) == 0 {
		return gorm.Expr("NULL")
	}
	raw, _ := json.Marshal(a) // strings only: always marshals
	return gorm.Expr("?::jsonb", string(raw))
}

// ForgetEnteredLogin forgets a login a person entered, its references, and the
// confirmation of each list it was entered for, in one transaction: the next
// build of each of those projects waits for a person to enter a login again.
// It answers the projects that referenced it.
func (s *store) ForgetEnteredLogin(ctx context.Context, scope Scope, username string) ([]TestUserRef, error) {
	var refs []TestUserRef
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockSignInSetup(tx, scope); err != nil {
			return err
		}
		if err := tx.Where("org_id = ? AND environment = ? AND username = ?", scope.OrgID, scope.Environment, username).
			Find(&refs).Error; err != nil {
			return fmt.Errorf("read refs of %q on %s: %w", username, scope, err)
		}
		for _, ref := range refs {
			if err := tx.Model(&IdpSetup{}).
				Where("org_id = ? AND project_id = ? AND environment = ?", scope.OrgID, ref.ProjectID, scope.Environment).
				Update("confirmed_objects_revision", "").Error; err != nil {
				return fmt.Errorf("clear the confirmation of %s/%s: %w", scope, ref.ProjectID, err)
			}
		}
		return (&store{db: tx, cipher: s.cipher}).DeleteTestUser(ctx, scope, username)
	})
	return refs, err
}

// lockSignInSetup serializes, per (org, environment), the Sign-in setup
// writes that must see each other: a submit, a project's teardown and the
// panel's delete (which add or drop references to entered logins), and the
// recording of addresses (whose revision covers the client ids a submit
// changes). Without it a login could be dropped as unreferenced while another
// transaction adds a reference to it. The lock is held until the transaction
// ends.
func lockSignInSetup(tx *gorm.DB, scope Scope) error {
	if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtext(?))", "sign-in-setup|"+scope.OrgID+"|"+scope.Environment).Error; err != nil {
		return fmt.Errorf("lock the sign-in setup of %s: %w", scope, err)
	}
	return nil
}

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
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wso2/aep/aep-api/internal/platform/secrets"
)

// Store is the persistence surface for the platform's record of the directory
// objects it created on one environment's identity provider.
//
// EVERY accessor takes a Scope, and the scope is a KEY, not a filter. The
// objects are shared — two projects naming the same role mean the same role —
// but only within the (org, environment) whose identity provider holds them: a
// role on `acme/development` and a role of the same name on `acme/staging` are
// two groups on two directories that share nothing, and an account minted on one
// cannot sign in to the other. Reading without the scope would join rows across
// directories that have no relationship at all.
//
// `test_user_refs` carries the project on top of the scope, because a reference
// is the project-scoped statement "this account is this project's login for this
// role" — the only project-scoped row this domain owns, and the one every panel
// mutation is fenced by.
type Store interface {
	// -- roles ----------------------------------------------------------

	// GetRole returns the platform's record of a role on this scope's directory,
	// or nil when the platform did not create it there. A nil result is the
	// ownership answer: the role may well exist on that directory, but it is not
	// ours to modify.
	GetRole(ctx context.Context, scope Scope, name string) (*IdPRole, error)
	// ListRoles returns every role the platform created on this scope's
	// directory, name-ordered.
	ListRoles(ctx context.Context, scope Scope) ([]IdPRole, error)
	// UpsertRole records a role the platform created, or refreshes the cached
	// Thunder group id after a membership edit recreated the group. The row
	// carries its own scope.
	UpsertRole(ctx context.Context, role IdPRole) error

	// -- test users ------------------------------------------------------

	// GetTestUser returns the platform's record of an account on this scope's
	// directory, or nil when the platform does not own it. As with GetRole, nil
	// means hands off.
	GetTestUser(ctx context.Context, scope Scope, username string) (*TestUser, error)
	// UpsertTestUser records an account the platform created. The password is
	// sealed on the way in. The row carries its own scope.
	UpsertTestUser(ctx context.Context, user TestUser, password string) error
	// UpdateTestUserFacts refreshes the directory id and role on an account the
	// platform already owns, and touches NOTHING else — the sealed password
	// above all. Rewriting the whole row instead would mean revealing the
	// password purely to seal it again, which both decrypts a credential for no
	// reason and fails the entire build for an account whose sealed password is
	// missing.
	UpdateTestUserFacts(ctx context.Context, scope Scope, username, thunderUserID, roleName string) error
	// SetTestUserPassword seals and stores a rotated password, stamping
	// rotated_at.
	SetTestUserPassword(ctx context.Context, scope Scope, username, password string) error
	// RevealTestUserPassword opens the sealed password. Every caller is a
	// deliberate disclosure — the gate's publication, or the console's explicit
	// reveal action.
	RevealTestUserPassword(ctx context.Context, scope Scope, username string) (string, error)
	// DeleteTestUser forgets an account and every reference to it.
	DeleteTestUser(ctx context.Context, scope Scope, username string) error
	// ForgetProjectSignIn forgets a deleted project's Sign-in setup and
	// references, and every login a person entered that no project references
	// any more.
	ForgetProjectSignIn(ctx context.Context, scope Scope, projectID string) error
	// ForgetEnteredLogin forgets a login a person entered and clears the
	// confirmation of each list it was entered for, in one transaction. It
	// answers the projects that referenced it.
	ForgetEnteredLogin(ctx context.Context, scope Scope, username string) ([]TestUserRef, error)

	// -- project references ----------------------------------------------

	// ReplaceProjectRefs makes refs the complete set for this project ON THIS
	// SCOPE, in one transaction. The ensure calls it with the plan it just made
	// real, so a role dropped from a design stops being referenced — while the
	// directory object itself stands, per the additive-only rule.
	ReplaceProjectRefs(ctx context.Context, scope Scope, projectID string, refs []TestUserRef) error
	// ListProjectRefs returns this project's references on this scope,
	// role-ordered.
	ListProjectRefs(ctx context.Context, scope Scope, projectID string) ([]TestUserRef, error)
	// ProjectsReferencing returns the projects that reference an account — the
	// console's "referencing projects" column, and the count behind the warning
	// a delete carries.
	//
	// One query answers both, because the scope IS the disclosure boundary: an
	// account exists on exactly one org's environment directory, so every project
	// that can reference it belongs to that org. That was not true while a single
	// identity provider served the cluster, which is why this used to be a
	// name-returning read plus a bare cross-org count.
	ProjectsReferencing(ctx context.Context, scope Scope, username string) ([]TestUserRef, error)

	// -- project-owned directory objects ----------------------------------
	//
	// Everything above this line records a SHARED object and is additive: the
	// platform may create it and may refresh a cached id, but never removes it,
	// because a second project naming it means the same object. Everything below
	// records a PROJECT-OWNED one — the project's resource server and its own
	// `<project>/<Role>` roles — which exactly one project creates, so the
	// ensure may converge the set and a project delete may remove it outright.

	// UpsertResourceServer records the resource server the ensure created or
	// found for a project, or refreshes the identifier and directory id on the
	// row that is already there. The row carries its own scope and project.
	UpsertResourceServer(ctx context.Context, rs IdPResourceServer) error
	// GetResourceServer returns a project's resource server on this scope's
	// directory, or nil when the platform did not create one there. As with
	// GetRole the nil is the ownership answer, not an error.
	GetResourceServer(ctx context.Context, scope Scope, projectID string) (*IdPResourceServer, error)
	// DeleteResourceServer forgets a project's resource server. It is called
	// after the directory objects are gone, by the ensure that dropped them or
	// by a project delete; forgetting a row that is not there is not an error,
	// because a best-effort cleanup re-runs.
	DeleteResourceServer(ctx context.Context, scope Scope, projectID string) error

	// ReplaceRoleBindings makes bindings the complete set of this project's
	// role bindings on this scope, in ONE transaction: rows whose (role, group)
	// the set no longer names are deleted, and the rest are upserted.
	//
	// It converges rather than clearing and re-inserting so a rebuild of the
	// same tag changes nothing a reader can observe — created_at on an unchanged
	// binding stays where it was, which is what lets the console say how long a
	// group has held a role.
	ReplaceRoleBindings(ctx context.Context, scope Scope, projectID string, bindings []IdPRoleBinding) error
	// ListRoleBindings returns a project's role bindings on this scope, ordered
	// by role then group. It is both the console's read and the delete path's
	// worklist, which is why a role assigned to nobody is still a row.
	ListRoleBindings(ctx context.Context, scope Scope, projectID string) ([]IdPRoleBinding, error)
	// CountProjectsBindingGroup counts the DISTINCT projects that assign any
	// role to a group on this scope — the `projects` number beside a group in
	// the directory panel's `list_groups`, and the reason a human can tell a
	// group that is reused from one that is not.
	//
	// The scope fences it for the same reason it fences ProjectsReferencing: a
	// group exists on exactly one environment's directory, so every project that
	// can name it belongs to that scope. An empty group name counts nothing — it
	// is the "assigned to nobody" marker, not a group.
	//
	// The name is compared WITHOUT CASE, like every other group comparison in
	// this domain: the rows carry the directory's spelling and the caller asks
	// with whatever the design authored, and one group must not read as two.
	CountProjectsBindingGroup(ctx context.Context, scope Scope, groupName string) (int, error)
	// CountProjectsBindingGroups is the same count for EVERY group on the scope
	// at once, keyed by the lowercased group name.
	//
	// It exists for the catalog, which asks the question for every group the
	// directory holds: one query beats one round trip per group, and a directory
	// with a few hundred groups makes that the difference between a listing and
	// a stall. A group no project binds is simply absent from the map.
	CountProjectsBindingGroups(ctx context.Context, scope Scope) (map[string]int, error)
	// DeleteRoleBindings forgets every role binding a project owns. Like
	// DeleteResourceServer it is idempotent: deleting nothing is success.
	DeleteRoleBindings(ctx context.Context, scope Scope, projectID string) error
}

// ErrNoPassword is returned when an account's sealed password is absent — a row
// written before the seal, or one whose password was never generated here.
var ErrNoPassword = errors.New("identity: no sealed password for this account")

type store struct {
	db     *gorm.DB
	cipher *secrets.ColumnCipher
}

// NewStore builds the persistence surface. cipher may be nil (the ColumnCipher
// passthrough contract), in which case passwords are stored as written.
func NewStore(db *gorm.DB, cipher *secrets.ColumnCipher) Store {
	return &store{db: db, cipher: cipher}
}

// scoped applies the (org, environment) key to a query. Every accessor below
// starts here, so the key can never be half-applied at one call site.
func (s *store) scoped(ctx context.Context, scope Scope) *gorm.DB {
	return s.db.WithContext(ctx).Where("org_id = ? AND environment = ?", scope.OrgID, scope.Environment)
}

func (s *store) GetRole(ctx context.Context, scope Scope, name string) (*IdPRole, error) {
	var row IdPRole
	// Case-insensitive on the NAME, matching how the rest of the platform
	// compares role names: two names differing only in case are one role. The
	// scope halves are exact — they are identifiers, not prose.
	err := s.scoped(ctx, scope).Where("lower(name) = lower(?)", name).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get role %q on %s: %w", name, scope, err)
	}
	return &row, nil
}

func (s *store) ListRoles(ctx context.Context, scope Scope) ([]IdPRole, error) {
	var rows []IdPRole
	if err := s.scoped(ctx, scope).Order("name").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list roles on %s: %w", scope, err)
	}
	return rows, nil
}

func (s *store) UpsertRole(ctx context.Context, role IdPRole) error {
	err := s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "org_id"}, {Name: "environment"}, {Name: "name"}},
		// created_by_* are NOT updated: they record who first declared the role,
		// and a second project adopting it does not take it over.
		DoUpdates: clause.AssignmentColumns([]string{"thunder_group_id", "updated_at"}),
	}).Create(&role).Error
	if err != nil {
		return fmt.Errorf("upsert role %q on %s: %w", role.Name, role.scope(), err)
	}
	return nil
}

func (s *store) GetTestUser(ctx context.Context, scope Scope, username string) (*TestUser, error) {
	var row TestUser
	err := s.scoped(ctx, scope).Where("username = ?", username).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get test user %q on %s: %w", username, scope, err)
	}
	return &row, nil
}

func (s *store) UpsertTestUser(ctx context.Context, user TestUser, password string) error {
	sealed, err := s.seal(password)
	if err != nil {
		return err
	}
	user.PasswordSealed = sealed
	err = s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "org_id"}, {Name: "environment"}, {Name: "username"}},
		DoUpdates: clause.AssignmentColumns([]string{"thunder_user_id", "role_name", "password_sealed", "email"}),
	}).Create(&user).Error
	if err != nil {
		return fmt.Errorf("upsert test user %q on %s: %w", user.Username, user.scope(), err)
	}
	return nil
}

func (s *store) UpdateTestUserFacts(ctx context.Context, scope Scope, username, thunderUserID, roleName string) error {
	res := s.scoped(ctx, scope).Model(&TestUser{}).Where("username = ?", username).
		Updates(map[string]any{"thunder_user_id": thunderUserID, "role_name": roleName})
	if res.Error != nil {
		return fmt.Errorf("update facts for %q on %s: %w", username, scope, res.Error)
	}
	if res.RowsAffected == 0 {
		return fmt.Errorf("update facts for %q on %s: no such account", username, scope)
	}
	return nil
}

func (s *store) SetTestUserPassword(ctx context.Context, scope Scope, username, password string) error {
	sealed, err := s.seal(password)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	res := s.scoped(ctx, scope).Model(&TestUser{}).Where("username = ?", username).
		Updates(map[string]any{"password_sealed": sealed, "rotated_at": now})
	if res.Error != nil {
		return fmt.Errorf("set password for %q on %s: %w", username, scope, res.Error)
	}
	if res.RowsAffected == 0 {
		return fmt.Errorf("set password for %q on %s: no such account", username, scope)
	}
	return nil
}

func (s *store) RevealTestUserPassword(ctx context.Context, scope Scope, username string) (string, error) {
	row, err := s.GetTestUser(ctx, scope, username)
	if err != nil {
		return "", err
	}
	if row == nil || strings.TrimSpace(row.PasswordSealed) == "" {
		return "", ErrNoPassword
	}
	// Every row was written sealed by this package, so a decrypt failure means
	// the credential-encryption-key changed under us. It is an error: handing
	// the caller the base64 ciphertext AS the password would have the
	// validation runner dutifully type it into a login form.
	plain, err := s.cipher.Open(row.PasswordSealed)
	if err != nil {
		return "", fmt.Errorf("open password for %q on %s: %w", username, scope, err)
	}
	return string(plain), nil
}

func (s *store) DeleteTestUser(ctx context.Context, scope Scope, username string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		where := func() *gorm.DB {
			return tx.Where("org_id = ? AND environment = ? AND username = ?",
				scope.OrgID, scope.Environment, username)
		}
		if err := where().Delete(&TestUserRef{}).Error; err != nil {
			return fmt.Errorf("delete refs for %q on %s: %w", username, scope, err)
		}
		if err := where().Delete(&TestUser{}).Error; err != nil {
			return fmt.Errorf("delete test user %q on %s: %w", username, scope, err)
		}
		return nil
	})
}

func (s *store) ReplaceProjectRefs(ctx context.Context, scope Scope, projectID string, refs []TestUserRef) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("org_id = ? AND environment = ? AND project_id = ?",
			scope.OrgID, scope.Environment, projectID).
			Delete(&TestUserRef{}).Error; err != nil {
			return fmt.Errorf("clear refs for %s/%s: %w", scope, projectID, err)
		}
		if len(refs) == 0 {
			return nil
		}
		now := time.Now().UTC()
		for i := range refs {
			refs[i].OrgID = scope.OrgID
			refs[i].Environment = scope.Environment
			refs[i].ProjectID = projectID
			refs[i].UpdatedAt = now
		}
		if err := tx.Create(&refs).Error; err != nil {
			return fmt.Errorf("write refs for %s/%s: %w", scope, projectID, err)
		}
		return nil
	})
}

func (s *store) ListProjectRefs(ctx context.Context, scope Scope, projectID string) ([]TestUserRef, error) {
	var rows []TestUserRef
	err := s.scoped(ctx, scope).Where("project_id = ?", projectID).
		Order("role_name, username").Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("list refs for %s/%s: %w", scope, projectID, err)
	}
	return rows, nil
}

func (s *store) ProjectsReferencing(ctx context.Context, scope Scope, username string) ([]TestUserRef, error) {
	var rows []TestUserRef
	err := s.scoped(ctx, scope).Where("username = ?", username).
		Order("project_id").Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("list projects referencing %q on %s: %w", username, scope, err)
	}
	return rows, nil
}

// ---- project-owned directory objects ---------------------------------------

func (s *store) UpsertResourceServer(ctx context.Context, rs IdPResourceServer) error {
	err := s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "org_id"}, {Name: "environment"}, {Name: "project_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"identifier", "directory_id", "updated_at"}),
	}).Create(&rs).Error
	if err != nil {
		return fmt.Errorf("upsert resource server for %s/%s: %w", rs.scope(), rs.ProjectID, err)
	}
	return nil
}

func (s *store) GetResourceServer(ctx context.Context, scope Scope, projectID string) (*IdPResourceServer, error) {
	var row IdPResourceServer
	err := s.scoped(ctx, scope).Where("project_id = ?", projectID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get resource server for %s/%s: %w", scope, projectID, err)
	}
	return &row, nil
}

func (s *store) DeleteResourceServer(ctx context.Context, scope Scope, projectID string) error {
	err := s.scoped(ctx, scope).Where("project_id = ?", projectID).
		Delete(&IdPResourceServer{}).Error
	if err != nil {
		return fmt.Errorf("delete resource server for %s/%s: %w", scope, projectID, err)
	}
	return nil
}

func (s *store) ReplaceRoleBindings(ctx context.Context, scope Scope, projectID string, bindings []IdPRoleBinding) error {
	now := time.Now().UTC()
	wanted := make(map[[2]string]struct{}, len(bindings))
	rows := make([]IdPRoleBinding, 0, len(bindings))
	for _, b := range bindings {
		b.OrgID, b.Environment, b.ProjectID = scope.OrgID, scope.Environment, projectID
		b.UpdatedAt = now
		// A payload that names the same (role, group) twice is one row, not a
		// conflict inside a single statement — Postgres refuses an ON CONFLICT
		// batch that touches one row twice, and the caller expanding a design
		// has no reason to notice a duplicate assignTo entry.
		if _, seen := wanted[b.key()]; seen {
			continue
		}
		wanted[b.key()] = struct{}{}
		rows = append(rows, b)
	}

	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		project := func() *gorm.DB {
			return tx.Where("org_id = ? AND environment = ? AND project_id = ?",
				scope.OrgID, scope.Environment, projectID)
		}

		// Converge, rather than clear-and-insert: read what is there, delete only
		// what the set no longer names, and let the upsert below leave the rest
		// (created_at above all) untouched.
		var existing []IdPRoleBinding
		if err := project().Find(&existing).Error; err != nil {
			return fmt.Errorf("read role bindings for %s/%s: %w", scope, projectID, err)
		}
		for _, old := range existing {
			if _, keep := wanted[old.key()]; keep {
				continue
			}
			err := project().Where("role = ? AND group_name = ?", old.Role, old.GroupName).
				Delete(&IdPRoleBinding{}).Error
			if err != nil {
				return fmt.Errorf("drop role binding %s/%s %q->%q: %w",
					scope, projectID, old.Role, old.GroupName, err)
			}
		}

		if len(rows) == 0 {
			return nil
		}
		err := tx.Clauses(clause.OnConflict{
			Columns: []clause.Column{
				{Name: "org_id"}, {Name: "environment"},
				{Name: "project_id"}, {Name: "role"}, {Name: "group_name"},
			},
			DoUpdates: clause.AssignmentColumns([]string{"directory_role_id", "updated_at"}),
		}).Create(&rows).Error
		if err != nil {
			return fmt.Errorf("write role bindings for %s/%s: %w", scope, projectID, err)
		}
		return nil
	})
}

func (s *store) ListRoleBindings(ctx context.Context, scope Scope, projectID string) ([]IdPRoleBinding, error) {
	var rows []IdPRoleBinding
	err := s.scoped(ctx, scope).Where("project_id = ?", projectID).
		Order("role, group_name").Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("list role bindings for %s/%s: %w", scope, projectID, err)
	}
	return rows, nil
}

func (s *store) CountProjectsBindingGroup(ctx context.Context, scope Scope, groupName string) (int, error) {
	// The empty name is the "assigned to nobody" marker rather than a group, so
	// it is answered without a query: counting it would report every project
	// that has a self-service role as a member of a group that does not exist.
	if groupName == "" {
		return 0, nil
	}
	var count int64
	err := s.scoped(ctx, scope).Model(&IdPRoleBinding{}).
		Where("lower(group_name) = lower(?)", groupName).
		Distinct("project_id").Count(&count).Error
	if err != nil {
		return 0, fmt.Errorf("count projects binding group %q on %s: %w", groupName, scope, err)
	}
	return int(count), nil
}

func (s *store) CountProjectsBindingGroups(ctx context.Context, scope Scope) (map[string]int, error) {
	var rows []struct {
		GroupName string
		Projects  int
	}
	// Keyed by the LOWERCASED name, because that is the only key two spellings
	// of one group agree on — the same fold CountProjectsBindingGroup applies to
	// its argument. The empty name is excluded for the same reason it is
	// answered without a query there: it marks "assigned to nobody".
	err := s.scoped(ctx, scope).Model(&IdPRoleBinding{}).
		Select("lower(group_name) AS group_name, COUNT(DISTINCT project_id) AS projects").
		Where("group_name <> ''").
		Group("lower(group_name)").
		Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("count projects binding groups on %s: %w", scope, err)
	}
	out := make(map[string]int, len(rows))
	for _, row := range rows {
		out[row.GroupName] = row.Projects
	}
	return out, nil
}

func (s *store) DeleteRoleBindings(ctx context.Context, scope Scope, projectID string) error {
	err := s.scoped(ctx, scope).Where("project_id = ?", projectID).
		Delete(&IdPRoleBinding{}).Error
	if err != nil {
		return fmt.Errorf("delete role bindings for %s/%s: %w", scope, projectID, err)
	}
	return nil
}

// seal encrypts a password for storage. An empty password seals to empty, which
// is how a row for an account the platform did not generate a password for is
// represented — RevealTestUserPassword answers ErrNoPassword for it.
func (s *store) seal(password string) (string, error) {
	if password == "" {
		return "", nil
	}
	sealed, err := s.cipher.Seal([]byte(password))
	if err != nil {
		return "", fmt.Errorf("seal password: %w", err)
	}
	return sealed, nil
}

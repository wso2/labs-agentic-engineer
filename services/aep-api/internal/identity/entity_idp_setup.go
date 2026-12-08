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
	"time"

	"github.com/wso2/aep/aep-api/internal/platform/idpobjects"
)

// IdpSetup is a project's Sign-in setup on one environment whose IdP is its
// admin's (`environment.idp.objects: imported`, #1007): what the latest build
// listed for the admin to create, what a person confirmed, the client ids they
// entered, and the deployed web apps' addresses and their confirmation. The
// logins live in test_users and test_user_refs, as every other test user's do.
//
// Keyed by (org, project, environment): a list belongs to one project's design,
// on one environment's IdP.
type IdpSetup struct {
	OrgID       string `gorm:"column:org_id;primaryKey;type:text"`
	ProjectID   string `gorm:"column:project_id;primaryKey;type:text"`
	Environment string `gorm:"column:environment;primaryKey;type:text"`

	// The list the latest build recorded, and the version it came from.
	ObjectsVersion  string          `gorm:"column:objects_version;type:text"`
	ObjectsRevision string          `gorm:"column:objects_revision;type:text"`
	Objects         idpobjects.List `gorm:"column:objects;type:jsonb;serializer:json"`

	// The list as a person last confirmed it; nil when nobody has.
	ConfirmedObjectsRevision string           `gorm:"column:confirmed_objects_revision;type:text"`
	ConfirmedObjects         *idpobjects.List `gorm:"column:confirmed_objects;type:jsonb;serializer:json"`
	ObjectsConfirmedAt       *time.Time       `gorm:"column:objects_confirmed_at"`
	ObjectsConfirmedBy       string           `gorm:"column:objects_confirmed_by;type:text"`
	// ClientIDs is the client id a person entered per sign-in dependency.
	ClientIDs map[string]string `gorm:"column:client_ids;type:jsonb;serializer:json"`

	// The deployed web apps' addresses the latest deploy pass recorded; nil
	// before any web app is deployed.
	AddressesRevision string                `gorm:"column:addresses_revision;type:text"`
	Addresses         *idpobjects.Addresses `gorm:"column:addresses;type:jsonb;serializer:json"`
	// The addresses as a person last confirmed them; nil when nobody has.
	ConfirmedAddressesRevision string                `gorm:"column:confirmed_addresses_revision;type:text"`
	ConfirmedAddresses         *idpobjects.Addresses `gorm:"column:confirmed_addresses;type:jsonb;serializer:json"`
	AddressesConfirmedAt       *time.Time            `gorm:"column:addresses_confirmed_at"`
	AddressesConfirmedBy       string                `gorm:"column:addresses_confirmed_by;type:text"`

	UpdatedAt time.Time `gorm:"column:updated_at"`
}

func (IdpSetup) TableName() string { return "idp_setups" }

// ObjectsConfirmed reports whether the list as it stands was confirmed.
func (s IdpSetup) ObjectsConfirmed() bool {
	return s.ObjectsRevision != "" && s.ObjectsRevision == s.ConfirmedObjectsRevision
}

// AwaitsObjects reports a list that waits for a person: one was made and it
// was not confirmed as it stands.
func (s IdpSetup) AwaitsObjects() bool {
	return s.ObjectsRevision != "" && !s.ObjectsConfirmed()
}

// AddressesConfirmed reports whether the addresses as they stand were
// confirmed.
func (s IdpSetup) AddressesConfirmed() bool {
	return s.AddressesRevision != "" && s.AddressesRevision == s.ConfirmedAddressesRevision
}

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

package secretsprovider

import "context"

// StoreCapabilities defines what operations a provider supports.
type StoreCapabilities string

const (
	// StoreCapabilityReadOnly indicates the provider can only read secrets.
	StoreCapabilityReadOnly StoreCapabilities = "ReadOnly"
	// StoreCapabilityWriteOnly indicates the provider can only write secrets.
	StoreCapabilityWriteOnly StoreCapabilities = "WriteOnly"
	// StoreCapabilityReadWrite indicates the provider can read and write secrets.
	StoreCapabilityReadWrite StoreCapabilities = "ReadWrite"
)

// Provider creates SecretsClient instances for a specific backend.
// This interface follows the external-secrets provider pattern.
type Provider interface {
	// NewClient creates a new SecretsClient for the given configuration.
	NewClient(config *StoreConfig) (SecretsClient, error)

	// ValidateConfig validates the provider configuration.
	ValidateConfig(config *StoreConfig) error

	// Capabilities returns the provider's capabilities (ReadOnly, WriteOnly, ReadWrite).
	Capabilities() StoreCapabilities
}

// SecretReferenceManager is the interface a Provider implements to declare
// that it creates the SecretReference for every value it stores (OpenChoreo's
// Secret API, the Secret Manager API). The high-level secret management client
// never authors SecretReferences itself, so it accepts only a provider whose
// ManagesSecretReferences() returns true.
type SecretReferenceManager interface {
	ManagesSecretReferences() bool
}

// StoredKeyResolver is an optional interface a SecretsClient implements when
// the backend chooses where a value is stored. StoredKey returns the store
// key a consumer reads the secret at location by — the SecretReference's
// spec.data[].remoteRef.key — so callers never rebuild the backend's layout.
// It returns ErrSecretNotFound when no such secret exists.
type StoredKeyResolver interface {
	StoredKey(ctx context.Context, location SecretLocation) (string, error)
}

// SecretsClient performs secret operations on a backend.
// This interface follows the external-secrets SecretsClient pattern.
// Each provider interprets the SecretLocation according to its storage model:
//   - OpenChoreo's Secret API: a SecretReference named from the location, in
//     the location's control-plane namespace
//   - Cloud Secret Manager API: uses location fields as labels for secret organization
type SecretsClient interface {
	// PushSecret writes a secret to the backend, replacing all existing data.
	// Returns the secret reference (the SecretReference name for OpenChoreo,
	// the secret ID for cloud).
	// If the secret already exists, it will be fully replaced.
	// Metadata is used for ownership tracking (managed-by).
	//
	// A location with RefName set asks for a new reference: the value is
	// one JSON object, and every top-level key becomes its own stored
	// property (so `{token, password}` is two properties in one write).
	// A provider that names references itself (SecretReferenceManager)
	// creates a new reference per call and returns its own name, never
	// updating an existing one; RefName is then only a hint. Other
	// providers store the value under RefName and return its path.
	PushSecret(ctx context.Context, location SecretLocation, value []byte, metadata *SecretMetadata) (string, error)

	// PatchSecret merges data with an existing secret (server-side merge).
	// Keys in value are added/updated, keys set to null are deleted, omitted keys are preserved.
	// Returns the secret reference (the SecretReference name for OpenChoreo,
	// the secret ID for cloud).
	// Returns ErrSecretNotFound if the secret doesn't exist.
	PatchSecret(ctx context.Context, location SecretLocation, value []byte, metadata *SecretMetadata) (string, error)

	// DeleteSecret removes a secret from the backend.
	// Returns nil if the secret doesn't exist (idempotent).
	// Only deletes secrets where the managed-by metadata matches the provided metadata.
	//
	// A location with RefName set names exactly the reference to remove
	// (the name a previous PushSecret returned and the caller stored): the
	// provider deletes that one, and a provider that manages references
	// deletes the reference too. It never resolves the target by label or
	// by a name derived from the other location fields.
	DeleteSecret(ctx context.Context, location SecretLocation, metadata *SecretMetadata) error

	// GetSecret retrieves secret metadata without values.
	// Returns SecretInfo containing ID, keys list, and labels.
	// Returns ErrSecretNotFound if the secret doesn't exist.
	GetSecret(ctx context.Context, location SecretLocation) (*SecretInfo, error)

	// GetSecretWithValue retrieves the actual secret values.
	// Returns ErrSecretNotFound if the secret doesn't exist.
	// Returns ErrNotSupported if the provider doesn't support value retrieval.
	GetSecretWithValue(ctx context.Context, location SecretLocation) ([]byte, error)

	// Close cleans up any resources held by the client.
	Close(ctx context.Context) error
}

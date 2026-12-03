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

// Package platformsecrets is the source copy of the platform's secrets: one
// Kubernetes Secret that aectl writes and the platform chart's PushSecret
// pushes to the store as one entry, one key per path.
package platformsecrets

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
)

const (
	// SecretName is the source Secret the chart's PushSecret selects.
	SecretName = "aep-platform-secrets"
	// DefaultNamespace is the chart's default platformSecrets.namespace.
	DefaultNamespace = "aep-kv"
	// DefaultStoreKey is the chart's default platformSecrets.storeKey.
	DefaultStoreKey = "aep-platform-secrets"
	// writeAttempts bounds the retries of a write that lost a race.
	writeAttempts = 5
	// SealLabel and SealValue mark a source Secret that holds every key the
	// platform reads; the chart's PushSecret selects only a sealed one.
	SealLabel = "aep.wso2.com/platform-secrets"
	SealValue = "complete"
)

// ErrExists is Create's answer for a key the Secret already holds.
var ErrExists = errors.New("secret already exists")

var labels = map[string]string{
	"app.kubernetes.io/part-of":    "aep",
	"app.kubernetes.io/managed-by": "aectl",
}

// segments is the path rule: lowercase letters, digits and "-", with "/"
// between segments.
var segments = regexp.MustCompile(`^[a-z0-9-]+(/[a-z0-9-]+)*$`)

// Key is the source Secret key of a path: the path without "aep/", with "/"
// as ".". It is also the property the platform's ExternalSecrets read from
// the store entry.
func Key(path string) string {
	return strings.ReplaceAll(strings.TrimPrefix(path, "aep/"), "/", ".")
}

// ValidateStoreKey refuses a store key outside the path rule. A store that
// rejects "/" in names, such as Azure Key Vault, needs a key without it.
func ValidateStoreKey(key string) error {
	if !segments.MatchString(key) {
		return fmt.Errorf("store key %q: use lowercase letters, digits and -, with / between segments", key)
	}
	return nil
}

// ValidatePath refuses a path that breaks the path rule, which also keeps "."
// out of it: two paths never share a source key.
func ValidatePath(path string) error {
	if !strings.HasPrefix(path, "aep/") {
		return fmt.Errorf("path %q must start with aep/", path)
	}
	if !segments.MatchString(path) {
		return fmt.Errorf("path %q: use lowercase letters, digits and -, with / between segments", path)
	}
	if errs := validation.IsConfigMapKey(Key(path)); len(errs) > 0 {
		return fmt.Errorf("path %q: %s", path, strings.Join(errs, "; "))
	}
	return nil
}

// Store reads and writes the source Secret in one namespace.
type Store struct {
	client    kubernetes.Interface
	namespace string
}

// New is the store of the source Secret in namespace.
func New(client kubernetes.Interface, namespace string) *Store {
	return &Store{client: client, namespace: namespace}
}

// Ref names the source Secret as namespace/name.
func (s *Store) Ref() string { return s.namespace + "/" + SecretName }

// EnsureNamespace creates the namespace when it is absent.
func (s *Store) EnsureNamespace(ctx context.Context) error {
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: s.namespace, Labels: labels}}
	_, err := s.client.CoreV1().Namespaces().Create(ctx, ns, metav1.CreateOptions{})
	if err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("create namespace %s: %w", s.namespace, err)
	}
	return nil
}

// Get is the value at path, "" when the Secret or the key is absent.
func (s *Store) Get(ctx context.Context, path string) (string, error) {
	sec, err := s.read(ctx)
	if err != nil || sec == nil {
		return "", err
	}
	return string(sec.Data[Key(path)]), nil
}

// Exists reports a non-empty value at path. A failed read is an error, never
// "absent": that would let a caller generate over a key it could not see.
func (s *Store) Exists(ctx context.Context, path string) (bool, error) {
	v, err := s.Get(ctx, path)
	return v != "", err
}

// Put writes value at path over what the Secret holds there.
func (s *Store) Put(ctx context.Context, path, value string) error {
	return s.write(ctx, path, value, false)
}

// Create writes value at path only when the Secret holds none there, and
// returns ErrExists otherwise.
func (s *Store) Create(ctx context.Context, path, value string) error {
	return s.write(ctx, path, value, true)
}

// Seal labels the Secret for the push. A write never seals or unseals it:
// the caller seals once the Secret holds every key the platform reads.
func (s *Store) Seal(ctx context.Context) error {
	for range writeAttempts {
		sec, err := s.read(ctx)
		if err != nil {
			return err
		}
		if sec == nil {
			return fmt.Errorf("seal Secret %s: it does not exist", s.Ref())
		}
		if sec.Labels[SealLabel] == SealValue {
			return nil
		}
		if sec.Labels == nil {
			sec.Labels = map[string]string{}
		}
		sec.Labels[SealLabel] = SealValue
		_, err = s.client.CoreV1().Secrets(s.namespace).Update(ctx, sec, metav1.UpdateOptions{})
		if apierrors.IsConflict(err) {
			continue
		}
		if err != nil {
			return fmt.Errorf("seal Secret %s: %w", s.Ref(), err)
		}
		return nil
	}
	return fmt.Errorf("seal Secret %s: still conflicting after %d attempts", s.Ref(), writeAttempts)
}

func (s *Store) read(ctx context.Context) (*corev1.Secret, error) {
	sec, err := s.client.CoreV1().Secrets(s.namespace).Get(ctx, SecretName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read Secret %s: %w", s.Ref(), err)
	}
	return sec, nil
}

// write sets one key. The Secret is created on the first write and updated
// at the version it was read at, so a concurrent write is retried on the
// fresh copy instead of being overwritten.
func (s *Store) write(ctx context.Context, path, value string, createOnly bool) error {
	if value == "" {
		return fmt.Errorf("write %s: empty value", path)
	}
	if err := ValidatePath(path); err != nil {
		return err
	}
	key := Key(path)
	for range writeAttempts {
		sec, err := s.read(ctx)
		if err != nil {
			return err
		}
		if sec == nil {
			_, err = s.client.CoreV1().Secrets(s.namespace).Create(ctx, &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: SecretName, Namespace: s.namespace, Labels: labels},
				Type:       corev1.SecretTypeOpaque,
				Data:       map[string][]byte{key: []byte(value)},
			}, metav1.CreateOptions{})
		} else {
			if createOnly && len(sec.Data[key]) > 0 {
				return ErrExists
			}
			if sec.Data == nil {
				sec.Data = map[string][]byte{}
			}
			sec.Data[key] = []byte(value)
			_, err = s.client.CoreV1().Secrets(s.namespace).Update(ctx, sec, metav1.UpdateOptions{})
		}
		if apierrors.IsConflict(err) || apierrors.IsAlreadyExists(err) {
			continue
		}
		if err != nil {
			return fmt.Errorf("write %s to Secret %s: %w", path, s.Ref(), err)
		}
		return nil
	}
	return fmt.Errorf("write %s to Secret %s: still conflicting after %d attempts", path, s.Ref(), writeAttempts)
}

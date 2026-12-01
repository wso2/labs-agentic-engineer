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

package platformsecrets

import (
	"context"
	"errors"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func TestKey(t *testing.T) {
	for path, want := range map[string]string{
		"aep/postgres-password":          "postgres-password",
		"aep/postgres/password":          "postgres.password",
		"aep/idp-clients/aep-api-client": "idp-clients.aep-api-client",
		"aep/thunder-admin/client-id":    "thunder-admin.client-id",
	} {
		if got := Key(path); got != want {
			t.Errorf("Key(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestStoreKey(t *testing.T) {
	for _, c := range []struct{ prefix, path, want string }{
		{"aep", "aep/postgres-password", "aep/postgres-password"},
		{"org/ae/", "aep/idp-clients/org-studio", "org/ae/idp-clients/org-studio"},
	} {
		if got := StoreKey(c.prefix, c.path); got != c.want {
			t.Errorf("StoreKey(%q, %q) = %q, want %q", c.prefix, c.path, got, c.want)
		}
	}
}

func TestValidateKeyPrefix(t *testing.T) {
	for _, ok := range []string{"aep", "org/ae", "org/ae/"} {
		if err := ValidateKeyPrefix(ok); err != nil {
			t.Errorf("ValidateKeyPrefix(%q): %v", ok, err)
		}
	}
	for _, bad := range []string{"", "Aep", "a_b", "a.b", "/aep", "a//b"} {
		if err := ValidateKeyPrefix(bad); err == nil {
			t.Errorf("ValidateKeyPrefix(%q) accepted", bad)
		}
	}
}

func TestValidatePath(t *testing.T) {
	if err := ValidatePath("aep/idp-clients/org-studio"); err != nil {
		t.Errorf("valid path refused: %v", err)
	}
	for _, bad := range []string{"secret/aep/x", "aep/has space", "aep/", "aep/a.b", "aep/Upper", "aep/a_b", "aep/a//b"} {
		if err := ValidatePath(bad); err == nil {
			t.Errorf("ValidatePath(%q) accepted", bad)
		}
	}
}

func TestStore_CreateKeepsAnExistingKey(t *testing.T) {
	ctx := context.Background()
	s := New(fake.NewClientset(), DefaultNamespace)

	if ok, err := s.Exists(ctx, "aep/postgres-password"); err != nil || ok {
		t.Fatalf("Exists before any write = %v, %v", ok, err)
	}
	if err := s.Create(ctx, "aep/postgres-password", "first"); err != nil {
		t.Fatalf("first Create: %v", err)
	}
	if err := s.Create(ctx, "aep/postgres-password", "second"); !errors.Is(err, ErrExists) {
		t.Fatalf("second Create = %v, want ErrExists", err)
	}
	if v, _ := s.Get(ctx, "aep/postgres-password"); v != "first" {
		t.Errorf("value = %q, want the first", v)
	}
}

func TestStore_PutOverwritesAndKeepsOtherKeys(t *testing.T) {
	ctx := context.Background()
	s := New(fake.NewClientset(), DefaultNamespace)

	if err := s.Create(ctx, "aep/postgres-password", "pg"); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, "aep/thunder-admin/client-id", "old"); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, "aep/thunder-admin/client-id", "new"); err != nil {
		t.Fatal(err)
	}
	if v, _ := s.Get(ctx, "aep/thunder-admin/client-id"); v != "new" {
		t.Errorf("client-id = %q, want new", v)
	}
	if v, _ := s.Get(ctx, "aep/postgres-password"); v != "pg" {
		t.Errorf("postgres-password = %q, want pg", v)
	}
}

func TestStore_RefusesAnEmptyValue(t *testing.T) {
	s := New(fake.NewClientset(), DefaultNamespace)
	if err := s.Put(context.Background(), "aep/jev-api-key", ""); err == nil {
		t.Error("empty value accepted")
	}
}

// A write that loses a race re-reads the Secret, so the other writer's key
// is kept and a create-only write sees it.
func TestStore_RetriesOnConflict(t *testing.T) {
	ctx := context.Background()
	c := fake.NewClientset()
	s := New(c, DefaultNamespace)
	if err := s.Create(ctx, "aep/postgres-password", "pg"); err != nil {
		t.Fatal(err)
	}
	conflicts := 1
	c.PrependReactor("update", "secrets", func(k8stesting.Action) (bool, runtime.Object, error) {
		if conflicts == 0 {
			return false, nil, nil
		}
		conflicts--
		return true, nil, apierrors.NewConflict(schema.GroupResource{Resource: "secrets"}, SecretName, errors.New("stale"))
	})
	if err := s.Create(ctx, "aep/opensearch-password", "os"); err != nil {
		t.Fatalf("Create after a conflict: %v", err)
	}
	if v, _ := s.Get(ctx, "aep/opensearch-password"); v != "os" {
		t.Errorf("opensearch-password = %q, want os", v)
	}
}

// A failed read is an error, never "absent".
func TestStore_ExistsFailsClosed(t *testing.T) {
	c := fake.NewClientset()
	c.PrependReactor("get", "secrets", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "secrets"}, SecretName, errors.New("no"))
	})
	if _, err := New(c, DefaultNamespace).Exists(context.Background(), "aep/postgres-password"); err == nil {
		t.Error("a forbidden read reported no error")
	}
}

func TestStore_EnsureNamespaceIsIdempotent(t *testing.T) {
	ctx := context.Background()
	c := fake.NewClientset()
	s := New(c, "aep-kv")
	for range 2 {
		if err := s.EnsureNamespace(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := c.CoreV1().Namespaces().Get(ctx, "aep-kv", metav1.GetOptions{}); err != nil {
		t.Errorf("namespace not created: %v", err)
	}
}

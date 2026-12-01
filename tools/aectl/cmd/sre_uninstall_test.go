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

package cmd

import (
	"context"
	"errors"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/wso2/aep/aectl/internal/platformsecrets"
)

// A namespace is checked for the source Secret itself, not by the config's
// namespace; a failed check refuses too.
func TestRefuseNamespaceWithPlatformSecrets(t *testing.T) {
	ctx := context.Background()
	held := fake.NewClientset(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: platformsecrets.SecretName, Namespace: "obs"}})
	if err := refuseNamespaceWithPlatformSecrets(ctx, held, "obs"); err == nil {
		t.Error("a namespace holding the source Secret was not refused")
	}
	if err := refuseNamespaceWithPlatformSecrets(ctx, held, "other"); err != nil {
		t.Errorf("a namespace without it was refused: %v", err)
	}
	failing := fake.NewClientset()
	failing.PrependReactor("get", "secrets", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("forbidden")
	})
	if err := refuseNamespaceWithPlatformSecrets(ctx, failing, "obs"); err == nil {
		t.Error("a namespace that could not be checked was not refused")
	}
}

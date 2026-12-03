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
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	k8s "github.com/wso2/aep/aectl/internal/kubernetes"
	"github.com/wso2/aep/aectl/internal/platformsecrets"
	"github.com/wso2/aep/aectl/internal/ui"
)

var (
	secretImportPath      string
	secretImportValueFile string
	secretImportNamespace string
)

var secretImportCmd = &cobra.Command{
	Use:   "import",
	Short: "Write a secret into the platform's secrets",
	Long: `Writes a single secret value into the aep-platform-secrets Secret
(namespace platform_secrets.namespace, default aep-kv), under the key of its
path: the path without "aep/", with "/" as ".". The chart's PushSecret pushes
the whole Secret to the secret store of the OpenChoreo plane
oc.secret_target_plane as one entry, platform_secrets.store_key (default
aep-platform-secrets), where the platform's ExternalSecrets read the key as a
property.

A path is lowercase letters, digits and "-", with "/" between segments.

When the platform is installed, the command pushes and pulls the secret now
instead of waiting for ESO's hourly refresh.

The secret value is read from stdin (masked) by default. For non-interactive
use, supply --value-file pointing to a file containing the secret.

Example:
  aectl platform secret import --path aep/jev-api-key
  aectl platform secret import --path aep/idp-clients/org-studio --value-file /run/secrets/org-studio`,
	RunE: runSecretImport,
}

func init() {
	secretCmd.AddCommand(secretImportCmd)
	secretImportCmd.Flags().StringVar(&secretImportPath, "path", "", "Store path of the secret (e.g. aep/jev-api-key)")
	secretImportCmd.Flags().StringVar(&secretImportValueFile, "value-file", "", "File containing the secret value (for non-interactive use)")
	secretImportCmd.Flags().StringVar(&secretImportNamespace, "namespace", "wso2-aep", "Kubernetes namespace of the platform release")
	_ = secretImportCmd.MarkFlagRequired("path")
}

func runSecretImport(cmd *cobra.Command, args []string) error {
	if err := platformsecrets.ValidatePath(secretImportPath); err != nil {
		return err
	}
	var value string
	if secretImportValueFile != "" {
		b, err := os.ReadFile(secretImportValueFile)
		if err != nil {
			return fmt.Errorf("read value file: %w", err)
		}
		value = strings.TrimSpace(string(b))
	} else {
		v, err := ui.PromptSecret("Secret value")
		if err != nil {
			return fmt.Errorf("read secret value: %w", err)
		}
		value = v
	}
	if value == "" {
		return fmt.Errorf("secret value must not be empty")
	}

	ctx := context.Background()
	s, err := openPlatformSecrets()
	if err != nil {
		return err
	}
	if err := s.EnsureNamespace(ctx); err != nil {
		return err
	}
	if err := s.Put(ctx, secretImportPath, value); err != nil {
		return err
	}
	ui.Success(fmt.Sprintf("Wrote %s to %s", secretImportPath, s.Ref()))
	if !slices.Contains(platformSecretPaths(), secretImportPath) {
		ui.Warn(fmt.Sprintf("No platform pod reads %s with this config", secretImportPath))
		return nil
	}
	return syncImportedSecret(ctx, s, secretImportPath)
}

// syncImportedSecret pushes and pulls path now when the chart's PushSecret
// exists. Before the platform is installed there is none: the install pushes
// the secret.
func syncImportedSecret(ctx context.Context, s *platformsecrets.Store, path string) error {
	a, err := k8s.NewApplier(kubeconfig)
	if err != nil {
		return fmt.Errorf("connect to cluster: %w", err)
	}
	ok, err := a.Exists(ctx, pushSecretAPIVersion, "PushSecret", platformSecretsNamespace(), platformPushSecretName)
	if err != nil {
		return fmt.Errorf("look up PushSecret %s/%s: %w", platformSecretsNamespace(), platformPushSecretName, err)
	}
	if !ok {
		ui.Detail("The platform is not installed yet: its install pushes the secret")
		return nil
	}
	missing, err := missingPlatformPaths(sourceSeedStore(ctx, s))
	if err != nil {
		return err
	}
	if len(missing) > 0 {
		ui.Detail(fmt.Sprintf("Not pushed yet: a push replaces the store entry with the source Secret, so it waits until the Secret holds every key the platform reads. Still missing: %s", strings.Join(missing, ", ")))
		return nil
	}
	if err := s.Seal(ctx); err != nil {
		return err
	}
	unsynced, err := syncPlatformSecretsNow(ctx, a, secretImportNamespace, platformSecretsNamespace(), []string{path}, externalSecretSyncTimeout)
	if err != nil {
		return err
	}
	if len(unsynced) == 0 {
		ui.Success("Pushed to the store and synced into the platform's Secrets")
		return nil
	}
	for name, reason := range unsynced {
		ui.Warn(fmt.Sprintf("%s: %s", name, reason))
	}
	return fmt.Errorf("%d Secret(s) did not sync %s; ESO retries at its next refresh", len(unsynced), path)
}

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
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"github.com/spf13/viper"

	"github.com/wso2/aep/aectl/internal/platformsecrets"
)

var pushEntry = regexp.MustCompile(`secretKey: (\S+)\s+remoteRef:\s+remoteKey: (\S+)`)

// For every config, the chart's PushSecret pushes exactly the paths aectl
// writes and requires, each from the key aectl writes it under: a path the
// chart lacks never reaches the store, and one aectl lacks fails the push.
func TestPlatformSecretPaths_MatchTheChartsPushSecret(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm not in PATH: the render of the chart is not checked")
	}
	chart := filepath.Join("..", "..", "..", "deployments", "helm-charts", "platform")
	for _, clients := range []string{"thunder", "asgardeo", "imported"} {
		for _, relay := range []bool{false, true} {
			for _, jev := range []bool{false, true} {
				name := fmt.Sprintf("%s relay=%t jev=%t", clients, relay, jev)
				t.Run(name, func(t *testing.T) {
					t.Cleanup(viper.Reset)
					viper.Set("platform.idp.clients", clients)
					viper.Set("ae_studio.webhook_relay.enabled", relay)
					viper.Set("ae_studio.jev.enabled", jev)

					out, err := exec.Command("helm", "template", "t", chart,
						"--show-only", "templates/external-secrets/push-secret.yaml",
						"--set", "idp.clients="+clients,
						"--set", fmt.Sprintf("aeStudio.webhookRelay.enabled=%t", relay),
						"--set", fmt.Sprintf("aeStudio.jev.enabled=%t", jev),
					).CombinedOutput()
					if err != nil {
						t.Fatalf("helm template: %v\n%s", err, out)
					}
					var pushed []string
					for _, m := range pushEntry.FindAllStringSubmatch(string(out), -1) {
						if m[1] != platformsecrets.Key(m[2]) {
							t.Errorf("%s is pushed from key %s, aectl writes it under %s", m[2], m[1], platformsecrets.Key(m[2]))
						}
						pushed = append(pushed, m[2])
					}
					want := platformSecretPaths()
					slices.Sort(pushed)
					slices.Sort(want)
					if !slices.Equal(pushed, want) {
						t.Errorf("the chart pushes %v\naectl writes %v", pushed, want)
					}
				})
			}
		}
	}
}

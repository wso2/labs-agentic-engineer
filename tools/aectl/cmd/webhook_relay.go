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
	"sync"

	"github.com/spf13/viper"

	"github.com/wso2/aep/aectl/internal/bootstrap"
	"github.com/wso2/aep/aectl/internal/ui"
)

// webhookRelaySeedPath keys every org's AE Studio relay channel (aep-api's
// AE_STUDIO_WEBHOOK_RELAY_SEED). Seeded with the install's secrets but not in
// requiredPlatformPaths: turning the relay on later is topped up by
// `platform update` (topUpWebhookRelaySeed).
const webhookRelaySeedPath = "aep/webhook-relay-seed"

// webhookRelaySeed is 32 random bytes as hex text: `platform secret import`
// trims values, so the seed is stored and used (as the HMAC key) as text.
func webhookRelaySeed() (string, error) { return bootstrap.GenerateHex(32) }

// legacyRelayNotice makes the legacy-key notice print once per run.
var legacyRelayNotice = &sync.Once{}

// webhookRelayEnabled is the per-org webhook relay switch. An install made
// before the relay persisted webhook.local_smee.enabled (the install-wide smee
// client the relay replaces); while ae_studio.webhook_relay.enabled is absent
// that legacy key stands in, so an upgrade keeps webhook delivery.
func webhookRelayEnabled() bool {
	const key, legacyKey = "ae_studio.webhook_relay.enabled", "webhook.local_smee.enabled"
	if viper.IsSet(key) || !viper.IsSet(legacyKey) {
		return viper.GetBool(key)
	}
	enabled := viper.GetBool(legacyKey)
	legacyRelayNotice.Do(func() {
		ui.Warn(fmt.Sprintf("%s is not set; using the legacy %s=%t. Set %s in the aectl config to silence this.",
			key, legacyKey, enabled, key))
	})
	return enabled
}

// ensureWebhookRelaySeed tops up aep/webhook-relay-seed in the source Secret
// (create-only) before the chart's PushSecret for it is rendered.
func ensureWebhookRelaySeed(ctx context.Context) error {
	if !webhookRelayEnabled() {
		return nil
	}
	s, err := openPlatformSecrets()
	if err != nil {
		return err
	}
	return topUpWebhookRelaySeed(sourceSeedStore(ctx, s))
}

// topUpWebhookRelaySeed seeds aep/webhook-relay-seed create-only when the
// relay is enabled: a seed that exists is kept (a new seed moves every org's
// channel off the URL its hooks deliver to). It says what it wrote, never
// the value. With the relay off it does not touch the store.
func topUpWebhookRelaySeed(st seedStore) error {
	if !webhookRelayEnabled() {
		return nil
	}
	seeded, err := seedGeneratedSecrets([]generatedSecret{webhookRelaySeedSecret}, st)
	if err != nil {
		return err
	}
	for _, line := range describeSeeded(seeded) {
		ui.Success(line)
	}
	return nil
}

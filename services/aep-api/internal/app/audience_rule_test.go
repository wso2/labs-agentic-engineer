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

package app

import (
	"testing"

	"github.com/wso2/aep/aep-api/internal/config"
	"github.com/wso2/aep/aep-api/internal/projects"
)

// The composition root hands the config's audience rule to the deployer as
// text. The config validates the value and the deployer acts on it, each by
// its own constants, because neither package imports the other. A rule spelt
// two ways would pass the config's check and then be refused at every deploy.
func TestAudienceRule_ConfigAndDeployerSpellItTheSame(t *testing.T) {
	for cfg, deployer := range map[string]projects.AudienceRule{
		config.AudienceRuleResource: projects.AudienceResource,
		config.AudienceRuleClientID: projects.AudienceClientID,
	} {
		if projects.AudienceRule(cfg) != deployer {
			t.Errorf("config spells the rule %q, the deployer %q", cfg, deployer)
		}
	}
}

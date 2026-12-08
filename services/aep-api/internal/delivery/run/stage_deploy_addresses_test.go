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

package run

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/wso2/aep/aep-api/internal/delivery"
)

// The ADDRESSES PARK (Sign-in setup, #1007), driven through the whole loop: a
// web app on an IdP its admin runs is up, and waits for a person to confirm its
// addresses are on the admin's sign-in client.

func awaitingAddresses(component string) CycleDeployState {
	return CycleDeployState{Expected: 1, Pending: []string{component}, AwaitingIdpAddresses: []string{component}}
}

func (h *harness) parksOnAddresses() (parks int, resumed bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, in := range h.stateWrites {
		if in.WaitingReason == delivery.RunWaitingOnIdpAddresses {
			parks++
			continue
		}
		if parks > 0 && in.State == delivery.RunStateRunning {
			resumed = true
		}
	}
	return parks, resumed
}

// A person may take longer than the deploy deadline to confirm: the run waits
// for them, files nothing, and goes on once the addresses are confirmed.
func TestAddressesPark_OutlastsTheDeadlineAndFilesNothing(t *testing.T) {
	h := newHarness(t)
	h.milestoneIs(workable(1, 1), MilestoneSnapshot{})
	h.merges(1)
	// Three wait-polls (thirty minutes, twice the deadline) before a person
	// confirms, then green.
	h.deploymentsAre(awaitingAddresses("web"), awaitingAddresses("web"), awaitingAddresses("web"),
		CycleDeployState{Expected: 1, Ready: 1})

	h.run(delivery.RunKindDev, 0)
	res := h.result(t)

	h.assertSettled(t, res, delivery.RunStateSucceeded, "")
	parks, resumed := h.parksOnAddresses()
	require.Equal(t, 1, parks, "the park is written once, not on every wake")
	require.True(t, resumed, "the run is put back into running once the addresses are confirmed")
	require.Zero(t, h.deployMintCount(), "a web app waiting for a person is not a failed deployment")
}

// The park is unbounded, so cancel is its only other way out.
func TestAddressesPark_CancelExitsIt(t *testing.T) {
	h := newHarness(t)
	h.milestoneIs(workable(1, 1), MilestoneSnapshot{})
	h.merges(1)
	h.deploymentsAre(awaitingAddresses("web"))
	h.signal(delivery.SigRunCancel, 2*time.Second)

	h.run(delivery.RunKindDev, 0)
	res := h.result(t)

	h.assertSettled(t, res, delivery.RunStateCancelled, "")
}

// A component the platform is still rolling out beside one waiting for its
// addresses is the platform's wait: the stage polls, and does not park.
func TestAddressesPark_NotWhileThePlatformIsStillWorking(t *testing.T) {
	state := CycleDeployState{Expected: 2, Pending: []string{"web", "api"}, AwaitingIdpAddresses: []string{"web"}}
	require.False(t, state.OnlyAwaitingIdpAddresses())
	require.True(t, awaitingAddresses("web").OnlyAwaitingIdpAddresses())

	failed, blocked := state.failedAtExpiry(nil, func(string) bool { return true })
	require.Equal(t, []string{"api"}, failed, "at the deadline only the platform's component is filed")
	require.Equal(t, []string{"web"}, blocked)
}

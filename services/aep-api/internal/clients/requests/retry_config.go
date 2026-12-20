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

package requests

import (
	"net/http"
	"slices"
	"time"
)

// Default retry configuration values. Mirrors agent-manager.
const (
	DefaultRetryWaitMin     = 1 * time.Second
	DefaultRetryWaitMax     = 10 * time.Second
	DefaultRetryAttemptsMax = 3
	DefaultAttemptTimeout   = 30 * time.Second
)

// TransientHTTPErrorCodes are statuses worth retrying for *non-idempotent*
// operations (everything except GET/DELETE).
var TransientHTTPErrorCodes = []int{
	http.StatusTooManyRequests,    // 429
	http.StatusBadGateway,         // 502
	http.StatusServiceUnavailable, // 503
	http.StatusGatewayTimeout,     // 504
}

// TransientHTTPGETErrorCodes adds 500 for idempotent ops where retrying a
// half-applied request is safe.
var TransientHTTPGETErrorCodes = []int{
	http.StatusTooManyRequests,     // 429
	http.StatusInternalServerError, // 500
	http.StatusBadGateway,          // 502
	http.StatusServiceUnavailable,  // 503
	http.StatusGatewayTimeout,      // 504
}

// RequestRetryConfig drives RetryableHTTPClient. Callers usually pass a
// custom RetryOnStatus to bolt on resource-specific behavior — e.g. the
// openchoreo client invalidates its cached token on 401 inside that hook
// before returning true.
type RequestRetryConfig struct {
	RetryWaitMin     time.Duration
	RetryWaitMax     time.Duration
	RetryAttemptsMax int
	AttemptTimeout   time.Duration
	RetryOnStatus    func(status int) bool

	// BeforeAttempt, when set, runs before every attempt, the first one
	// included. The retry loop re-sends the same *http.Request, so anything
	// stamped on the request before Do() is replayed verbatim; a hook that
	// rebuilds state the previous attempt invalidated (the Authorization
	// header of a cached token, for instance) has to run per attempt to have
	// any effect on the retry. An error aborts the call.
	BeforeAttempt func(*http.Request) error
}

// getRetryConfig fills unset fields with defaults and wires a sane default
// RetryOnStatus that idempotent-aware-picks from the two transient sets.
// Returns by value so callers can keep their original cfg untouched.
func (cfg RequestRetryConfig) getRetryConfig(method string) RequestRetryConfig {
	if cfg.RetryWaitMin == 0 {
		cfg.RetryWaitMin = DefaultRetryWaitMin
	}
	if cfg.RetryWaitMax == 0 {
		cfg.RetryWaitMax = DefaultRetryWaitMax
	}
	if cfg.RetryAttemptsMax == 0 {
		cfg.RetryAttemptsMax = DefaultRetryAttemptsMax
	}
	if cfg.AttemptTimeout == 0 {
		cfg.AttemptTimeout = DefaultAttemptTimeout
	}
	if cfg.RetryOnStatus == nil {
		cfg.RetryOnStatus = func(status int) bool {
			if method == http.MethodGet || method == http.MethodDelete {
				return slices.Contains(TransientHTTPGETErrorCodes, status)
			}
			return slices.Contains(TransientHTTPErrorCodes, status)
		}
	}
	return cfg
}

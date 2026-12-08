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

package idpsetup

import (
	"context"

	"github.com/wso2/aep/aep-api/internal/gen"
	"github.com/wso2/aep/aep-api/internal/platform/apierr"
)

// Handler is the Sign-in setup slice of the strict interface.
type Handler struct{}

// New wires the slice.
func New() *Handler { return &Handler{} }

func (h *Handler) unavailable() error {
	return apierr.ServiceUnavailable("sign-in setup is not configured")
}

func (h *Handler) GetIdpSetup(context.Context, gen.GetIdpSetupRequestObject) (gen.GetIdpSetupResponseObject, error) {
	return nil, h.unavailable()
}

func (h *Handler) PutIdpSetupObjects(context.Context, gen.PutIdpSetupObjectsRequestObject) (gen.PutIdpSetupObjectsResponseObject, error) {
	return nil, h.unavailable()
}

func (h *Handler) ConfirmIdpSetupAddresses(context.Context, gen.ConfirmIdpSetupAddressesRequestObject) (gen.ConfirmIdpSetupAddressesResponseObject, error) {
	return nil, h.unavailable()
}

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
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/wso2/aep/aep-api/internal/gen"
	"github.com/wso2/aep/aep-api/internal/identity"
	"github.com/wso2/aep/aep-api/internal/platform/apierr"
	"github.com/wso2/aep/aep-api/internal/platform/auth"
	"github.com/wso2/aep/aep-api/internal/platform/tenant"
)

// Handler is the Sign-in setup slice of the strict interface. A nil service
// answers 503 on every operation, as the other nil-tolerant slices do.
type Handler struct{ setup *identity.SetupService }

// New wires the slice over the setup service. A nil service is a supported
// configuration (503 per op).
func New(setup *identity.SetupService) *Handler { return &Handler{setup: setup} }

func (h *Handler) unavailable() error {
	return apierr.ServiceUnavailable("sign-in setup is not configured")
}

func (h *Handler) enabled() bool { return h != nil && h.setup.Enabled() }

// key names the setup a request reads or writes. An environment the request
// does not name is the project's first one (its write target).
func (h *Handler) key(ctx context.Context, project, environment string) (identity.SetupKey, error) {
	org := tenant.BoundOrgFromContext(ctx)
	env, err := h.setup.Environment(ctx, org, project, environment)
	if err != nil {
		return identity.SetupKey{}, apierr.WithCause(apierr.Internal("could not read the project's environments"), err)
	}
	return identity.SetupKey{OrgID: org, ProjectID: project, Environment: env}, nil
}

func (h *Handler) GetIdpSetup(ctx context.Context, request gen.GetIdpSetupRequestObject) (gen.GetIdpSetupResponseObject, error) {
	if !h.enabled() {
		return nil, h.unavailable()
	}
	if !h.setup.IdpImported() {
		// Nothing to set up, and nothing to read for it: not even which
		// environment the request means.
		return gen.GetIdpSetup200JSONResponse(gen.IdpSetupView{Applies: false, Environment: request.Params.Environment}), nil
	}
	k, err := h.key(ctx, request.ProjectName, request.Params.Environment)
	if err != nil {
		return nil, err
	}
	view, err := h.view(ctx, k)
	if err != nil {
		return nil, err
	}
	return gen.GetIdpSetup200JSONResponse(view), nil
}

func (h *Handler) PutIdpSetupObjects(ctx context.Context, request gen.PutIdpSetupObjectsRequestObject) (gen.PutIdpSetupObjectsResponseObject, error) {
	if !h.enabled() {
		return nil, h.unavailable()
	}
	if !h.setup.IdpImported() {
		return nil, apierr.Conflict("AE runs this environment's identity provider: there is nothing to set up")
	}
	if request.Body == nil {
		return nil, apierr.BadRequest("a body is required")
	}
	k, err := h.key(ctx, request.ProjectName, request.Params.Environment)
	if err != nil {
		return nil, err
	}
	in := identity.SubmitObjectsInput{
		Revision:  request.Body.Revision,
		ClientIDs: make(map[string]string, len(request.Body.ClientIds)),
		By:        confirmedBy(ctx),
	}
	for _, c := range request.Body.ClientIds {
		in.ClientIDs[c.Dependency] = c.ClientID
	}
	for _, l := range request.Body.Logins {
		in.Logins = append(in.Logins, identity.Login{Role: l.Role, Username: l.Username, Password: l.Password})
	}
	if err := h.setup.SubmitObjects(ctx, k, in); err != nil {
		return nil, mapErr(ctx, err, "Couldn't save the sign-in setup")
	}
	view, err := h.view(ctx, k)
	if err != nil {
		return nil, err
	}
	return gen.PutIdpSetupObjects200JSONResponse(view), nil
}

func (h *Handler) ConfirmIdpSetupAddresses(ctx context.Context, request gen.ConfirmIdpSetupAddressesRequestObject) (gen.ConfirmIdpSetupAddressesResponseObject, error) {
	if !h.enabled() {
		return nil, h.unavailable()
	}
	if !h.setup.IdpImported() {
		return nil, apierr.Conflict("AE runs this environment's identity provider: there is nothing to confirm")
	}
	if request.Body == nil {
		return nil, apierr.BadRequest("a body is required")
	}
	k, err := h.key(ctx, request.ProjectName, request.Params.Environment)
	if err != nil {
		return nil, err
	}
	if err := h.setup.ConfirmAddresses(ctx, k, request.Body.Revision, confirmedBy(ctx)); err != nil {
		return nil, mapErr(ctx, err, "Couldn't confirm the addresses")
	}
	view, err := h.view(ctx, k)
	if err != nil {
		return nil, err
	}
	return gen.ConfirmIdpSetupAddresses200JSONResponse(view), nil
}

func (h *Handler) view(ctx context.Context, k identity.SetupKey) (gen.IdpSetupView, error) {
	if !h.setup.IdpImported() {
		return gen.IdpSetupView{Applies: false, Environment: k.Environment}, nil
	}
	v, err := h.setup.View(ctx, k)
	if err != nil {
		return gen.IdpSetupView{}, apierr.WithCause(apierr.Internal("failed to read the sign-in setup"), err)
	}
	return toView(k.Environment, v, h.setup.TryItCallback()), nil
}

// confirmedBy is who the console shows confirmed a list: the caller's display
// name, or their email when the token carries no name.
func confirmedBy(ctx context.Context) string {
	c := auth.ClaimsFromContext(ctx)
	if c == nil {
		return ""
	}
	if name := strings.TrimSpace(c.Name); name != "" {
		return name
	}
	if name := strings.TrimSpace(c.GivenName + " " + c.FamilyName); name != "" {
		return name
	}
	return c.Email
}

// mapErr turns the domain's refusals into the wire's. A stale revision and a
// missing list are both 409 `conflict`: the console reads the setup again.
func mapErr(ctx context.Context, err error, generic string) error {
	var invalid *identity.InvalidSubmission
	var release *identity.ReleaseError
	switch {
	case errors.Is(err, identity.ErrStaleRevision):
		return apierr.Conflict("The sign-in setup changed since you opened it. Read it again before you submit.")
	case errors.Is(err, identity.ErrNothingListed):
		return apierr.Conflict("No build has listed what to set up yet. The list appears with the first build.")
	case errors.Is(err, identity.ErrNotDeployed):
		return apierr.Conflict("No web app is deployed yet, so there is no address to confirm.")
	case errors.As(err, &invalid):
		details := make([]gen.ErrorDetail, 0, len(invalid.Fields))
		for _, f := range invalid.Fields {
			details = append(details, gen.ErrorDetail{Field: f.Field, Message: f.Message})
		}
		return apierr.New(http.StatusBadRequest, apierr.CodeValidationFailed, "Some values are missing or invalid.", details)
	case errors.As(err, &release):
		slog.WarnContext(ctx, "idp setup: saved, but the waiting build was not told", "error", release.Err)
		return apierr.WithCause(apierr.BadGateway("Saved, but the waiting build could not be told. Submit again to retry."), err)
	}
	return apierr.WithCause(apierr.Internal(generic), err)
}

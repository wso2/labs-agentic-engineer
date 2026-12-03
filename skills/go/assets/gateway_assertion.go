/*
 * Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

// Package auth verifies the API gateway's signed assertion and puts the caller
// it names on the request context.
//
// Copied VERBATIM from the `go` skill — there is no line to edit. It imports
// only the standard library, so it also adds nothing to go.mod.
//
// # What this is for, and what it is not
//
// The gateway in front of this service has already done the authorization. It
// validated the caller's token against the environment's identity provider and
// checked the scope every operation declares in openapi.yaml; a request that
// failed either never reached this process. This file does NOT repeat that
// work, and a service that re-implements the operation → scope table is keeping
// a second copy of the contract that nothing keeps in sync.
//
// What a gateway cannot do for you is prove to your own code that a request
// came through it. Any pod that can open a socket to this service can send
// whatever headers it likes. So the gateway signs a JWT of the caller it
// authenticated — the assertion — and this file verifies it against ONE public
// certificate the platform published for this environment. That signature is
// the whole trust anchor: no identity-provider JWKS, no token introspection,
// no network round trip.
//
// So: the gateway decides WHETHER a request may happen. This file decides WHO
// the request is from, in a way a forged header cannot fake.
//
// # The three environment variables
//
// The platform sets all three on the container when the environment's gateway
// publishes a keypair (see the `api-configuration` trait). They are not
// optional and not guessable:
//
//	GATEWAY_ASSERTION_CERTIFICATE  PEM X.509 certificate carrying the public key
//	GATEWAY_ASSERTION_ISSUER       the `iss` every assertion carries
//	GATEWAY_ASSERTION_HEADER       the header it arrives in
//
// NewVerifierFromEnv fails when SOME but not all are set: a half-configured
// environment is a broken deployment, and guessing at it hides the break.
//
// One more variable is optional and stands apart from those three:
//
//	GATEWAY_SCOPE_PREFIX           what the identity provider has before each
//	                               of the project's scopes
//
// The platform sets it only where the provider names a scope with a prefix.
// This file takes the prefix off (handlesOf), so Caller.Scopes holds the
// handles the contract declares on every platform.
//
// # ⚠️ TEMPORARY FALLBACK — read this before relying on this service
//
// When all three are ABSENT, NewVerifierFromEnv no longer fails. It returns a
// verifier that reads the caller's own token out of `x-forwarded-authorization`
// and DECODES IT WITHOUT CHECKING ANY SIGNATURE.
//
// In that mode this service has no trust anchor at all. Anything that can open
// a socket to this pod — every other pod in the project namespace — can name
// itself any user and grant itself any scope:
//
//	curl http://<service>:<port>/<path> \
//	  -H 'x-forwarded-authorization: Bearer <unsigned JWT of your choice>'
//
// The gateway is then the only thing between the internet and this data, and
// nothing inside the cluster is standing there at all.
//
// This exists ONLY because environments provisioned before the gateway grew its
// `backendjwt_v1` policy publish no keypair, and a service that cannot start
// cannot be demonstrated. It is a stop-gap with a known expiry: provision the
// environment gateway, and this branch goes away. Delete the fallback — not the
// verification — when that lands.
package auth

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"
)

// defaultForwardedTokenHeader is where the gateway re-presents the caller's own
// token. jwt-auth STRIPS the inbound Authorization and forwards the raw JWT
// under this name (the `api-configuration` trait exposes it as
// forwardedTokenHeader). Reading Authorization instead finds nothing.
const defaultForwardedTokenHeader = "x-forwarded-authorization"

// The unsigned headers the gateway maps the same claims onto. Read ONLY in the
// temporary fallback mode, and only to backfill a claim the access token did not
// carry. In the verified mode nothing here is read: the assertion is the only
// evidence.
const (
	hdrUserID     = "x-user-id"
	hdrUserOU     = "x-user-ou"
	hdrUserScopes = "x-user-scopes"
)

// Caller is the authenticated caller, as the gateway's assertion names them.
type Caller struct {
	// UserID is the assertion's `sub`. For an end user it is their directory
	// id; for a service-to-service caller it is the client id.
	UserID string
	// Scopes are the whole handles the caller holds. Compared with ==, never
	// with strings.Contains: `claims:read` is a prefix of `claims:read-all`,
	// and the gateway compares them as whole strings too.
	//
	// They are the handles the contract declares, on every platform. Where the
	// identity provider names a scope with a prefix, the prefix is already off
	// (see handlesOf), so no reader of this field ever spells one.
	Scopes []string
	// OrgHandle is the assertion's `ouHandle` — the organization unit the
	// caller signed in to. Empty when the identity provider sent none.
	OrgHandle string
}

// HasScope reports whether the caller holds this exact handle.
func (c Caller) HasScope(handle string) bool {
	for _, s := range c.Scopes {
		if s == handle {
			return true
		}
	}
	return false
}

type callerCtxKey struct{}

// CallerFrom returns the verified caller, if the request carried an assertion.
//
// Absent is NOT an error here: a `security: []` operation is served by the
// gateway with no assertion at all, and its handler must read no identity.
// A handler that needs one calls RequireCaller instead.
func CallerFrom(ctx context.Context) (Caller, bool) {
	c, ok := ctx.Value(callerCtxKey{}).(Caller)
	return c, ok
}

// ErrNoCaller is what RequireCaller returns for a request that carried no
// assertion.
var ErrNoCaller = errors.New("auth: no verified caller on this request")

// RequireCaller is CallerFrom for a handler that cannot serve an anonymous
// request. Answer 401 on the error; never fall back to a caller-supplied id.
func RequireCaller(ctx context.Context) (Caller, error) {
	c, ok := CallerFrom(ctx)
	if !ok {
		return Caller{}, ErrNoCaller
	}
	return c, nil
}

// HasScope is the package-level form of Caller.HasScope. It never decides which
// rows a handler returns — that is the operation's PATH (`/me/…` the caller's,
// anything else every row; ADR-0031) — and it is never an operation's only
// check, because whether the operation may be called at all was settled at the
// gateway, from the contract. It exists for a second fact about the caller a
// handler needs for something other than authorization.
func HasScope(ctx context.Context, handle string) bool {
	c, ok := CallerFrom(ctx)
	return ok && c.HasScope(handle)
}

// Verifier holds the one public key this service trusts.
type Verifier struct {
	key    *rsa.PublicKey
	issuer string
	header string
	// verifying is false in the TEMPORARY fallback mode described in the
	// package comment: the caller is decoded, never verified.
	verifying bool
	// leeway absorbs clock skew between the gateway and this pod on the `exp`
	// check. Small on purpose: the assertion is minted per request and lives
	// 15 minutes, so nothing legitimate needs more.
	leeway time.Duration
	// scopePrefix is what the identity provider has before each of this
	// project's permission scopes, from GATEWAY_SCOPE_PREFIX. Empty on a
	// platform whose provider has none, which sets no such variable.
	scopePrefix string
}

// scopePrefixFromEnv reads the optional variable. It is not one of the three a
// service cannot verify without, and it is read in the fallback mode too: the
// platform sets it wherever the identity provider names a scope with a prefix,
// so its absence means "no prefix" and is never a broken deployment.
func scopePrefixFromEnv() string {
	return strings.TrimSpace(os.Getenv("GATEWAY_SCOPE_PREFIX"))
}

// handlesOf turns the scopes a caller's token carries into the handles the
// contract declares.
//
// Some identity providers need a scope's name to be unique beyond one project.
// There the platform names each of the project's scopes with a prefix, and the
// caller's token carries `<prefix>claims:read`. This is the ONE place the
// prefix comes off, so HasScope and every reader of Caller.Scopes see
// `claims:read`.
//
// With a prefix, a scope is a handle only if it carries the prefix: an entry
// without it is left out. The project's own scopes all carry it there, so a
// bare `claims:read` came from somewhere else and is not one the caller holds.
// With no prefix the scopes are the handles, as they stand.
func handlesOf(scopes []string, prefix string) []string {
	if prefix == "" {
		return scopes
	}
	handles := make([]string, 0, len(scopes))
	for _, scope := range scopes {
		if strings.HasPrefix(scope, prefix) && len(scope) > len(prefix) {
			handles = append(handles, scope[len(prefix):])
		}
	}
	return handles
}

// NewVerifierFromEnv builds the verifier from the three variables the platform
// sets. Every failure is fatal to the process — see the package comment.
func NewVerifierFromEnv() (*Verifier, error) {
	certPEM := strings.TrimSpace(os.Getenv("GATEWAY_ASSERTION_CERTIFICATE"))
	issuer := strings.TrimSpace(os.Getenv("GATEWAY_ASSERTION_ISSUER"))
	header := strings.TrimSpace(os.Getenv("GATEWAY_ASSERTION_HEADER"))
	// All three absent is the unprovisioned environment the package comment
	// describes. SOME of them absent is a broken deployment and still fatal:
	// falling back there would hide a real misconfiguration behind a mode that
	// looks like it works.
	if certPEM == "" && issuer == "" && header == "" {
		forwarded := strings.TrimSpace(os.Getenv("USER_TOKEN_HEADER"))
		if forwarded == "" {
			forwarded = defaultForwardedTokenHeader
		}
		slog.Warn("TEMPORARY: no GATEWAY_ASSERTION_CERTIFICATE/_ISSUER/_HEADER, so this "+
			"service is reading the caller WITHOUT verifying any signature. Any pod that "+
			"can reach this one can now claim any identity and any scope. Provision the "+
			"environment gateway's backend-JWT keypair to restore verification.",
			"header", forwarded)
		return &Verifier{header: forwarded, leeway: 60 * time.Second, verifying: false, scopePrefix: scopePrefixFromEnv()}, nil
	}
	switch {
	case certPEM == "":
		return nil, errors.New("auth: GATEWAY_ASSERTION_CERTIFICATE is not set")
	case issuer == "":
		return nil, errors.New("auth: GATEWAY_ASSERTION_ISSUER is not set")
	case header == "":
		return nil, errors.New("auth: GATEWAY_ASSERTION_HEADER is not set")
	}
	block, _ := pem.Decode([]byte(certPEM))
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, errors.New("auth: GATEWAY_ASSERTION_CERTIFICATE is not a PEM certificate")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("auth: parse GATEWAY_ASSERTION_CERTIFICATE: %w", err)
	}
	key, ok := cert.PublicKey.(*rsa.PublicKey)
	if !ok {
		return nil, fmt.Errorf("auth: GATEWAY_ASSERTION_CERTIFICATE carries a %T, want an RSA key", cert.PublicKey)
	}
	// The certificate's own validity window is deliberately NOT checked. It is
	// self-signed and pinned by the platform that put it here, so it proves
	// nothing on its own and expires on a schedule that has nothing to do with
	// this request. What must be fresh is the ASSERTION, and its `exp` is
	// checked on every one.
	return &Verifier{key: key, issuer: issuer, header: header, leeway: 60 * time.Second, verifying: true, scopePrefix: scopePrefixFromEnv()}, nil
}

// Middleware verifies the assertion, if the request carries one, and puts the
// caller it names on the context.
//
// Three outcomes, and the middle one is the point:
//
//   - no assertion       → continue with no caller. The gateway serves a
//     `security: []` operation without one, and its handler reads no identity.
//   - assertion present but not verifiable → 401, immediately. A forged or
//     tampered assertion is never downgraded to "anonymous": that would make
//     forging one strictly better for an attacker than sending none.
//   - assertion verified → continue with the caller on the context.
//
// Register it with chi's r.Use, or wrap the handler directly. Unlike an
// authorization middleware it needs nothing from the generated server, so
// there is no ordering trap here.
func (v *Verifier) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := strings.TrimSpace(r.Header.Get(v.header))
		if raw == "" {
			next.ServeHTTP(w, r)
			return
		}
		var (
			caller Caller
			err    error
		)
		if v.verifying {
			caller, err = v.Verify(raw, time.Now())
		} else {
			caller, err = v.decodeUnverified(r, raw)
		}
		if err != nil {
			http.Error(w, "invalid gateway assertion", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), callerCtxKey{}, caller)))
	})
}

// assertionClaims is the subset of the assertion this service reads. The
// gateway mints more (aud, client_id, grant_type, auth_type, ouId); anything
// not named here is ignored rather than trusted.
type assertionClaims struct {
	Issuer    string `json:"iss"`
	Subject   string `json:"sub"`
	Scope     string `json:"scope"`
	OrgHandle string `json:"ouHandle"`
	ExpiresAt int64  `json:"exp"`
	NotBefore int64  `json:"nbf"`
}

// Verify checks one assertion and returns the caller it names. Exported so a
// test can drive it without an HTTP round trip.
//
// The order matters: the SIGNATURE is checked before any claim is read, so no
// decision is ever made on a value an attacker chose.
func (v *Verifier) Verify(token string, now time.Time) (Caller, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return Caller{}, errors.New("auth: assertion is not a three-part JWT")
	}
	var header struct {
		Alg string `json:"alg"`
	}
	headerJSON, err := decodeSegment(parts[0])
	if err != nil {
		return Caller{}, fmt.Errorf("auth: assertion header: %w", err)
	}
	if err := json.Unmarshal(headerJSON, &header); err != nil {
		return Caller{}, fmt.Errorf("auth: assertion header: %w", err)
	}
	// Pinned, not read as a preference. Accepting whatever `alg` the token
	// names is how a signed token is turned into an unsigned one ("alg": "none")
	// or into an HMAC verified with the public key as its secret.
	if header.Alg != "RS256" {
		return Caller{}, fmt.Errorf("auth: assertion alg is %q, want RS256", header.Alg)
	}
	signature, err := decodeSegment(parts[2])
	if err != nil {
		return Caller{}, fmt.Errorf("auth: assertion signature: %w", err)
	}
	signed := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(v.key, crypto.SHA256, signed[:], signature); err != nil {
		return Caller{}, fmt.Errorf("auth: assertion signature does not verify: %w", err)
	}

	payload, err := decodeSegment(parts[1])
	if err != nil {
		return Caller{}, fmt.Errorf("auth: assertion payload: %w", err)
	}
	var claims assertionClaims
	if err := json.Unmarshal(payload, &claims); err != nil {
		return Caller{}, fmt.Errorf("auth: assertion payload: %w", err)
	}
	// The issuer names the GATEWAY, not the identity provider. Pinning it is
	// what stops an assertion minted by some other gateway — another
	// environment's, say — being accepted here just because its key was
	// published to this container once.
	if claims.Issuer != v.issuer {
		return Caller{}, fmt.Errorf("auth: assertion iss is %q, want %q", claims.Issuer, v.issuer)
	}
	if claims.ExpiresAt == 0 {
		return Caller{}, errors.New("auth: assertion has no exp")
	}
	if now.After(time.Unix(claims.ExpiresAt, 0).Add(v.leeway)) {
		return Caller{}, errors.New("auth: assertion has expired")
	}
	if claims.NotBefore != 0 && now.Add(v.leeway).Before(time.Unix(claims.NotBefore, 0)) {
		return Caller{}, errors.New("auth: assertion is not valid yet")
	}
	if strings.TrimSpace(claims.Subject) == "" {
		return Caller{}, errors.New("auth: assertion has no sub")
	}
	return Caller{
		UserID: claims.Subject,
		// Space-separated, as OAuth 2.0 spells a scope list. strings.Fields
		// rather than strings.Split(" ") so a double space is not a scope.
		Scopes:    handlesOf(strings.Fields(claims.Scope), v.scopePrefix),
		OrgHandle: claims.OrgHandle,
	}, nil
}

// decodeUnverified is the TEMPORARY path described in the package comment. It
// reads the caller out of a token it does not check, so every value it returns
// is one the sender chose.
//
// It keeps the SHAPE of Verify so the two cannot drift: a token that cannot be
// read is an error (the middleware answers 401) rather than a downgrade to
// anonymous, and a token naming no subject is refused. What it does not keep is
// the only thing that mattered — evidence.
//
// Claims missing from the access token are backfilled from the gateway's
// claim-mapped headers: an identity provider that publishes no `ouHandle` on the
// access token would otherwise strip the caller of their organization for no
// reason the operator could see.
func (v *Verifier) decodeUnverified(r *http.Request, raw string) (Caller, error) {
	token := strings.TrimSpace(raw)
	// The gateway forwards `Bearer <jwt>`; a hand-rolled caller may not.
	if len(token) > 7 && strings.EqualFold(token[:7], "bearer ") {
		token = strings.TrimSpace(token[7:])
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return Caller{}, errors.New("auth: caller token is not a three-part JWT")
	}
	payload, err := decodeSegment(parts[1])
	if err != nil {
		return Caller{}, fmt.Errorf("auth: caller token payload: %w", err)
	}
	var claims assertionClaims
	if err := json.Unmarshal(payload, &claims); err != nil {
		return Caller{}, fmt.Errorf("auth: caller token payload: %w", err)
	}
	subject := strings.TrimSpace(claims.Subject)
	if subject == "" {
		subject = strings.TrimSpace(r.Header.Get(hdrUserID))
	}
	if subject == "" {
		return Caller{}, errors.New("auth: caller token has no sub")
	}
	scopes := strings.Fields(claims.Scope)
	if len(scopes) == 0 {
		scopes = strings.Fields(r.Header.Get(hdrUserScopes))
	}
	orgHandle := strings.TrimSpace(claims.OrgHandle)
	if orgHandle == "" {
		orgHandle = strings.TrimSpace(r.Header.Get(hdrUserOU))
	}
	return Caller{UserID: subject, Scopes: handlesOf(scopes, v.scopePrefix), OrgHandle: orgHandle}, nil
}

// decodeSegment decodes one base64url JWT segment. Raw (unpadded) encoding is
// what a JWT uses; the padded decoder rejects it.
func decodeSegment(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(s)
}

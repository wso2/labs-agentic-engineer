/**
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

// The cases for ../app/src/authz/core.ts. NOT named *.test.mjs on purpose:
// importing a .ts module needs `--experimental-strip-types` on the Node this
// repo pins, and the repo-wide runner (`node --test $(find skills -name
// '*.test.mjs')`) passes no flags. ./core.test.mjs is the wrapper that runs
// this file with the flag; run it directly with
//
//   node --experimental-strip-types --test core.cases.mjs
//
// when you want the per-case output.

import { test } from "node:test";
import assert from "node:assert/strict";
import {
  canCall,
  classifyApiFailure,
  createUnauthorizedHandler,
  granted,
  heldRoles,
  parseScopes,
  rolesGranting,
  sessionAction,
  tokenIsValid,
} from "../app/src/authz/core.ts";

// The Expense Tracker catalog, as security.json declares it.
const ROLE_GRANTS = {
  Approver: ["claims:approve", "claims:read", "claims:read-all", "claims:reject", "reports:read"],
  Employee: ["claims:read", "claims:submit"],
};

const held = (...scopes) => new Set(scopes);

// --- parseScopes ------------------------------------------------------------

test("parseScopes splits the space-separated claim", () => {
  assert.deepEqual(
    [...parseScopes("openid profile email group ou claims:read claims:submit")],
    ["openid", "profile", "email", "group", "ou", "claims:read", "claims:submit"],
  );
});

test("parseScopes treats a missing or empty claim as no scopes", () => {
  assert.equal(parseScopes(undefined).size, 0);
  assert.equal(parseScopes("").size, 0);
  assert.equal(parseScopes("   ").size, 0);
});

// --- parseScopes, on an IdP that names scopes with a prefix -----------------
// Some IdPs need a scope's name to be unique beyond one project, so the
// platform has a prefix before each permission scope there and tells the app
// what it is. The app's own code still asks about the handle the contract
// declares, on every install, so the prefix comes off here and nowhere else.

const PREFIX = "ae1:claims:";

test("parseScopes takes the prefix off, so a handle reads as the contract spells it", () => {
  const scopes = parseScopes(
    "openid profile email ae1:claims:claims:read ae1:claims:claims:submit",
    PREFIX,
  );
  assert.equal(granted(scopes, "claims:read"), true);
  assert.equal(granted(scopes, "claims:submit"), true);
  assert.equal(granted(scopes, "claims:approve"), false);
});

test("with a prefix set, the prefixed name itself is not a handle", () => {
  const scopes = parseScopes("ae1:claims:claims:read", PREFIX);
  assert.equal(granted(scopes, "ae1:claims:claims:read"), false);
});

test("with a prefix set, a scope without it is not a project handle", () => {
  // A bare `claims:read-all` is not this project's on such an IdP: its own
  // scopes all carry the prefix. Counting it would open a screen, or name a
  // role, for a scope some other source put on the token.
  const scopes = parseScopes("openid claims:read-all other:claims:read ae1:claims:claims:read", PREFIX);
  assert.deepEqual([...scopes], ["claims:read"]);
  assert.equal(granted(scopes, "claims:read-all"), false);
  assert.equal(granted(scopes, "openid"), false);
});

test("a scope that is the prefix and nothing else is no handle", () => {
  assert.equal(parseScopes(PREFIX, PREFIX).size, 0);
});

test("no prefix, written as an empty string, reads as no second argument does", () => {
  assert.deepEqual(
    [...parseScopes("openid claims:read claims:submit", "")],
    [...parseScopes("openid claims:read claims:submit")],
  );
});

test("roles are derived from the handles under the prefix", () => {
  const all = [...new Set(Object.values(ROLE_GRANTS).flat())];
  assert.ok(all.length > 0, "the fixture grants no handle; the test proves nothing");
  const claim = all.map((handle) => PREFIX + handle).join(" ");
  assert.deepEqual(
    heldRoles(parseScopes(claim, PREFIX), ROLE_GRANTS),
    heldRoles(parseScopes(all.join(" ")), ROLE_GRANTS),
  );
});

test("the OIDC scopes being present is NOT being authorized", () => {
  // The one confusion the header table warns about: a token always carries
  // openid/profile/email/group/ou, so "the token has scopes" is never "the
  // caller may do this".
  const scopes = parseScopes("openid profile email group ou");
  assert.equal(granted(scopes, "claims:read"), false);
  assert.equal(granted(scopes, "openid"), true);
  assert.deepEqual(heldRoles(scopes, ROLE_GRANTS), []);
});

test("granted compares the WHOLE handle — read-all is not read", () => {
  const scopes = parseScopes("claims:read-all claims:approve");
  assert.equal(granted(scopes, "claims:read-all"), true);
  assert.equal(granted(scopes, "claims:read"), false);
  assert.equal(granted(scopes, "claims"), false);
  assert.equal(granted(scopes, "claims:rea"), false);
});

// --- canCall ----------------------------------------------------------------
// The ONE gate: an operation's requirement against what the caller holds. It is
// also the screen gate — a screen is reachable when its load operation is
// callable — so these six assertions are the whole of "which screens do I see".

test("canCall: a public operation is callable signed in or out", () => {
  assert.equal(canCall({ kind: "public" }, held(), false), true);
  assert.equal(canCall({ kind: "public" }, held("claims:read"), true), true);
});

test("canCall: signedIn is exactly having a session, whatever is held", () => {
  assert.equal(canCall({ kind: "signedIn" }, held(), true), true);
  assert.equal(canCall({ kind: "signedIn" }, held("claims:read"), true), true);
  // A visitor with no session cannot, and this is the branch a screen routed
  // below the sign-in guard never reaches by itself.
  assert.equal(canCall({ kind: "signedIn" }, held(), false), false);
});

test("canCall: a scope is matched exactly, whole-string", () => {
  const need = { kind: "scope", scope: "claims:read" };
  assert.equal(canCall(need, held("claims:read"), true), true);
  assert.equal(canCall(need, held("claims:read-all"), true), false);
  assert.equal(canCall(need, held(), true), false);
});

test("canCall: the scope branch answers on the handle alone", () => {
  // Holding a project handle IS holding a token — the scopes come out of one —
  // so the scope branch does not re-ask about the session, while `signedIn`
  // remains the only thing the signedIn branch reads.
  assert.equal(canCall({ kind: "scope", scope: "claims:read" }, held("claims:read"), false), true);
  assert.equal(canCall({ kind: "signedIn" }, held("claims:read"), false), false);
});

// --- heldRoles / rolesGranting ---------------------------------------------

test("heldRoles needs EVERY grant of a role", () => {
  assert.deepEqual(heldRoles(held(...ROLE_GRANTS.Employee), ROLE_GRANTS), ["Employee"]);
  assert.deepEqual(heldRoles(held(...ROLE_GRANTS.Approver), ROLE_GRANTS), ["Approver"]);
  assert.deepEqual(
    heldRoles(held(...ROLE_GRANTS.Employee, ...ROLE_GRANTS.Approver), ROLE_GRANTS),
    ["Approver", "Employee"],
  );
});

test("heldRoles yields no role for a PARTIAL grant set", () => {
  // Three of the Approver's five handles, and one of the Employee's two.
  assert.deepEqual(
    heldRoles(held("claims:read-all", "claims:approve", "claims:reject"), ROLE_GRANTS),
    [],
  );
  assert.deepEqual(heldRoles(held("claims:read"), ROLE_GRANTS), []);
  assert.deepEqual(heldRoles(held(), ROLE_GRANTS), []);
});

test("heldRoles ignores a handle no role grants", () => {
  assert.deepEqual(heldRoles(held("reports:export"), ROLE_GRANTS), []);
  assert.deepEqual(
    heldRoles(held(...ROLE_GRANTS.Employee, "reports:export"), ROLE_GRANTS),
    ["Employee"],
  );
});

test("rolesGranting names what unlocks a handle — the Forbidden copy", () => {
  assert.deepEqual(rolesGranting("claims:approve", ROLE_GRANTS), ["Approver"]);
  assert.deepEqual(rolesGranting("claims:submit", ROLE_GRANTS), ["Employee"]);
  assert.deepEqual(rolesGranting("claims:read", ROLE_GRANTS), ["Approver", "Employee"]);
  assert.deepEqual(rolesGranting("reports:export", ROLE_GRANTS), []);
});

// --- tokenIsValid -----------------------------------------------------------

const NOW = 1_800_000_000_000; // ms
const nowSeconds = NOW / 1000;

test("tokenIsValid: no token at all is not valid", () => {
  assert.equal(tokenIsValid(undefined, NOW, 300), false);
});

test("tokenIsValid: a future expiry is valid", () => {
  assert.equal(tokenIsValid(nowSeconds + 60, NOW, 300), true);
});

test("tokenIsValid: the skew is a GRACE window, not a shortening", () => {
  // 100 s past expiry, 300 s of skew: still treated as alive, because calling a
  // live session dead is what starts the sign-in loop.
  assert.equal(tokenIsValid(nowSeconds - 100, NOW, 300), true);
  assert.equal(tokenIsValid(nowSeconds - 100, NOW, 0), false);
  assert.equal(tokenIsValid(nowSeconds - 400, NOW, 300), false);
});

// --- sessionAction ----------------------------------------------------------

test("sessionAction: a live stored session is used as-is", () => {
  assert.equal(sessionAction({ expired: false }), "use");
});

test("sessionAction: an EXPIRED stored session renews", () => {
  // It still holds a refresh token, so this is a token POST, not an iframe —
  // and signing in on it instead re-logs the user in on every visit.
  assert.equal(sessionAction({ expired: true }), "renew");
});

test("sessionAction: NO stored session never renews", () => {
  // The regression this pins: `renew` here sends a signed-out visitor into a
  // hidden iframe that can only answer login_required, and the app waits out
  // the whole silent-request timeout behind its splash first.
  assert.equal(sessionAction(null), "none");
  assert.equal(sessionAction(undefined), "none");
});

// --- classifyApiFailure + the handler: DECISION A1 --------------------------

test("classifyApiFailure covers the three cases and nothing else", () => {
  assert.equal(classifyApiFailure(401, true), "forbidden");
  assert.equal(classifyApiFailure(401, false), "signin");
  assert.equal(classifyApiFailure(403, true), "forbidden");
  assert.equal(classifyApiFailure(403, false), "forbidden");
  assert.equal(classifyApiFailure(200, true), "ok");
  assert.equal(classifyApiFailure(404, true), "ok");
  assert.equal(classifyApiFailure(500, false), "ok");
});

function spies() {
  const calls = { signIn: 0, forbidden: 0 };
  const handle = createUnauthorizedHandler({
    signIn: () => {
      calls.signIn += 1;
    },
    onForbidden: () => {
      calls.forbidden += 1;
    },
  });
  return { calls, handle };
}

test("A1 · 401 with a LIVE token is Forbidden, and never signs in again", () => {
  // The regression this exists to catch: the gateway answers 401 for a missing
  // scope, and `if (401) signIn()` turned that into an endless sign-in loop for
  // a correctly provisioned user.
  const { calls, handle } = spies();
  assert.equal(handle(401, true), "forbidden");
  assert.equal(calls.signIn, 0);
  assert.equal(calls.forbidden, 1);
});

test("A1 · 401 with an expired or absent token signs in EXACTLY once", () => {
  const { calls, handle } = spies();
  assert.equal(handle(401, false), "signin");
  assert.equal(calls.signIn, 1);
  assert.equal(calls.forbidden, 0);
  // A screen fires several requests at once; each 401 must not start its own
  // redirect.
  handle(401, false);
  handle(401, false);
  assert.equal(calls.signIn, 1);
  assert.equal(calls.forbidden, 0);
});

test("A1 · 403 with a live token is Forbidden and never signs in", () => {
  const { calls, handle } = spies();
  assert.equal(handle(403, true), "forbidden");
  assert.equal(calls.signIn, 0);
  assert.equal(calls.forbidden, 1);
});

test("A1 · a 403 never signs in even when the token is gone", () => {
  const { calls, handle } = spies();
  assert.equal(handle(403, false), "forbidden");
  assert.equal(calls.signIn, 0);
  assert.equal(calls.forbidden, 1);
});

test("A1 · a sign-in that REJECTS leaves the next 401 free to retry", async () => {
  // signIn() fetches the issuer's discovery document, so it can fail without
  // starting a redirect. If the once-per-page guard stayed armed on that, every
  // later 401 would answer "signin" and nothing would ever sign in — the page
  // wedged for the rest of its life by one flaky moment.
  let calls = 0;
  const errors = [];
  const consoleError = console.error;
  console.error = (...args) => errors.push(args);
  try {
    const handle = createUnauthorizedHandler({
      signIn: () => {
        calls += 1;
        return Promise.reject(new Error("discovery failed"));
      },
      onForbidden: () => {},
    });

    assert.equal(handle(401, false), "signin");
    assert.equal(calls, 1);
    // Let the rejection be handled: the guard is disarmed in the catch.
    await new Promise((resolve) => setImmediate(resolve));

    assert.equal(handle(401, false), "signin");
    assert.equal(calls, 2);
    await new Promise((resolve) => setImmediate(resolve));
  } finally {
    console.error = consoleError;
  }
  // The failure is reported, never swallowed.
  assert.equal(errors.length, 2);
  assert.match(String(errors[0][0]), /sign-in failed/);
});

test("A1 · a sign-in that RESOLVES keeps the guard armed", async () => {
  let calls = 0;
  const handle = createUnauthorizedHandler({
    signIn: () => {
      calls += 1;
      return Promise.resolve();
    },
    onForbidden: () => {},
  });
  assert.equal(handle(401, false), "signin");
  await new Promise((resolve) => setImmediate(resolve));
  assert.equal(handle(401, false), "signin");
  assert.equal(calls, 1);
});

test("anything that is not 401 or 403 touches neither branch", () => {
  const { calls, handle } = spies();
  assert.equal(handle(500, true), "ok");
  assert.equal(calls.signIn, 0);
  assert.equal(calls.forbidden, 0);
});

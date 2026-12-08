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

// Mock mode's environment IdP, for the Sign-in setup card (#1007). Pick the
// install's IdP with
//   localStorage.setItem("aep:mock:idp-setup", scenario)
// where scenario is
//   (unset)        a ThunderID AE administers: no Sign-in setup, no waits
//   "imported"     the admin's IdP, nothing handed over yet: a build waits
//                  for the objects, then for the web app's addresses
//   "confirmed"    the admin's IdP, everything handed over: no waits
//   "changed"      handed over for an earlier list; this version adds and
//                  removes a role and adds a web app, so a build waits for
//                  the objects again, then for the new web app's addresses
//   "read-error"   the setup read fails
//   "submit-error" a submit fails, and nothing is stored
// What a person submits is kept for the tab's session, per project.

export type IdpScenario = "imported" | "confirmed" | "changed" | "read-error" | "submit-error";

const SCENARIOS: readonly IdpScenario[] = ["imported", "confirmed", "changed", "read-error", "submit-error"];

/** The scenario picked, or null for an install whose environment IdP AE administers. */
export function idpScenario(): IdpScenario | null {
  try {
    const v = localStorage.getItem("aep:mock:idp-setup");
    return SCENARIOS.includes(v as IdpScenario) ? (v as IdpScenario) : null;
  } catch {
    return null;
  }
}

/** The revision of the objects list the newest version needs. "changed" moved it on. */
export function objectsRevision(): string {
  return idpScenario() === "changed" ? "rev-2" : "rev-1";
}

/** The revision of the web apps' addresses; "changed" adds a web app, so it moves. */
export function addressesRevision(): string {
  return idpScenario() === "changed" ? "addr-2" : "addr-1";
}

/** What a person handed over for one project. */
export interface IdpHandedOver {
  /** When the objects list was confirmed, ms since the epoch; absent when never. */
  objectsConfirmedAt?: number;
  /** The list's revision then. */
  objectsRevision?: string;
  /** When the addresses were confirmed; absent when never. */
  addressesConfirmedAt?: number;
  /** The addresses' revision then. */
  addressesRevision?: string;
  clientIds: Record<string, string>;
  /** Per role: the username entered, and whether a password is stored. */
  logins: Record<string, { username: string; passwordStored: boolean }>;
}

const KEY = "aep:mock:idp-setup:handed-over";

function readAll(): Record<string, IdpHandedOver> {
  try {
    const raw = sessionStorage.getItem(KEY);
    if (raw) return JSON.parse(raw) as Record<string, IdpHandedOver>;
  } catch {
    // unreadable: start over
  }
  return {};
}

/**
 * What was handed over for the project. "confirmed" starts with everything
 * confirmed long ago; "changed" with an earlier list confirmed long ago.
 */
export function handedOver(projectName: string): IdpHandedOver {
  const stored = readAll()[projectName];
  if (stored) return stored;
  const scenario = idpScenario();
  if (scenario === "confirmed" || scenario === "changed") {
    return {
      objectsConfirmedAt: 1,
      objectsRevision: "rev-1", // "changed" now needs rev-2, so it waits
      addressesConfirmedAt: 1,
      addressesRevision: "addr-1", // "changed" now needs addr-2, so it waits again
      clientIds: { "company-sso": "8f2c1a0e-expenses-web" },
      logins: {
        Employee: { username: "jane@acme.example", passwordStored: true },
        Approver: { username: "priya@acme.example", passwordStored: true },
        ...(scenario === "changed" ? { Deputy: { username: "dev@acme.example", passwordStored: true } } : {}),
        ...(scenario === "confirmed" ? { Finance: { username: "finn@acme.example", passwordStored: true } } : {}),
      },
    };
  }
  return { clientIds: {}, logins: {} };
}

/** Whether the objects list, as it stands now, was confirmed. */
export function objectsConfirmed(h: IdpHandedOver): boolean {
  return h.objectsConfirmedAt !== undefined && h.objectsRevision === objectsRevision();
}

export function addressesConfirmed(h: IdpHandedOver): boolean {
  return h.addressesConfirmedAt !== undefined && h.addressesRevision === addressesRevision();
}

export function saveHandedOver(projectName: string, value: IdpHandedOver): void {
  try {
    sessionStorage.setItem(KEY, JSON.stringify({ ...readAll(), [projectName]: value }));
  } catch {
    /* quota: non-fatal in mock mode */
  }
}

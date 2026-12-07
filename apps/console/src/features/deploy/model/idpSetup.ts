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

import type { components } from "../../../generated/aep-api";

// The Sign-in setup card's form (#1007): one draft for the objects section,
// sent in one submit. Passwords are write-only, so a draft starts with none;
// a blank one keeps the stored password.

type IdpSetupView = components["schemas"]["IdpSetupView"];
type IdpObjects = components["schemas"]["IdpObjects"];
type IdpChange = components["schemas"]["IdpChange"];
type Submission = components["schemas"]["IdpObjectsSubmission"];

export interface IdpObjectsDraft {
  clientIds: Record<string, string>;
  logins: Record<string, { username: string; password: string }>;
}

const live = <T extends { change?: IdpChange }>(items: readonly T[]): T[] => items.filter((i) => i.change !== "removed");

/**
 * The draft a list opens with: what was entered before, and no password.
 * Given the draft being typed, it keeps what was typed for each item still
 * on the list, so a list read again does not lose it.
 */
export function draftFrom(objects: IdpObjects, typing?: IdpObjectsDraft): IdpObjectsDraft {
  return {
    clientIds: Object.fromEntries(live(objects.clients).map((c) => [c.dependency, typing?.clientIds[c.dependency] ?? c.clientId ?? ""])),
    logins: Object.fromEntries(
      live(objects.testUsers).map((u) => [u.role, typing?.logins[u.role] ?? { username: u.username ?? "", password: "" }]),
    ),
  };
}

/** What the draft still lacks, named as the card's fields are; empty when it can be submitted. */
export function missingFrom(objects: IdpObjects, draft: IdpObjectsDraft): string[] {
  const missing: string[] = [];
  for (const c of live(objects.clients)) {
    if (!draft.clientIds[c.dependency]?.trim()) missing.push(`${c.dependency} client id`);
  }
  for (const u of live(objects.testUsers)) {
    const login = draft.logins[u.role];
    if (!login?.username.trim()) missing.push(`${u.role} username`);
    if (!u.passwordStored && !login?.password) missing.push(`${u.role} password`);
  }
  return missing;
}

/** The submit body: every live client and login; a removed role's login is left out, so it is dropped. */
export function submissionOf(objects: IdpObjects, draft: IdpObjectsDraft): Submission {
  return {
    revision: objects.revision,
    clientIds: live(objects.clients).map((c) => ({ dependency: c.dependency, clientId: (draft.clientIds[c.dependency] ?? "").trim() })),
    logins: live(objects.testUsers).map((u) => {
      const login = draft.logins[u.role] ?? { username: "", password: "" };
      return { role: u.role, username: login.username.trim(), ...(login.password ? { password: login.password } : {}) };
    }),
  };
}

/** How an item is marked against the last confirmed list; null when it needs no mark. */
export function changeMark(change: IdpChange | undefined): { label: string; tone: "info" | "warning" | "error" } | null {
  switch (change) {
    case "new":
      return { label: "New", tone: "info" };
    case "changed":
      return { label: "Changed", tone: "warning" };
    case "removed":
      return { label: "Removed: delete it from the IdP", tone: "error" };
    default:
      return null;
  }
}

/**
 * The environment card's Sign-in setup link: shown only where the IdP is the
 * admin's and holds something to set up, and marked while a build waits on it.
 */
export function signInSetupLink(view: IdpSetupView | undefined): { shown: boolean; awaited: boolean } {
  if (view?.applies !== true) return { shown: false, awaited: false };
  const { objects, addresses } = view;
  return {
    shown: objects !== undefined || (addresses !== undefined && addresses.state !== "not-deployed"),
    awaited: objects?.state === "unconfirmed" || addresses?.state === "unconfirmed",
  };
}

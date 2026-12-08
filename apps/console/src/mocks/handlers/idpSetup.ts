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

import { http, HttpResponse } from "msw";
import type { components } from "../../generated/aep-api";
import { mockBuilds, webAppDeployed } from "../buildsState";
import {
  addressesConfirmed,
  addressesRevision,
  handedOver,
  idpScenario,
  objectsConfirmed,
  objectsRevision,
  saveHandedOver,
  type IdpHandedOver,
} from "../idpSetupState";

// The Sign-in setup card's reads and writes in mock mode (#1007). The
// scenario is picked in ../idpSetupState.ts; the list follows the mock
// design's roles (Employee, Approver, Finance) with the install's scope
// prefix `acme-expenses:`.

type IdpSetupView = components["schemas"]["IdpSetupView"];
type IdpObjects = components["schemas"]["IdpObjects"];
type IdpAddresses = components["schemas"]["IdpAddresses"];
type IdpChange = components["schemas"]["IdpChange"];
type ApiError = components["schemas"]["Error"];

const PREFIX = "acme-expenses:";
const OIDC = ["openid", "profile", "email", "groups"];
const ORIGIN = "https://expense-webapp-development.apps.acme.example";
const TRY_IT_CALLBACK = "https://tryit.aep.acme.example/callback";
// Builds deploy here; the later environments' IdPs need nothing until a version is promoted.
const WRITE_TARGET = "development";

interface RoleDef {
  role: string;
  scopes: string[];
  groups: string[];
  change?: IdpChange;
}

// The list as the newest version needs it. "changed" moved it on from an
// earlier one (Employee, Approver, Deputy): Approver now also reads claims,
// Finance is new, Deputy is gone.
function roleDefs(changed: boolean): RoleDef[] {
  if (!changed) {
    return [
      { role: "Employee", scopes: ["expenses:write"], groups: ["employees"] },
      { role: "Approver", scopes: ["expenses:approve"], groups: ["managers"] },
      { role: "Finance", scopes: ["payroll:export"], groups: ["finance"] },
    ];
  }
  return [
    { role: "Employee", scopes: ["expenses:write"], groups: ["employees"], change: "unchanged" },
    { role: "Approver", scopes: ["expenses:approve", "expenses:read"], groups: ["managers"], change: "changed" },
    { role: "Finance", scopes: ["payroll:export"], groups: ["finance"], change: "new" },
    { role: "Deputy", scopes: ["expenses:delegate"], groups: ["deputies"], change: "removed" },
  ];
}

const SCOPE_CHANGE: Record<string, IdpChange> = {
  "expenses:write": "unchanged",
  "expenses:approve": "unchanged",
  "expenses:read": "new",
  "payroll:export": "new",
  "expenses:delegate": "removed",
};

function slug(role: string): string {
  return role.toLowerCase();
}

/** The objects list for the newest version; absent until one was built. */
function objectsOf(projectName: string, h: IdpHandedOver): IdpObjects | undefined {
  const version = mockBuilds(projectName).at(-1)?.build.version;
  if (!version) return undefined;
  const confirmed = objectsConfirmed(h);
  // Marks show only a list that changed since its last confirmation; once
  // confirmed it is the new baseline, and what was removed is gone.
  const marked = !confirmed && idpScenario() === "changed";
  const defs = roleDefs(idpScenario() === "changed").filter((d) => !confirmed || d.change !== "removed");
  const mark = (change: IdpChange | undefined) => (marked && change ? { change } : confirmed ? { change: "unchanged" as const } : {});
  const handles = [...new Set(defs.flatMap((d) => d.scopes))];
  const live = defs.filter((d) => d.change !== "removed");
  return {
    version,
    revision: objectsRevision(),
    state: confirmed ? "confirmed" : "unconfirmed",
    confirmedAt: confirmed && h.objectsConfirmedAt ? new Date(h.objectsConfirmedAt).toISOString() : null,
    confirmedBy: confirmed ? "Sam Lee" : "",
    clients: [
      {
        dependency: "company-sso",
        scopes: [...OIDC, ...live.flatMap((d) => d.scopes.map((s) => PREFIX + s))],
        clientId: h.clientIds["company-sso"] ?? "",
        ...mark(idpScenario() === "changed" ? "changed" : undefined),
      },
    ],
    scopes: handles.map((handle) => ({ name: PREFIX + handle, ...mark(SCOPE_CHANGE[handle]) })),
    roles: defs.map((d) => ({
      role: d.role,
      suggestedName: `acme-expenses-${d.role}`,
      scopes: d.scopes.map((s) => PREFIX + s),
      groups: d.groups,
      ...mark(d.change),
    })),
    testUsers: defs.map((d) => {
      const login = h.logins[d.role];
      return {
        role: d.role,
        suggestedUsername: `test-${slug(d.role)}`,
        username: login?.username ?? "",
        passwordStored: login?.passwordStored ?? false,
        ...mark(d.change),
      };
    }),
  };
}

// The web apps' addresses. "changed" adds an approvals web app, marked new
// until the addresses are confirmed again.
function webAppsOf(confirmed: boolean): IdpAddresses["webApps"] {
  const apps: IdpAddresses["webApps"] = [{ component: "expense-webapp", dependency: "company-sso", callback: `${ORIGIN}/callback`, signOut: ORIGIN }];
  if (idpScenario() === "changed") {
    const origin = ORIGIN.replace("expense-webapp", "approvals-webapp");
    apps.push({ component: "approvals-webapp", dependency: "company-sso", callback: `${origin}/callback`, signOut: origin, ...(confirmed ? {} : { change: "new" as const }) });
  }
  return apps;
}

function viewOf(projectName: string, environment: string): IdpSetupView {
  if (!idpScenario()) return { applies: false, environment };
  if (environment !== WRITE_TARGET) {
    return { applies: true, environment, addresses: { revision: addressesRevision(), state: "not-deployed", webApps: [], tryItCallback: TRY_IT_CALLBACK } };
  }
  const h = handedOver(projectName);
  const deployed = webAppDeployed(projectName);
  const confirmed = addressesConfirmed(h);
  const objects = objectsOf(projectName, h);
  return {
    applies: true,
    environment,
    ...(objects ? { objects } : {}),
    addresses: {
      revision: addressesRevision(),
      state: !deployed ? "not-deployed" : confirmed ? "confirmed" : "unconfirmed",
      webApps: deployed ? webAppsOf(confirmed) : [],
      tryItCallback: TRY_IT_CALLBACK,
      confirmedAt: h.addressesConfirmedAt ? new Date(h.addressesConfirmedAt).toISOString() : null,
      confirmedBy: h.addressesConfirmedAt ? "Sam Lee" : "",
    },
  };
}

function refuse(status: number, body: ApiError): Response {
  return HttpResponse.json<ApiError>(body, { status });
}

function environmentOf(request: Request): string {
  return new URL(request.url).searchParams.get("environment") ?? WRITE_TARGET;
}

export const idpSetupHandlers = [
  http.get("*/api/v1/projects/:projectName/idp-setup", ({ params, request }) => {
    if (idpScenario() === "read-error") return refuse(500, { code: "internal", message: "Couldn't read the sign-in setup." });
    return HttpResponse.json<IdpSetupView>(viewOf(String(params.projectName), environmentOf(request)));
  }),

  http.put("*/api/v1/projects/:projectName/idp-setup/objects", async ({ params, request }) => {
    const projectName = String(params.projectName);
    if (idpScenario() === "submit-error") return refuse(500, { code: "internal", message: "Couldn't save the sign-in setup. Nothing was stored." });
    const body = (await request.json()) as components["schemas"]["IdpObjectsSubmission"];
    if (body.revision !== objectsRevision()) {
      return refuse(409, { code: "conflict", message: "The list changed since you opened it. Read it again before you submit." });
    }
    const h = handedOver(projectName);
    const live = roleDefs(idpScenario() === "changed").filter((d) => d.change !== "removed");
    const details: { field: string; message: string }[] = [];
    for (const entry of body.clientIds) if (!entry.clientId.trim()) details.push({ field: `clientIds.${entry.dependency}`, message: "Enter the client id." });
    for (const d of live) {
      const login = body.logins.find((l) => l.role === d.role);
      if (!login?.username.trim()) details.push({ field: `logins.${d.role}.username`, message: "Enter the username." });
      if (!login?.password && !h.logins[d.role]?.passwordStored) details.push({ field: `logins.${d.role}.password`, message: "Enter the password." });
    }
    if (details.length) return refuse(400, { code: "validation_failed", message: "Some values are missing.", details });
    const logins: IdpHandedOver["logins"] = {};
    for (const d of live) {
      const login = body.logins.find((l) => l.role === d.role);
      if (login) logins[d.role] = { username: login.username.trim(), passwordStored: true };
    }
    saveHandedOver(projectName, {
      ...h,
      // Submitting a confirmed list again changes no run's past: it keeps the first time.
      objectsConfirmedAt: (objectsConfirmed(h) && h.objectsConfirmedAt) || Date.now(),
      objectsRevision: objectsRevision(),
      clientIds: Object.fromEntries(body.clientIds.map((c) => [c.dependency, c.clientId.trim()])),
      logins,
    });
    return HttpResponse.json<IdpSetupView>(viewOf(projectName, environmentOf(request)));
  }),

  http.post("*/api/v1/projects/:projectName/idp-setup/addresses/confirmation", async ({ params, request }) => {
    const projectName = String(params.projectName);
    if (idpScenario() === "submit-error") return refuse(500, { code: "internal", message: "Couldn't confirm the addresses. Nothing was stored." });
    const body = (await request.json()) as components["schemas"]["IdpAddressesConfirmation"];
    if (!webAppDeployed(projectName)) return refuse(409, { code: "conflict", message: "No web app is deployed yet, so there is no address to confirm." });
    if (body.revision !== addressesRevision()) {
      return refuse(409, { code: "conflict", message: "An address changed since you opened it. Read them again before you confirm." });
    }
    saveHandedOver(projectName, { ...handedOver(projectName), addressesConfirmedAt: Date.now(), addressesRevision: body.revision });
    return HttpResponse.json<IdpSetupView>(viewOf(projectName, environmentOf(request)));
  }),
];

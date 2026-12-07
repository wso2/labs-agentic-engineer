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

import { describe, expect, it } from "vitest";
import type { components } from "../../../generated/aep-api";
import { changeMark, draftFrom, missingFrom, submissionOf } from "./idpSetup";

type IdpObjects = components["schemas"]["IdpObjects"];

const list = (over: Partial<IdpObjects> = {}): IdpObjects => ({
  version: "v2",
  revision: "rev-2",
  state: "unconfirmed",
  clients: [{ dependency: "company-sso", scopes: ["openid"], clientId: "" }],
  scopes: [{ name: "acme:expenses:write" }],
  roles: [{ role: "Employee", suggestedName: "acme-Employee", scopes: ["acme:expenses:write"], groups: ["employees"] }],
  testUsers: [
    { role: "Employee", suggestedUsername: "test-employee", username: "", passwordStored: false },
    { role: "Deputy", suggestedUsername: "test-deputy", username: "dev@acme.example", passwordStored: true, change: "removed" },
  ],
  ...over,
});

describe("the Sign-in setup form", () => {
  it("opens with what was entered before and no password, and leaves removed roles out", () => {
    const draft = draftFrom(list({ clients: [{ dependency: "company-sso", scopes: [], clientId: "abc" }] }));
    expect(draft.clientIds).toEqual({ "company-sso": "abc" });
    expect(draft.logins).toEqual({ Employee: { username: "", password: "" } });
  });

  it("names everything still missing, and needs no password where one is stored", () => {
    const objects = list();
    expect(missingFrom(objects, draftFrom(objects))).toEqual([
      "company-sso client id",
      "Employee username",
      "Employee password",
    ]);
    const stored = list({ testUsers: [{ role: "Employee", suggestedUsername: "test-employee", username: "jane", passwordStored: true }] });
    const draft = { clientIds: { "company-sso": "abc" }, logins: { Employee: { username: "jane", password: "" } } };
    expect(missingFrom(stored, draft)).toEqual([]);
  });

  it("submits every live client and login, keeps a stored password by sending none, and drops a removed role", () => {
    const body = submissionOf(list(), {
      clientIds: { "company-sso": "  abc " },
      logins: { Employee: { username: " jane ", password: "" }, Deputy: { username: "dev", password: "x" } },
    });
    expect(body).toEqual({
      revision: "rev-2",
      clientIds: [{ dependency: "company-sso", clientId: "abc" }],
      logins: [{ role: "Employee", username: "jane" }],
    });
  });

  it("marks what changed since the last confirmed list, and nothing else", () => {
    expect(changeMark("new")?.label).toBe("New");
    expect(changeMark("changed")?.label).toBe("Changed");
    expect(changeMark("removed")?.label).toBe("Removed: delete it from the IdP");
    expect(changeMark("unchanged")).toBeNull();
    expect(changeMark(undefined)).toBeNull();
  });
});

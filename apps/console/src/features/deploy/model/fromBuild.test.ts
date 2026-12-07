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
import { backToBuild, fromSearch } from "./fromBuild";

describe("a waiting card closing back to the build that linked it", () => {
  it("keeps a `from` that can name a version, and drops anything else", () => {
    expect(fromSearch({ from: "v2" })).toEqual({ from: "v2" });
    expect(fromSearch({ from: "v2.1" })).toEqual({ from: "v2.1" });
    expect(fromSearch({ from: "../settings" })).toEqual({});
    expect(fromSearch({ from: "" })).toEqual({});
    expect(fromSearch({ from: 2 })).toEqual({});
    expect(fromSearch({})).toEqual({});
  });

  it("closes to the version's Build card when opened from it, and to its Page otherwise", () => {
    expect(backToBuild("acme", "v2")).toEqual({
      back: { to: { to: "/projects/$projectName/builds/$version", params: { projectName: "acme", version: "v2" } }, name: "build v2" },
    });
    expect(backToBuild("acme", undefined)).toEqual({});
  });
});

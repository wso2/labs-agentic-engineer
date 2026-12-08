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

// @vitest-environment jsdom
import { beforeEach, describe, expect, it } from "vitest";
import { markValuesSaved, valuesSavedAt } from "./deployGateState";

describe("mock mode's deploy gate", () => {
  beforeEach(() => {
    sessionStorage.clear();
    localStorage.clear();
  });

  it("keeps Development's default time on a first save, so no finished build rewinds", () => {
    expect(valuesSavedAt("development")).toBe(0);
    markValuesSaved("development", 5_000);
    expect(valuesSavedAt("development")).toBe(0);
  });

  it("keeps the first save's time when values are saved again", () => {
    localStorage.setItem("aep:mock:build-park", "values");
    expect(valuesSavedAt("development")).toBeUndefined();
    markValuesSaved("development", 5_000);
    markValuesSaved("development", 9_000);
    expect(valuesSavedAt("development")).toBe(5_000);
  });
});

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

// Mock mode's deploy gate: Xero's values per environment. By default
// Development has them, so a build deploys at once. With
//   localStorage.setItem("aep:mock:build-park", "values")
// Development starts without them, and a build waits at the deploy gate
// (`external-values`) until they are saved on its Configure card.

export function parkOnValues(): boolean {
  try {
    return localStorage.getItem("aep:mock:build-park") === "values";
  } catch {
    return false;
  }
}

// When each environment's values were first saved. Kept in sessionStorage,
// as the mock builds are (buildsState.ts), so a reload does not hold a
// finished build at the gate again; a later save changes no run's past.
const KEY = "aep:mock:deploy-gate:saved-at";

function readSaved(): Record<string, number> {
  try {
    const raw = sessionStorage.getItem(KEY);
    if (raw) return JSON.parse(raw) as Record<string, number>;
  } catch {
    // unreadable: start over
  }
  return {};
}

export function markValuesSaved(environment: string, now = Date.now()): void {
  const saved = readSaved();
  // A first save over Development's defaults keeps their time (0): it
  // changes no run's past either.
  if (valuesSavedAt(environment) !== undefined) return;
  try {
    sessionStorage.setItem(KEY, JSON.stringify({ ...saved, [environment]: now }));
  } catch {
    /* quota: non-fatal in mock mode */
  }
}

/** When the environment's values were saved; 0 for Development's defaults; undefined when it has none. */
export function valuesSavedAt(environment: string): number | undefined {
  const saved = readSaved()[environment];
  if (saved !== undefined) return saved;
  return environment === "development" && !parkOnValues() ? 0 : undefined;
}

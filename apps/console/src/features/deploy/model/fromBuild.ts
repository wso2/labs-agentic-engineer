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

import type { NavigateOptions } from "@tanstack/react-router";

// A card that ends a build's wait closes back to the Build card that linked
// it (ADR-0006): its link carries `?from=<version>`. Opened from anywhere
// else, it closes to the Page it is over.

// The server's version names (spec.ValidateVersionName): letters, digits,
// dot, dash and underscore, not starting with a dot or a dash.
const VERSION = /^[A-Za-z0-9_][A-Za-z0-9._-]*$/;

/**
 * The `from` search param, kept only when it can name a version. A bad value
 * is set to undefined, not left out: the router lays a route's search over
 * the raw one, so a key left out keeps its raw value.
 */
export function fromSearch(search: Record<string, unknown>): { from?: string | undefined } {
  return { from: typeof search.from === "string" && VERSION.test(search.from) ? search.from : undefined };
}

/**
 * CardOverlay's `back` when the card was opened from a version's Build card;
 * nothing otherwise, so it closes to its Page.
 */
export function backToBuild(projectName: string, from: string | undefined): { back?: { to: NavigateOptions; name: string } } {
  if (!from) return {};
  return { back: { to: { to: "/projects/$projectName/builds/$version", params: { projectName, version: from } }, name: `build ${from}` } };
}

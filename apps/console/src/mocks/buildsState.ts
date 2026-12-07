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

import type { ProjectBuild } from "../features/builds/api/builds";
import { runScript, type RunInput, type RunScript } from "./fixtures/buildRun";
import { handedOver, idpScenario, objectsConfirmed } from "./idpSetupState";

// Each project's builds, as the mock server keeps them: the version, the
// features it built and the spec each was built from (the provisional list,
// mock-only until B1; see features/builds/api/builds.ts), and the run that
// builds it (fixtures/buildRun.ts), scheduled from its start time.
//
// Kept in sessionStorage, as the conversation is (chatServer.ts): a reload
// lands in the middle of a run and reattaches, and the design the build was
// made from outlives the reload too. A build's status is read off its run's
// clock, so "building" turns into "built" by itself.

export interface MockBuild {
  projectName: string;
  build: Omit<ProjectBuild, "status">;
  run: RunInput;
}

const KEY = "aep:mock:builds";

function read(): MockBuild[] {
  try {
    const raw = sessionStorage.getItem(KEY);
    if (raw) return JSON.parse(raw) as MockBuild[];
  } catch {
    // unreadable: start over
  }
  return [];
}

function write(builds: MockBuild[]): void {
  try {
    sessionStorage.setItem(KEY, JSON.stringify(builds));
  } catch {
    /* quota: non-fatal in mock mode */
  }
}

const scripts = new Map<string, RunScript>();

/** The build's run script, made once per run. */
export function scriptOf(build: MockBuild): RunScript {
  let script = scripts.get(build.run.runId);
  if (!script) {
    script = runScript(build.run);
    scripts.set(build.run.runId, script);
  }
  return script;
}

/** Why a run waits for a person in mock mode, if it does. */
export type IdpWait = "idp-objects" | "idp-addresses";

/**
 * How far into its run a build is, in ms, and the wait holding it. On an
 * install whose environment IdP is the admin's (`aep:mock:idp-setup`), the
 * run holds before coding until the objects list is confirmed, and before
 * validation until the web app's addresses are; once confirmed it goes on
 * from where it held.
 */
export function clock(build: MockBuild, now = Date.now()): { t: number; wait: IdpWait | null } {
  const raw = now - build.run.startedAt;
  if (!idpScenario()) return { t: raw, wait: null };
  const script = scriptOf(build);
  const h = handedOver(build.projectName);
  const objectsHold = script.coding.created - 1;
  if (raw < objectsHold) return { t: raw, wait: null };
  if (!objectsConfirmed(h) || h.objectsConfirmedAt === undefined) return { t: objectsHold, wait: "idp-objects" };
  const objectsShift = Math.max(0, h.objectsConfirmedAt - (build.run.startedAt + objectsHold));
  const t = raw - objectsShift;
  const addressesHold = script.validation.created - 1;
  if (t < addressesHold) return { t, wait: null };
  if (h.addressesConfirmedAt === undefined) return { t: addressesHold, wait: "idp-addresses" };
  const addressesShift = Math.max(0, h.addressesConfirmedAt - (build.run.startedAt + objectsShift + addressesHold));
  return { t: Math.max(addressesHold, t - addressesShift), wait: null };
}

/** How far into its run a build is, in ms. */
export function elapsed(build: MockBuild, now = Date.now()): number {
  return clock(build, now).t;
}

/** Whether the build's run got past its deploy by `now`: its version runs in Development from there. */
function pastDeploy(build: MockBuild, now: number): boolean {
  return clock(build, now).t >= scriptOf(build).validation.created - 1;
}

/**
 * Whether a deployed web app's addresses are known: some run of the project
 * got past its deploy, or the addresses were confirmed for an earlier one.
 */
export function webAppDeployed(projectName: string, now = Date.now()): boolean {
  return handedOver(projectName).addressesConfirmedAt !== undefined || mockBuilds(projectName).some((b) => pastDeploy(b, now));
}

/** The project's builds as the mock keeps them, oldest first. */
export function mockBuilds(projectName: string): MockBuild[] {
  return read().filter((b) => b.projectName === projectName);
}

/** Whether the build's run has ended by `now`. */
function built(build: MockBuild, now: number): boolean {
  return elapsed(build, now) >= scriptOf(build).end;
}

/** The project's builds, oldest first, each with its status read off its run. */
export function projectBuilds(projectName: string, now = Date.now()): ProjectBuild[] {
  return mockBuilds(projectName).map((b) => ({
    ...b.build,
    status: built(b, now) ? "built" : "building",
  }));
}

export function addBuild(build: MockBuild): void {
  write([...read(), build]);
}

/** The newest version whose run got past its deploy, with its milestone: the one running in Development. */
export function deployedVersion(projectName: string): { version: string; milestoneNumber: number } | null {
  const now = Date.now();
  const deployed = mockBuilds(projectName).filter((b) => pastDeploy(b, now)).at(-1);
  return deployed ? { version: deployed.build.version, milestoneNumber: deployed.run.milestoneNumber } : null;
}

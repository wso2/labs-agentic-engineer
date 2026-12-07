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
import type { ProjectBuild } from "../../features/builds/api/builds";
import { repairOfBody, selectionOfBody, type BuildBody } from "../../features/builds/buildSelection";
import { builtLines } from "../../features/builds/model/changes";
import { buildOffer, type PickRow } from "../../features/builds/model/picker";
import { projectSpecDoc } from "../../features/spec/collab/specDoc";
import { readSpecLines } from "../../features/spec/collab/useSpecLines";
import { deriveWorkspace } from "../../features/spec/model/workspace";
import type { components } from "../../generated/aep-api";
import { addBuild, clock, elapsed, mockBuilds, projectBuilds, scriptOf, type MockBuild } from "../buildsState";
import { designView } from "../designState";
import { framesUntil, runAt, snapshotAt, summaryAt } from "../fixtures/buildRun";
import { mockStallMs } from "../fixtures/codingSession";
import { specView } from "../specState";
import { aeStudioReadRefusal } from "./aeStudio";

type BuildResponse = components["schemas"]["BuildResponse"];
type BuildPreflight = components["schemas"]["BuildPreflight"];
type BuildList = components["schemas"]["BuildList"];
type SpecVersionList = components["schemas"]["SpecVersionList"];
type BuildRunList = components["schemas"]["BuildRunList"];
type CycleBuildList = components["schemas"]["CycleBuildList"];
type BuildLogs = components["schemas"]["BuildLogs"];

// A finished component build's log, served whole: the live tail and the
// expired answers are the real API's, pinned in BuildLogs.test.tsx.
const MOCK_BUILD_LOG = [
  ">> Repository: https://github.com/acme/shop.git",
  ">> Branch: main",
  "#1 [build 1/4] FROM docker.io/library/node:22-alpine",
  "#5 [build 4/4] RUN npm run build",
  "#7 exporting to image",
  ">> Image pushed",
  ">> WorkflowRun annotated successfully (HTTP 200)",
];
type ApiError = components["schemas"]["Error"];

// What each version built answers list-project-versions, off the builds the
// mock keeps. Starting a build answers the contract's POST
// /projects/{projectName}/build, reading the selection (or the provisional
// repair) off its body (buildSelection.ts). The server checks the selection
// against the spec and the design as they are now, as the platform's build
// gate would, and refuses one it cannot build with the gate's 422 detail rows.
//
// The run itself is today's API: the ledger (list-project-builds), the run
// rows (list-build-runs), the run's progress stream (stream-run-progress,
// SSE) and the validation report (get-validation-report), all read off the
// build's scripted run (fixtures/buildRun.ts).
//
// Acme Expenses' first build fails one scenario, the deputy's (F2.4), so Fix
// has something to fix; a repair build passes. For a first build that passes:
//   localStorage.setItem("aep:mock:build-result", "pass")

const FAILING_STORY: Record<string, string> = { "acme-expenses": "F2.4" };

function refuse(status: number, body: ApiError): Response {
  return HttpResponse.json<ApiError>(body, { status });
}

function firstBuildFails(): boolean {
  return localStorage.getItem("aep:mock:build-result") !== "pass";
}

/** Why a picked row cannot be built, as a gate detail row; null when it can. */
function gateProblem(rows: PickRow[], id: string): { field: string; message: string } | null {
  const row = rows.find((r) => r.id === id);
  if (row?.state === "offered") return null;
  const message = row ? `${row.kind === "feature" ? row.name : row.id}: ${row.detail.join(", ")}` : `${id}: not in the spec`;
  return { field: `body.selection.${id}`, message };
}

/** The acceptance files the design wrote for these features: what validation judges them by. */
function criteriaFor(projectName: string, features: string[]): { path: string; content: string }[] {
  return designView(projectName).artifacts.flatMap((a) =>
    a.source.kind === "acceptance" && a.features.some((f) => features.includes(f))
      ? [{ path: a.source.path, content: a.source.content }]
      : [],
  );
}

function newRun(projectName: string, build: Omit<ProjectBuild, "status">, failing: string | null, repair: MockBuild["run"]["repair"]): MockBuild {
  const n = mockBuilds(projectName).length + 1;
  return {
    projectName,
    build,
    run: {
      version: build.version,
      runId: `run-${projectName}-${n}-${Date.now().toString(36)}`,
      milestoneNumber: n,
      features: build.features.map((f) => ({ id: f.id, name: f.name })),
      repair,
      criteria: criteriaFor(projectName, build.features.map((f) => f.id)),
      failing,
      startedAt: Date.now(),
      stallMs: mockStallMs(),
    },
  };
}

/**
 * A repair build of `of`: the same features, working what `of` failed, which
 * re-runs every scenario. Like the server, it refuses a version with nothing
 * failing, and a repair of a repair fixes the version it fixed.
 */
function startRepair(projectName: string, repair: { of: string }): Response {
  const builds = mockBuilds(projectName);
  const fixed = builds.find((b) => b.build.version === repair.of);
  if (!fixed) return refuse(404, { code: "not_found", message: `No version named ${repair.of}.` });
  const failing = fixed.run.failing;
  if (!failing) return refuse(409, { code: "conflict", message: `${repair.of} has no failing scenario to fix` });
  const of = fixed.build.fixes ?? repair.of;
  const version = `${of}.${builds.filter((b) => b.build.fixes === of).length + 1}`;
  addBuild(newRun(projectName, { ...fixed.build, version, fixes: of }, null, { of, stories: [failing] }));
  return HttpResponse.json<BuildResponse>({ tag: version });
}

/** The run row now; while a wait holds the run, it says so (`waiting`, with its reason). */
function waitingRun(script: ReturnType<typeof scriptOf>, build: MockBuild) {
  const { t, wait } = clock(build);
  const run = runAt(script, t);
  if (!wait) return run;
  return {
    ...run,
    state: "waiting" as const,
    waitingReason: wait,
    ...(wait === "external-values" ? { blockingDependencies: ["Xero"] } : {}),
  };
}

/** The build whose run this is, and the build asked for by tag. */
function byRun(projectName: string, runId: string): MockBuild | undefined {
  return mockBuilds(projectName).find((b) => b.run.runId === runId);
}

function byTag(projectName: string, tag: string): MockBuild | undefined {
  return mockBuilds(projectName).find((b) => b.build.version === tag);
}

/** How long the stream may stay quiet before it sends a `tick` (the contract's 15 seconds). */
const TICK_AFTER_MS = 15_000;

/**
 * The run's progress stream: what has happened at once, then the rest as it
 * happens, then `done`. Every frame is stamped with the platform's clock as it
 * is sent, and a stream quiet for 15s sends a `tick`, as aep-api does.
 */
function progressStream(build: MockBuild, signal: AbortSignal): ReadableStream<Uint8Array> {
  const script = scriptOf(build);
  const encoder = new TextEncoder();
  let ticker: ReturnType<typeof setInterval> | undefined;
  let closed = false;
  // Everything that would write again, stopped: on the run's end, on an
  // aborted request, and when the reader cancels, which aborts nothing.
  const stop = () => {
    closed = true;
    clearInterval(ticker);
  };
  return new ReadableStream<Uint8Array>({
    start(controller) {
      let lastSent = Date.now();
      const write = (data: string) => {
        if (closed || signal.aborted) return;
        lastSent = Date.now();
        controller.enqueue(encoder.encode(`data: ${data}\n\n`));
      };
      const send = (frame: object) => write(JSON.stringify({ ...frame, serverTime: new Date().toISOString() }));
      const close = () => {
        if (closed) return;
        stop();
        controller.close();
      };
      signal.addEventListener("abort", close);
      // Frames follow the run's clock, not the wall's: a run held for a person
      // sends nothing new until the hold ends (`clock` in buildsState).
      let sent = 0;
      const pump = () => {
        const t = elapsed(build);
        const due = framesUntil(script, t);
        for (const { frame } of due.slice(sent)) send(frame);
        sent = Math.max(sent, due.length);
        if (t >= script.end) {
          write("[DONE]");
          close();
        } else if (Date.now() - lastSent >= TICK_AFTER_MS) {
          send({ type: "tick" });
        }
      };
      pump();
      if (!closed) ticker = setInterval(pump, 200);
    },
    cancel() {
      stop();
    },
  });
}

export const buildsHandlers = [
  http.get("*/api/v1/projects/:projectName/versions", ({ params }) =>
    aeStudioReadRefusal() ??
    HttpResponse.json<SpecVersionList>({
      versions: mockBuilds(String(params.projectName)).map(({ build }) => ({
        name: build.version,
        features: build.features.map((f) => ({
          id: f.id,
          name: f.name,
          lines: f.lines.map((l) => (l.id ? { id: l.id, words: l.words } : { words: l.words })),
        })),
        productWide: build.productWide,
        heldBack: [],
        ...(build.fixes ? { fixes: build.fixes } : {}),
      })),
    }),
  ),

  http.get("*/api/v1/projects/:projectName/builds", ({ params }) => {
    const builds = mockBuilds(String(params.projectName));
    const summaries = builds
      .map((b) => {
        const { t, wait } = clock(b);
        return { ...summaryAt(scriptOf(b), t), ...(wait ? { waitingReason: wait } : {}) };
      })
      .reverse();
    return HttpResponse.json<BuildList>({ builds: summaries });
  }),

  http.get("*/api/v1/projects/:projectName/builds/:tag/runs", ({ params }) => {
    const build = byTag(String(params.projectName), String(params.tag));
    if (!build) return refuse(404, { code: "not_found", message: `No version named ${String(params.tag)}.` });
    const script = scriptOf(build);
    return HttpResponse.json<BuildRunList>({
      tag: build.build.version,
      milestoneNumber: build.run.milestoneNumber,
      runs: [waitingRun(script, build)],
    });
  }),

  http.get("*/api/v1/projects/:projectName/runs/:runId/progress", ({ params, request }) => {
    const build = byRun(String(params.projectName), String(params.runId));
    if (!build) return refuse(404, { code: "not_found", message: "No such run." });
    return new HttpResponse(progressStream(build, request.signal), {
      headers: { "Content-Type": "text/event-stream", "Cache-Control": "no-cache" },
    });
  }),

  // The component builds a merged cycle started: one web build that finished.
  http.get("*/api/v1/projects/:projectName/builds/:tag/cycles/:cycleId/builds", ({ params }) => {
    const build = byTag(String(params.projectName), String(params.tag));
    if (!build) return refuse(404, { code: "not_found", message: `No version named ${String(params.tag)}.` });
    return HttpResponse.json<CycleBuildList>({
      items: [{ component: "web", buildName: `${String(params.projectName)}-web-1`, status: "Succeeded", completed: true, attempt: 1 }],
    });
  }),

  http.get("*/api/v1/projects/:projectName/components/:componentName/builds/:buildName/logs", () =>
    HttpResponse.json<BuildLogs>({
      complete: true,
      logs: MOCK_BUILD_LOG.map((log, i) => ({ log, timestamp: new Date(Date.UTC(2026, 9, 19, 15, 24, 36 + i)).toISOString() })),
    }),
  ),

  http.get("*/api/v1/projects/:projectName/validations/:tag/cycles/:cycleId/report", ({ params }) => {
    const build = byTag(String(params.projectName), String(params.tag));
    const snapshot = build ? snapshotAt(scriptOf(build), elapsed(build), String(params.cycleId)) : null;
    if (!build || !snapshot) return refuse(404, { code: "not_found", message: "No report for this attempt." });
    // The version validates every feature built in it or before (B4).
    const builds = mockBuilds(String(params.projectName));
    const upTo = builds.slice(0, builds.findIndex((b) => b.build.version === build.build.version) + 1);
    const features = [...new Set(upTo.flatMap((b) => b.build.features.map((f) => f.id)))];
    return HttpResponse.json({ ...snapshot, scope: { features, heldBack: [] } });
  }),

  // The mock's designs declare no platform resource and no cross-project
  // endpoint, so a build has nothing to approve (buildSelection.ts).
  http.get("*/api/v1/projects/:projectName/build/preflight", () =>
    HttpResponse.json<BuildPreflight>({ needsInput: false, needsResolution: false, items: [] }),
  ),

  http.post("*/api/v1/projects/:projectName/build", async ({ params, request }): Promise<Response> => {
    const projectName = String(params.projectName);
    const body = (await request.json()) as BuildBody;
    const builds = projectBuilds(projectName);
    if (builds.some((b) => b.status === "building")) {
      return refuse(409, { code: "build_in_progress", message: "A build is already running for this project." });
    }
    const repair = repairOfBody(body);
    if (repair) return startRepair(projectName, repair);
    const selection = selectionOfBody(body);
    if (!selection || selection.features.length === 0) {
      return refuse(400, { code: "invalid_request", message: "Pick at least one feature to build." });
    }
    const model = specView(projectName);
    const lines = readSpecLines(projectSpecDoc(projectName, model));
    const workspace = deriveWorkspace(model, lines);
    const design = designView(projectName);
    const offer = buildOffer({
      features: workspace.features,
      designedFrom: model.design.designedFrom,
      productWide: workspace.productWide,
      lines,
      dependencies: design.dependencies,
      waitingComments: 0,
      builds,
    });
    const held = [...selection.features, ...selection.productWide].flatMap((id) => gateProblem(offer.rows, id) ?? []);
    if (held.length > 0) {
      return refuse(422, { code: "validation_failed", message: "Not ready to build yet.", details: held });
    }
    const picked = workspace.features.filter((f) => selection.features.includes(f.id));
    const carried = workspace.productWide
      .filter((p) => p.appliesTo === "all" || picked.some((f) => (p.appliesTo as string[]).includes(f.id)))
      .map((p) => p.id);
    const failing = offer.firstBuild && firstBuildFails() ? (FAILING_STORY[projectName] ?? null) : null;
    const build = {
      version: offer.version,
      features: picked.map((f) => ({ id: f.id, name: f.name, lines: builtLines(lines.get(f.path) ?? []) })),
      productWide: carried,
    };
    addBuild(newRun(projectName, build, failing && picked.some((f) => failing.startsWith(`${f.id}.`)) ? failing : null, null));
    return HttpResponse.json<BuildResponse>({ tag: offer.version });
  }),
];

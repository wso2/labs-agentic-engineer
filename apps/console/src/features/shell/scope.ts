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

// Where the reader is, in the shell's terms: at org level (the Dashboard, the
// Projects grid, New project, Skills, Resources), possibly with one of the
// org's cards open over its Page (Settings over the Dashboard, a Skill over
// Skills, a Resource over Resources), or on one of a project's Pages with at most one of its Cards
// open over it (and, on the spec card, the file open in it).
// The rail's active item, whether the chat panel exists, its breadcrumb and
// its scope line all follow from this, so it is worked out once, from the
// router's leaf match, here. Which routes are Pages and which are Cards, and
// the Page each Card is over, are this module's tables
// (design/pages-and-cards.md).

import { chatIssue, MAIN_CHAT, type ChatRef } from "../agent-chat/chatRef";

/** The org's Pages; "other" is an org-level address that is none of them. */
export type OrgPage = "dashboard" | "projects" | "new" | "skills" | "resources" | "other";

/** The Cards drawn over the org's Pages: Settings over the Dashboard, a Skill over Skills, a Resource over Resources. */
export type OrgCard = "settings" | "skill" | "resource";

/** A project's Pages: each is a layout route that draws itself under its Cards. */
export type ProjectPage = "overview" | "builds" | "validations" | "deploy" | "issues";

/** The Cards drawn over a project's Pages, each a route of its own. */
export type ProjectCard =
  | "spec"
  | "design"
  | "questions"
  | "build"
  | "validation"
  | "configure"
  | "sign-in-setup"
  | "issue";

export type ShellScope =
  | { kind: "org"; page: OrgPage; card: OrgCard | null }
  | {
      kind: "project";
      projectName: string;
      page: ProjectPage;
      card: ProjectCard | null;
      /** The spec card's open file (`?file=`), by its key; null on the product page and off the card. */
      specFile: string | null;
      /**
       * The issue in view: an Issue card's (its address), or the one whose
       * chat the Questions card over the Issues Page answers (`?issue=`).
       * Null anywhere else, and for an address that names no issue.
       */
      issueNumber: number | null;
    };

const ORG_PAGE_ROUTES: Record<string, OrgPage> = {
  "/_dashboard/": "dashboard",
  "/projects/": "projects",
  "/projects/new": "new",
  "/skills": "skills",
  "/resources": "resources",
};

const ORG_CARD_ROUTES: Record<string, OrgCard> = {
  "/_dashboard/settings": "settings",
  "/skills/$name": "skill",
  "/skills/new": "skill",
  "/resources/$name": "resource",
  "/resources/new": "resource",
};

/** The org Page each org Card opens over, and closes back to. */
const ORG_CARD_PAGE: Record<OrgCard, OrgPage> = {
  settings: "dashboard",
  skill: "skills",
  resource: "resources",
};

const PAGE_ROUTES: Record<string, ProjectPage> = {
  "/projects/$projectName/_overview/": "overview",
  "/projects/$projectName/builds": "builds",
  "/projects/$projectName/validations": "validations",
  "/projects/$projectName/deploy": "deploy",
  "/projects/$projectName/issues": "issues",
};

/**
 * Each Card route, with the Page it is drawn over. Most Cards have one route;
 * the Questions card has two, since the chat that asked decides the Page (the
 * overview for the main chat, the Issues Page for the Issues chat).
 */
const CARD_ROUTES: Record<string, { card: ProjectCard; page: ProjectPage }> = {
  "/projects/$projectName/_overview/spec": { card: "spec", page: "overview" },
  "/projects/$projectName/_overview/design": { card: "design", page: "overview" },
  "/projects/$projectName/_overview/questions": { card: "questions", page: "overview" },
  "/projects/$projectName/issues/questions": { card: "questions", page: "issues" },
  "/projects/$projectName/builds/$version": { card: "build", page: "builds" },
  "/projects/$projectName/validations/$version": { card: "validation", page: "validations" },
  "/projects/$projectName/deploy/$env/configure": { card: "configure", page: "deploy" },
  "/projects/$projectName/deploy/$env/sign-in": { card: "sign-in-setup", page: "deploy" },
  "/projects/$projectName/issues/$number": { card: "issue", page: "issues" },
};

/** The Page a Card opens over when only the Card is known (the Questions card's default is the overview's). */
const CARD_PAGE: Record<ProjectCard, ProjectPage> = {
  spec: "overview",
  design: "overview",
  questions: "overview",
  build: "builds",
  validation: "validations",
  configure: "deploy",
  "sign-in-setup": "deploy",
  issue: "issues",
};

/** The Card a route draws, the org's or a project's, or null when it draws none. */
export function cardOfRoute(routeId: string): ProjectCard | OrgCard | null {
  return CARD_ROUTES[routeId]?.card ?? ORG_CARD_ROUTES[routeId] ?? null;
}

/** The Page a project Card is drawn over, when only the Card is known (the Questions card's is the overview). */
export function pageOfCard(card: ProjectCard): ProjectPage {
  return CARD_PAGE[card];
}

/** A positive whole number, from an address or a search, or null. */
function issueNumberOf(value: unknown): number | null {
  const n = typeof value === "number" ? value : typeof value === "string" && /^\d+$/.test(value) ? Number(value) : NaN;
  return Number.isInteger(n) && n > 0 ? n : null;
}

/** The scope of the deepest matched route. */
export function shellScope(leaf: {
  routeId: string;
  params: { projectName?: string; number?: string };
  search?: { file?: unknown; issue?: unknown };
}): ShellScope {
  const { routeId, params, search } = leaf;
  if (params.projectName && routeId.startsWith("/projects/$projectName")) {
    const cardRoute = CARD_ROUTES[routeId];
    const card = cardRoute?.card ?? null;
    const file = search?.file;
    return {
      kind: "project",
      projectName: params.projectName,
      // An address in a project that is neither a Page nor a Card (one it
      // does not have) reads as the overview's.
      page: cardRoute ? cardRoute.page : (PAGE_ROUTES[routeId] ?? "overview"),
      card,
      specFile: card === "spec" && typeof file === "string" && file ? file : null,
      issueNumber:
        routeId === "/projects/$projectName/issues/$number"
          ? issueNumberOf(params.number)
          : routeId === "/projects/$projectName/issues/questions"
            ? issueNumberOf(search?.issue)
            : null,
    };
  }
  const orgCard = ORG_CARD_ROUTES[routeId];
  if (orgCard) return { kind: "org", page: ORG_CARD_PAGE[orgCard], card: orgCard };
  return { kind: "org", page: ORG_PAGE_ROUTES[routeId] ?? "other", card: null };
}

const PAGE_TITLE: Record<ProjectPage, string> = {
  overview: "Overview",
  builds: "Builds",
  validations: "Validation",
  deploy: "Deploy",
  issues: "Issues",
};

export function pageTitle(page: ProjectPage): string {
  return PAGE_TITLE[page];
}

const CARD_TITLE: Record<ProjectCard, string> = {
  spec: "Spec",
  design: "Design",
  questions: "Questions",
  build: "Build",
  validation: "Validation",
  configure: "Configure",
  "sign-in-setup": "Sign-in setup",
  issue: "Issue",
};

export function cardTitle(card: ProjectCard): string {
  return CARD_TITLE[card];
}

/**
 * What a message sent from here would be about, for the line above the
 * composer: the Issues area's chat (the Issues Page's) talks about the
 * project's issues, with the Issues agent; the area focused on an issue (its
 * card's chat), about that issue; the design card talks about the design review; a feature open in
 * the spec card narrows it to that feature, and a change reaching past it is
 * made there too; everywhere else in a project, the whole product. That
 * includes a Build or Validation card, the Deploy Page and an environment's
 * Configure card: no agent works on one build, one validation or one
 * environment yet, so they set no Turn scope of their own.
 */
export function chatTopic(
  card: ProjectCard | null,
  openFeature: string | null,
  chat: ChatRef = MAIN_CHAT,
): { topic: string; note: string | null } {
  const issue = chatIssue(chat);
  if (issue !== undefined) return { topic: `issue #${issue}`, note: null };
  if (chat.area === "issues") return { topic: "the project's issues", note: null };
  if (card === "design") return { topic: "the design review", note: null };
  if (card === "spec" && openFeature) {
    return { topic: openFeature, note: "A change that reaches other features is made there too." };
  }
  return { topic: "the whole product", note: null };
}

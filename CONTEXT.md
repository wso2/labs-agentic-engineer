# AEP — Ubiquitous Language

Glossary of domain terms for the Agentic Engineer Platform. Implementation-free:
this file defines what terms *mean*, not how anything works.

## Design agent (`components/dataplane/ae-system-project/ae-studio/ae-design-agent`)

**Skill**:
A unit of procedural guidance — a `SKILL.md` (frontmatter `name` + `description`,
markdown body) — that the main agent may follow while editing a spec bundle. The
turn's Skills come from the workspace's immutable skills snapshot, which the
caller names by ref; bodies never cross the wire. A Skill is *guidance*, not
code: never executed, never uploaded to a model provider.
_Avoid_: plugin, capability, tool (a tool is the agent's executable action, e.g. `editFile`).

**Skill catalog**:
The list of available Skills — `name` + one-line `description` only, no bodies —
appended to the end of the agent's system prompt. It is the agent's index for
deciding which Skills to pull. Progressive disclosure: metadata is always visible,
the body is fetched on demand.

**`loadSkill`**:
The tool the agent calls to fetch a Skill's full `content` by name. The body enters
context only when loaded, and then persists as a tool result in message history.
This is the only way a *catalogued* Skill body reaches the model — the standing
blocks (the org's defaults, the Surface's narration policy) are inlined instead,
and are kept out of the catalog precisely because nothing needs to load them.

**Surface**:
Where the person reading a turn's prose is sitting — the console, or a terminal
in the repository. The right vocabulary belongs to the Surface, not to the Skill:
`design.cell` is exactly the right word for someone standing in the repo and
names nothing on a console user's screen. A Surface names the narration policy
its callers' turns carry, so the shared flow Skills stay byte-identical wherever
they run.
_Avoid_: client, channel, caller (the caller is who dispatches a turn; the
Surface is who reads it).

**Spec bundle**:
The in-memory set of files (a snapshot, keyed by path) the main agent reads and
mutates during a turn. Lives only in the service process; never sent to a sandbox.
_Avoid_: workspace, repo, project.

**Turn**:
One cycle of the main agent: a user instruction plus the current spec bundle in, a
stream of file mutations into the project's **Room** out. Started by one request,
watched over a replayable stream.

**Conversation**:
The agent's thread of turns for one entity: a project, a Skill, a Resource, or the
organization; the chat shows the Conversation of the entity in view. A project has
one current Conversation per Chat view, shared by everyone working on it; the user
may rotate the main chat's, and each rotates by itself at 80 % of the model connection's context window (or past
8 MiB of thread when the connection declares none). The design agent also serves
marketplace Conversations: each belongs to the user who started it, and a user may
hold several (no console page opens one today). Conversations live only in the
design agent's memory, so a pod roll starts a new one.
_Avoid_: session, chat (the chat is the panel that shows a Conversation, not the thread).

## Org skills (`services/aep-api`)

**Org skills repo**:
The per-organization repository that IS the org's skill library — the single source
of truth an agent's Skills are resolved from. The platform seeds it from its own
shipped library and keeps offering updates; the org may edit, add, and remove
skills in it freely.
_Avoid_: skill store, skill database (there is no table — the repo is the record).

**Skill kind**:
**Ownership** of a skill, and nothing else: `platform` (AE-owned), `org`
(the organization's — both platform-seeded defaults and ones it authored), or
`imported` (brought in from a third-party ecosystem). Deliberately independent of
who may edit a skill and of where its updates come from.
_Avoid_: type, category, custom (a retired fourth value that folded into `org`).

**Origin (of a skill)**:
Where a skill's platform-tracked baseline came from, and therefore how its updates
arrive: seeded from the shipped library, or reviewed in from an upstream source.
Orthogonal to ownership — a skill can be the org's to edit while the platform still
offers it updates. Distinct from a Task's **Origin**; the two never appear in the
same conversation, so each is qualified when ambiguity is possible.
_Avoid_: kind (the overload this term was introduced to end).

**Skills manifest**:
The platform-managed record, kept beside the skills themselves, of what the platform
believes about each one — its origin and its baseline. Having no record for a skill
is meaningful: it means the org authored it, so the platform tracks nothing and
offers it nothing.
_Avoid_: index, lockfile, registry.

**Manifest baseline**:
The version of a skill the platform last agreed with the org on — the third point
that lets a comparison distinguish "the platform moved" from "the org edited" from
"both did". Qualified as *manifest* baseline because **Lineage** already uses
"baseline" for Task-generation idempotency.
_Avoid_: original, upstream version, base batch.

**Skill override**:
An org's edit to a skill the platform still tracks. The edit is preserved, never
overwritten — the platform's newer version is offered for review instead. An
override that happens to arrive at exactly the platform's current content is not a
divergence at all: the baseline simply advances.
_Avoid_: conflict, fork, dirty (the org's own edit is a normal act, not a fault).

**Pinned skills**:
The skills a component's build is guaranteed to have loaded, recorded on that
component by the agent that designed it. Deliberately not an exhaustive list of
what a build might consult — the rest of the library stays available, and skills
that turn out to be loaded repeatedly are candidates for pinning.
_Avoid_: required skills, needed skills (both imply the list is complete).

**Design agent**:
The agent that authors and edits a project's spec, design, and Task plan. It reads
skills as guidance for that work, and records which skills each component's build
will need.
_Avoid_: engineering agent (coding is engineering too), architect (a role heading
inside a skill's body, not the agent).

**AE Studio**:
The organization's design workspace: chat with the design agent, the live spec and
the project files. One per organization; the design agent, the Room and every git
operation for that organization run in it, and in nothing shared with another
organization. Its `ae-studio` client is how it calls the platform on the
organization's behalf.
_Avoid_: studio pod, tools pod (name the workspace, not where it runs).

**Coding agent**:
The agent that implements a component — it builds, verifies, and opens the pull
request. It reads skills as guidance for construction. When it calls the
platform, it is the organization's **publisher client**, not a per-cycle token
and not the design agent.
_Avoid_: builder, implementer agent, runner (the runner is the pod it executes in).

**Skill agent**:
The agent that changes a skill with the user, on its Skill card: it edits the card's
draft, and the user saves it. It reads and writes skills; it does not design or build.
_Avoid_: skill editor (the editor is what the user types in).

**Publisher client**:
The organization's confidential Thunder OAuth application. The coding agent is
this client when it calls the platform. One per organization, reused across
cycles.
_Avoid_: Task JWT (a per-cycle bearer, not this identity), M2M client (other
service-to-service apps), design-agent token.

## LLM credentials (`services/aep-api`)

**Default key**:
The organization's Anthropic API key. Every reader uses it — the design agent, the
coding agent, the RCA agent — unless a more specific key overrides it. An org
without one cannot run any agent; there is no platform-provided fallback.
_Avoid_: platform key (the platform provides none), primary key (implies a
secondary that does not exist, and collides with the SQL sense).

**Coding agent key**:
An organization's optional second credential for the coding agent, used by it and
by nothing else: the org's Claude subscription token, the **Org secret**
`coding-agent-key`. A Claude Code coding Job mounts it by reference instead of the
default key; any other coding run keeps the default key. It is an override on the
default key, not a peer: it can only exist while a default key exists, and it
changes which key is billed, never whether an agent can run.
_Avoid_: coding agent token, secondary key, coding LLM credential.

**Reuse**:
The state of an org that has no coding agent key, so the coding agent runs on the
default key. It is the absence of a key, not a stored setting — nothing records
"reuse", and there is no configuration that can claim isolation without a key
behind it.
_Avoid_: shared mode, inherit (nothing is copied — the same key is read).

## Dependencies (`services/aep-api`)

**Platform resource**:
A dependency kind: platform-provisioned infrastructure from a typed catalog
(`resourceType`), approved and provisioned by the user in the console drawer —
e.g. `postgres-cnpg`, `idp-app`. Authored under a component's
`dependencies[]` in `design.json`; resolved against live platform state, never
a stored "connected/not" flag.
_Avoid_: connection (in OpenChoreo that names a consumed endpoint — the
opposite side of the wire).

**External dependency**:
One project's use of an External resource — the *service* the product needs,
named `<capability>-service` (`currency-service`) — defined **once** in its
own directory, `specs/design/dependencies/<name>/`: `dependency.json` holds
the resource (a full copy of the organization's registered one, or one the
project defined itself), this project's provenance, and — while no service is
chosen — `suggestions`, services commonly used for the capability, named from
the design agent's knowledge for the user to pick from, never a choice the
agent made; the contract document sits beside it. A component **references**
it by name only, as a `kind: external` entry in its `design.json`
`dependencies[]`; the platform hydrates the reference from the file when it
reads the design. Resolved when the contract document is on disk, or the copy
names a resource the organization registered (read-time, ADR-0003, never a
stored flag). A resource becomes a dependency only when a project uses it.
_Avoid_: `style` (computed from the contract's type, never stored), `source`
(a copy is the presence of `ref`), `specPath` (a URL was never a contract),
`needsSpec`, `specUrl`, `sources`, `candidates` (researched fits the agent
could not decide between — the agent no longer decides at all) — retired
fields, rejected on write.

**Given (external service)**:
A provider requirements records because the business already holds it: a
Registered External resource of the org (written from the org default, without
a question) or a service the user already uses or must use ("Payments: Stripe —
finance has the account"). A given is a settled Product Decision; the design
turn binds and researches it. A capability with no given stays unnamed in the
PRD, and the user chooses its service on the dependency's definition.
_Avoid_: proposal, recommendation (the agent never proposes a provider),
`*assumed*` on a provider line.

**Derived interface**:
A dependency's contract document the design agent wrote from the provider's
own developer reference — pages that name every operation the design calls,
with parameters and responses — because no document is published. Its origin
is *derived* and every operation names its source page; the dependency reads
resolved, flagged *derived* wherever it appears, and no authorization is
asked. Less than that reference (marketing pages, a partial one, a
third-party tutorial) is an Assumed contract, which asks.
_Avoid_: assumed (that one asks), reverse-engineered.

**Assumed contract**:
A dependency's contract document the design agent wrote from the provider's
documentation because no published document could be found or supplied. Its
origin is *assumed*, and it counts as resolved only under the user's
**acceptance** (recorded on the contract by the platform, never by the agent —
when the user answers *proceed on your assumption* in the resolve flow, or
from the definition's acceptance box for one nobody authorized); it stays
flagged wherever the dependency appears until a real document replaces it.
_Avoid_: stub (that word is the ref-only file that asks for a registry copy),
mock (code; this is a contract the code is built to).

**External resource**:
What a third-party integration *is* — name, description, provider, config-key
schema, its contract document, and (when the organization owns it) consumption
instructions — in the one shape it has everywhere: the organization's registry
record and the `resource` block inside a dependency are the same object. Two
kinds below. The OpenChoreo `ResourceType` *is* the record (ADR-0009).
_Avoid_: "external_resources table" (removed); connection.

**Registered External resource**:
An External resource the organization registered once, with org-held
environment values and **consumption instructions**, so a later project that
needs the same API reuses that name instead of collecting the values again.
A project reuses it by writing a **stub** — the name and a `ref` to it — and
the platform **copies** the record into the project at save, `ref` kept, so
the coding agent reads everything from the repo and follows no link.
_Avoid_: org API, shared secret (the resource is the integration, not the
secret), reference-only dependency (the project holds a full copy).

**Project External resource**:
An External resource defined inline in one project's design when nothing in
the registry fits, or the user asks to reconsider. It belongs to that project:
its environment values are the project's, and it is never offered to other
projects for reuse or counted as a taken name. The organization's Resources
page lists it beside the records, **held by** its project, so the organization
can see what projects define for themselves. Every designed dependency is
project level by default; **Promote to organization** makes it Registered later.
_Avoid_: unregistered external, local external, squatted name.

**Promote to organization**:
The act by which a Project External resource becomes a Registered External
resource. Done from the organization's Resources page, never from the project:
the organization takes the project's resource as its record — name, provider,
keys, description, contract document — and adds consumption instructions and
a value for every environment (a value the project already holds is carried
over). The project's dependency then holds a copy of the record, `ref` kept,
exactly as if it had reused it from the start.
_Avoid_: publish, share, register the project's resource (Register is for a
resource the organization defines from scratch).

**Consumption instructions**:
How a consuming project should use a Registered External resource — distinct
from what the resource *is* (description), never a restatement of it. Only an
organization writes them; a project's copy carries them as a field the coding
agent reads.
_Avoid_: usage notes, description (a different field).

**Contract document**:
The whole document that describes a resource's interface — an OpenAPI or
GraphQL document, or an `sdk.json` manifest — held as a file at each level:
in the organization's registry for a registered resource, beside the
definition for a dependency. Always `{ type, path }`, never a URL: an internet
address is provenance, the place a copy came from. Its **origin** says how the
project's copy arose — from the registry, from the provider's published
document, derived from the provider's documentation, or assumed under the
user's acceptance. The coding agent cuts what its component calls from it at
coding time.
_Avoid_: slice (the design no longer cuts one), spec, interface file.

**Resource scope**:
Whose an External resource is: the organization's (registered, shared) or one
project's (defined inline, invisible outside that project). Chosen late —
project by default, promoted later — never asked at design or configure time.
_Avoid_: visibility, ownership level.

**Resource-type marker**:
A declaration a platform engineer attaches to a resource type in the catalog,
naming a generic consumption behavior that type needs — for example, "using
this resource requires end-user sign-in," or "attach this skill wherever this
resource is used." The platform decides how to treat a dependency by reading
these markers, never by recognizing the resource type's name; introducing a
new resource type, including a new way of doing end-user auth, is a catalog
addition, not a platform change.
_Avoid_: reserved name, well-known type name (no resource type's name is ever
meaningful to the platform itself).

**IdP application**:
A platform resource (`resourceType: idp-app`) representing a per-project
OAuth client on the IdP of the project's environment. Declared under the
same dependency name by both the SPA that signs users in and the service whose
API it protects — the architect proposes it when the spec implies end-user
sign-in; the user approves and provisions it like any other platform resource.
_Avoid_: Thunder application (its name while ThunderID was the only IdP),
connection, caller identity (the retired implicit mechanism this replaces —
see below).

**Platform IdP**:
The IdP people sign in to when they use AE itself, and the issuer of the
platform's own service-to-service tokens. One per install: a ThunderID that AE
installs, or an IdP its admin runs, such as an Asgardeo organization. A
generated app's users never sign in to it; they sign in to the IdP of the
app's environment (see **IdP application**).
_Avoid_: tenant IdP, dedicated IdP; using it for a generated app's sign-in.

**Caller identity** — _retired_:
Formerly an implicit per-component flag describing who calls a service's API.
Superseded by the explicit IdP application dependency: a design.json still
carrying the field is rejected on parse, not silently migrated.
_Avoid_: reviving `callerIdentity` as a design.json key — it no longer parses.

## Security & access (`services/aep-api`)

**`security.json`**:
A project's security design (`specs/design/security.json`) — which Roles this
project uses, what each may do **within this project**, its Test users, and the
IdP application client the platform registers for sign-in. Authored during
design, versioned into the project's `v<N>` tag. It DECLARES Roles rather than
owning them; only the permissions it grants them are this project's.
_Avoid_: Roles document, roles.json, Security document, Security architecture,
security.md, access model, permissions file, RBAC config (it is not
enforcement — it is the declaration the platform provisions from and the coding
agent wires to).

**Role**:
A named group of people on the Platform IdP, reaching an app as a `groups` claim.
A Role is **shared, not project-scoped**: its scope is whatever the IdP's scope
is — cluster-wide while one IdP serves the cluster, narrower once the IdP is.
Two projects naming the same Role mean the same Role, and a person who holds it
holds it everywhere. What a Role may DO is per-project (`security.json`); the
Role itself is not — so a Role OUTLIVES the projects that declare it: dropping it
from a design, or deleting the project, leaves the Role standing.
_Avoid_: group (the IdP's word for what a Role is; use Role in the domain),
permission (a Role is granted permissions, it is not one), scope (an OAuth
concept, unrelated), project role (there is no such thing).

**Role catalog**:
The Roles that already exist on the Platform IdP, read at design time so a design
REUSES an existing Role instead of minting a near-duplicate. Read-only to the
design agent, exactly like the external-resource and platform-resource-type
catalogs it already consults before inventing a name.
_Avoid_: role registry, directory (the directory is the whole user store; the
catalog is the readable list of Roles in it).

**Test user**:
An account on the Platform IdP, holding a Role, that exists so that Role's
behaviour can be exercised — the validation agent signs in as one to judge
role-gated acceptance criteria. Shared on the same terms as a Role, and outliving
a project the same way. Every Role has at least one: the user may name their own,
and the platform supplies any the design does not. Its password is
platform-generated and PUBLISHED in the Roles gate ticket, which is where the
validation agent reads it; a Test user is therefore a disposable account for
agents, readable by anyone who can read the repository, and never a real person's.
_Avoid_: demo user, seed user, service account (a Test user is a person-type
account standing in for a real end user, never a machine identity).

**Roles gate**:
The `provision` gate titled "Provision roles and test users", minted once per
version beside the per-dependency gates and resolved by the platform itself in
the same pass. It is driven by the DESIGN at the tag, not by the Build drawer's
inputs, which is what makes a Role added in v2 actually get created; and it
carries `aep:gate/roles`, not an `aep:dep/` label, so it can never be mistaken
for a dependency's gate. Like every gate it holds the next dispatch while open —
which earns its keep only on failure, when validation would otherwise run
unable to sign in. Before closing, it PUBLISHES every Test user's login as a
comment, under an `<!-- aep:test-users -->` marker: that comment is the
validation agent's source for the credentials it signs in with, and a failure to
publish fails the build rather than sending validation into a run it cannot sign
in for.
_Avoid_: roles issue, provisioning task (it is never agent work — it carries no
`aep` arming label, and nothing may work it).

## Tasks

**Task**:
A unit of work on a project — implement or change a component, remediate an
incident, or perform a platform operation. A Task *is* a GitHub issue in the
project repo (its labels, body, open/closed state); it exists the moment such an
issue exists, regardless of who created it. GitHub is the sole owner of Task state.
_Avoid_: component task, ticket, work item, issue-row.

**Execution**:
One platform attempt at a single kind of **non-agent** work for a Task — build
(merge → build → deploy), ops (a platform operation), or provisioning. Owned by
the platform, referencing the Task by issue number. A retry is a new Execution,
never a mutation of an old one or of the Task. The platform projects Execution
progress onto the Task (labels/comments); never the reverse. **Agent work mints
no Execution**: a coding, conflict, fix or validation dispatch is a run cycle
(below), and the cycle record is the platform's bookkeeping for it.
_Avoid_: attempt, job; calling anything a coding agent does an Execution.

**Milestone run**:
One supervised pass over one milestone — the platform's single dispatch door, and
a first-class domain term (`milestone_runs`, `MilestoneRunWorkflow`). A milestone
sees sequential runs across its life, and a run dispatches its cycles one at a
time.
_Avoid_: execution (a run is not one), pipeline, build (the console's "build" is
the click that starts a run, not the run).

**Run cycle**:
One dispatch within a run — `coding | conflict | fix | validation` — and the unit
the coding agent actually runs as: one ephemeral OpenChoreo `coding-agent` job
Component in the milestone's own project, per cycle, never reused. The cycle
record carries branch, pull-request number and merge SHA, all learned from
webhooks. Its live progress is the pod's log; its history is an observer query
that lasts only as long as the Component is retained.
_Avoid_: execution component (the retired term — a cycle is milestone-scoped, not
task-scoped), task job, run (that is the supervising pass above).

**Executor class**:
The single dimension that routes a Task to its executor: `coding` (fulfilled by a
coding agent, produces a pull request) or `ops` (fulfilled by a platform-operations
executor, e.g. create a database, provision an IdP application). Carried as a label
on the Task.
_Avoid_: task type, sre (a role, not a work class; incident-born code fixes are `coding`).

**Origin (of a Task)**:
Where a Task came from: spec-plan generation, an incident, or a human. Non-routing
metadata — an incident-born Task needing a code fix is still `coding`. Distinct from
a skill's **Origin**, which describes where its tracked baseline came from.
_Avoid_: source (collides with source spec/design version lineage).

**Machine block**:
The versioned, machine-readable document embedded invisibly in a Task's issue body
— the authoritative encoding of its structured facts (component, dependsOn as
component names, lineage, origin, idempotency key). Validated reactively, repaired
when mangled, and re-verified against the design at the moment of use.
_Avoid_: front-matter (a spec-file concept), metadata comment.

**Lineage**:
The spec and design versions a Task was planned from. The idempotency baseline for
incremental task generation — Tasks sharing a design version *are* that plan's batch.
_Avoid_: batch id, baseline batch.

**Command label**:
A label set on a Task by a human or external system to instruct the platform —
the reactive control surface of a Task. Edge-triggered commands (execute) are
consumed by the platform on receipt; level-triggered commands (hold) stand while
present. Only humans/external systems write command labels.
_Avoid_: status label.

**Projection label**:
A label the platform maintains on a Task as a human-facing reflection of derived
state. Written by the platform only, never read back as truth.
_Avoid_: status (as a stored fact).

**Task tool**:
A domain tool registered on the generic agent for planning turns — plan, update,
or close a Task, or set its body. Each call's input is a complete, self-contained
operation; the platform (not the agent) performs it against GitHub.
_Avoid_: file tool (task tools carry domain operations, not file mutations).

**Plan turn**:
A Turn of the generic agent with task tools registered, the spec/design bundle
plus existing open Tasks as read-only context, and planning behavior steered by
a Skill. Its output stream of task tool calls is executed by the platform as it
arrives.
_Avoid_: task generation stream (the legacy two-phase plan/detail orchestration).

**Playground token**:
A short-lived MCP token minted for a human driving the playground locally,
via an endpoint that exists only when explicitly enabled in a local deployment.
Scoped to one org; minted fresh per turn. Never part of the production
authentication story (which remains an open decision).

## Console (`apps/console`)

**Page**:
A console screen that shows an org entity or a list of them: the Dashboard, the
Projects list, the Skills and Resources lists; in a project, its overview, build
history, the Validation ledger, Deploy and Issues.
_Avoid_: view, screen.

**Card**:
One entity opened with the agent, over the Page that lists it: to change it, or,
when it is not the organization's to change, to read and ask about it. Examples: a
project's Spec or Design (over the overview), a Build (over build history), a
version's Validation, an Issue, an environment's Configure (over Deploy), a
Skill, a Resource, the org's Settings. It has its own address, and opening it
sets the Turn scope where the Card has one; a Build, a Validation or an Issue
has none yet.
_Avoid_: modal, dialog, Panel (a different thing).

**Panel**:
A small window over a Page for one short task, used without the agent: the build
picker, Try it. It has no address and leaves the Turn scope as it was.
_Avoid_: Card, modal.

**Chat view**:
The main-panel view whose agent the chat talks to: the Issues Page has its own,
and so does each open issue (on its card); everything else talks to the
project's main chat. Each chat view owns its own Conversation.
_Avoid_: branch, sub-agent (on screen).

**Turn scope**:
What one turn of a Conversation is about, set by the Card in view: a feature, the
whole product, the design review. It focuses the agent and fences nothing.
_Avoid_: scope on its own (Resource scope is a different thing), anchor.

**Dashboard**:
The user's home Page, opened from the logo and shown after sign-in when the
organization has projects. It holds the Alerts: the issues, across all projects,
that need a person.
_Avoid_: home, overview (the overview is a project's Page).

## Project overview

**Stage aggregate**:
One of the three per-stage summaries — spec, build, deploy — a project's status
reports, so the overview renders the whole pipeline from a single read.
_Avoid_: phase (the legacy flat field), pipeline state.

**Spec version**:
The tag a build cuts (`v<N>` unless the user names it): a snapshot of a validated
requirements+design pair, cut at the moment a build starts, whose annotation records
what the build carries (its features, product-wide items and held-back stories).
Implementation lands *after* the version is cut; the version names what the build
implements, not the resulting code state. A **repair version** (`v1.1`) is a point
release of the version it fixes: the same specs, its failures as the work.
_Avoid_: release, build number.

**Open question**:
An entry under `## Open Questions` in a requirements file — a recorded gap in the spec, and
specifically one the agent may not close by assuming: a fact only the user holds. Deliberately
a property of the *document*, not of any conversation. An ordinary one gates nothing — design
and build proceed with it outstanding; a **blocking question** (below) is the exception. An
entry marked *deferred* is one the user has declined for now, which tells the agent to stop
raising it.
A design run's gap check writes one for a call only the user can make; a designed
feature's open questions are answered on the Design card.
_Avoid_: interview question (the agent's live request for the user's input, which is a
mechanism for closing an open question, not the thing itself).

**Dirty (spec)**:
The spec content has moved past the latest spec version in committed truth.
Always derived, never stored — a spec is "approved" exactly when it has a
version and is not dirty.
_Avoid_: draft flag, spec status (as a stored fact).

**Build progress**:
A build run's own task tally (total/done/failed/active), frozen when the run
ends. Describes *that run*; the Tasks page remains the live per-task truth.
_Avoid_: task list (unbounded detail — the opposite of a tally).

**Write target**:
The one environment a project is built, deployed, validated and coding-agented
in: the root of the project's own deployment pipeline — its first promotion-path
source that is never a target, the same environment OpenChoreo auto-deploys to.
A property of the project, not of the org or the platform.
_Avoid_: dev environment, default environment, lowest environment, pipeline source.

**Live version**:
The spec version whose implementation most recently completed a build run —
what the platform reports as live in the project's write target.
_Avoid_: deployed tag (no tag is cut at deploy time today).

## Recreating a product from its code (`code-to-spec`, `seed-project`, `/recreate`)

**Spec bundle**:
An `.aespecs` archive (`aespecs/1`): `manifest.json` (the producer, the
product, the source repository and commit) and the `specs/` tree a developer
skill derived from a product's existing code — the requirements with their
coverage files, `domain-model.md`, and the upstream **dependency definitions**
with their contracts and `assumptions.md`. The platform opens it under fixed
bounds and a path allow-list, holds it to its own readers, and commits it
whole (`seed-project`); the format's authority is
`services/aep-api/internal/platform/specbundle`.
_Avoid_: export, zip of the specs (the manifest and the allow-list are what make it a bundle).

**Seeding**:
Committing a spec bundle into a project's repository in one commit, together
with a `[recreate]` table in the project descriptor. A seeded project never
runs the `/start` kickoff: the descriptor table is what the kickoff reads to
stay held, and what the status poll surfaces as `spec.recreate`. Seeding again
before any turn overwrites the seeded files and drops those the new bundle no
longer holds; after a turn it is refused.
_Avoid_: import (the platform imports nothing it does not validate), migration.

**Recreate**:
The first design of a product recreated from its code: the `/recreate` flow,
which walks the `design` lineup with the seeded dependency definitions as
givens — referenced, never rewritten — and the coverage files as the as-is
context. The console offers it on the design card while the project is seeded
and no design has run; afterwards the project iterates with `/design` like any
other. The create dialog's prompt, which `/start` would have consumed, rides the
first `/recreate` as the **owner's note**, what the recreate keeps, drops or
changes; the skill writes what is requirement-shaped into the requirements
before designing.
_Avoid_: migrate (a database word), import, brownfield design.

## Spec collaboration

**Committed truth**:
The durable, git-stored form of a project's spec bundle — the authority. Every
read that must be correct (a build tag, a plan turn, validation) reads it. There
is exactly one write chokepoint to it.
_Avoid_: saved state, draft store (the live doc is not a draft of it — see below).

**Live doc**:
The ephemeral, co-edited representation of the *same* spec bundle while people (and
agents) are editing it together — a snapshot that exists only while a session is
open. It is a second representation of the committed-truth aggregate, not a separate
aggregate: rejoining reseeds it from committed truth. Not durable on its own.
_Avoid_: draft, working copy (it is not a fork of the truth; it *is* the truth's
live face while a room is open).

**Room**:
One live collaboration session over a single project's spec bundle. While a room is
live for a project, the live doc is that project's spec authority. Every
file-writing **Turn** streams its file mutations into the live doc and commits
nothing itself; the room's committer is the one writer to committed truth.
_Avoid_: workspace, session-id (a room is scoped to one project's spec bundle).

**Room-mode (turn)** — _retired_:
Formerly the special case of a Turn that ran while a room was live. Every
file-writing Turn now writes through the Room, so there is one write path and
nothing to distinguish.
_Avoid_: room-mode turn (say Turn).

## Secrets

**SecretReference**:
An OpenChoreo CR that names a vault path for a secret. It lives in the same
control-plane namespace as the Workload that consumes it. The vault path's
`wc-…` segment (`OrgBaseNamespace`) is a storage key, not that namespace.
_Avoid_: treating OrgBaseNamespace as the SecretReference CR namespace.

**Org secret**:
One of the six secrets an organization holds: `github-pat`, `github-webhook-secret`,
`default-key`, `coding-agent-key`, `ae-publisher-client` and `ae-studio-client`.
Its value lives only in the vault; the platform database records just the name of
its **SecretReference**, and a recorded name means the secret is set. The two
client secrets belong to the org's **Publisher client** and its `ae-studio` client.
_Avoid_: credential (too broad), key (only two of the six hold an LLM credential).

**Platform secret**:
A secret the platform itself needs to run, not any organization's: the
database password, the secrets of the platform IdP's clients, the webhook relay
seed. The installer writes each one once into the platform's own secret
source; the vault holds a copy.
_Avoid_: org secret (that is an organization's), vault secret (the vault holds
only the copy).

## Requirements model (`skills/prd-contract`, `services/aep-api/internal/platform/reqspec`)

**Feature**:
A capability a user would name ("Approvals"), with its own file
`specs/requirements/features/F<n>-<slug>.md` and ID `F<n>`. The unit that is
interviewed, designed, built and validated one at a time.
_Avoid_: epic, module, component (a component is the design's).

**Story ID**:
`F<n>.<m>`: a story's stable ID inside its feature's file. A moved story gets a new ID
that records the old (`F5.1 (was F2.3)`); a retired ID is never reused. Designs,
acceptance tags (`@story-F2.3`) and task issues cite stories by it.
_Avoid_: story number (the flat `#7` scheme it replaced).

**Product-wide requirement**:
A `P<n>` item in `product-wide.md`: a rule more than one feature must meet, with
`Applies to:` naming the features or `all`. A build that carries a feature carries the
P items that reach it.
_Avoid_: NFR, global story.

**Fog**:
The `## Fog` list on the product page: ideas not yet shaped enough to be a feature.
_Avoid_: backlog, parking lot.

**Blocking question**:
An open question closed by `*blocking*`, whose answer would change every story of its
feature (Xero or ADP for a payroll export). The feature waits on it: it is neither
interviewed past it, designed nor built until it is answered.
_Avoid_: open question (the ordinary kind, which gates nothing).

**Assumed line**:
A line closed by `*assumed*`: one the agent decided because the user has not answered
it. The tag is the user's review; it comes off when they confirm or change the line.
The gap check writes them into a feature's Decisions, and a technical decision
carries the same tag.
_Avoid_: proposal, draft line (there are no proposals; edits land directly), agent
decision.

**Basis (of a feature)**:
What a feature's design reads: its file's lines by their words, then the product-wide
items that reach it (`reqspec.Basis`). A feature's design is out of date when its basis
now differs from the basis at the commit its last design read. Confirming an assumed
line or adding a source moves no basis.
_Avoid_: spec hash.

**Built scope**:
What a version validates: every feature built in it or an earlier version, minus the
stories no version has built yet (held back). A feature designed but not built is
listed, not run.
_Avoid_: test scope, oracle (the oracle is every acceptance file; the scope is a subset).

**Regression**:
A scenario that passed in the previous validated version's final attempt and fails in
this one. It gets its own repair issue, labelled `regression`. One that failed there
too is *still failing*; one absent there is a plain failure.
_Avoid_: recurrence (a later attempt of the same version meeting the same failure).

## Design review (`specs/design/review.json`, `apps/console`)

The loop is Design → Address comments → Build (ADR-0051); the review state is one file in
the spec repo (ADR-0052). The console's words for each term are in
`apps/console/design/lexicon.md`.

**Design review**:
The Design card: the files a design run generates, in the order it makes them, each
reviewed like a file in a pull request (ticked Checked and commented on from its title
line), with the comments sent together by Address comments. Nothing is approved: Build is
the only decision, and nothing on the review blocks it.
_Avoid_: design approval, sign-off.

**Gap check**:
The first step of a design run. The agent walks each actor's work from an empty database
to find what the built product must do that no requirement says, and closes each hole:
with an assumed line in the feature, with a technical decision, or with an open question.
_Avoid_: review, validation (both judge what exists; this finds what is missing).

**Technical decision**:
A line in `specs/design/decisions.md`: a choice the design made between real options that
only an engineer would notice. It is tagged with the artifact it shapes and the features it
serves, and stays `*assumed*` until the user confirms it. A choice a product user would
notice is a requirement instead. A fact about an outside service is that dependency's
assumption (`assumptions.md`).
_Avoid_: ADR, design note.

**Prototype**:
The clickable mock of one web application: React on the prototype kit, made by Design
and reviewed on the Design card. Build implements it as the app's screen brief and never
imports or copies it.
_Avoid_: wireframe (retired), mockup.

**Checked**:
A reviewer's tick on one design file, stored as the file's content hash when ticked, so a
new revision unticks it. Like GitHub's Viewed, it records that someone looked, not that the
file is right, and it gates nothing. One tick per file, shared by everyone.
_Avoid_: approved, accepted, reviewed.

**Review comment**:
A comment on one design file in `review.json` (on a prototype, also its screen and
elements). A **draft** (Pending in the console) waits for Address comments; **sent** is
with the agent; **addressed** carries the agent's one-line reply and the revision;
**reopened** goes back in the next batch. On an ambiguous comment the agent writes a
**question** and leaves it sent; the user's **answer** reopens it.
_Avoid_: feedback (the retired prototype batch), annotation, pin.

**Address comments**:
The design run that takes every waiting comment at once (`/address-comments`, a branch of
the design skill). It starts at the earliest file any comment touches, regenerates
downward in generation order, and replies to each comment. It is the only way a comment
reaches the agent.
_Avoid_: Send to agent, revise, feedback turn.

**Revision (of a design file)**:
How many completed agent turns changed the file (`artifactRevisions`); the run that makes
it writes revision 1. Shown on the file's title line, and named in the agent's replies.
_Avoid_: version (a spec version is a build's tag).

**Wireframes** — _retired_:
`wireframes.dsl`, the per-web-application sketch Design drew and Build read until the
prototype replaced it (ADR-0051). It is neither written, read nor accepted.
_Avoid_: wireframe for a prototype.

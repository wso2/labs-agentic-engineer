# Glossary — domain terms

# Lab AEP — Domain Glossary

> Living glossary for the lab-aep codebase. Captures shared language
> between the platform, OpenChoreo (OC), wso2cloud, and Agent Manager (AM)
> reference. Not a spec — terms only. Implementation decisions live in ADRs.

---

## Plane and namespace topology

### `org NS` (CP) — `wc-<orgUUID8>-<orgHash8>`
The OpenChoreo control-plane namespace minted **once per organization** when
the org subscribes to a product. Created by wso2cloud's `ou` service
(`backend/core/internal/ou/util/namespace.go::GenerateNamespaceName`) via the
OC CP API. Project, Component, Workload, and ReleaseBinding CRs live here on
cluster `cloud-dp-oc-cp`. Local OSS uses the OC org handle (`default`) as
this CP namespace. The `wc-…` string is *also* the vault path segment
(`OrgBaseNamespace`); that is not automatically the SecretReference CR
namespace — see SecretReference.

### `org-env NS` (DP) — `wc-<orgUUID8>-<orgHash8>-<env>`
The data-plane namespace minted **once per (org, env)** by wso2cloud's `ou`
service, iterating over every `Environment` CR present in the bootstrap CP
directory. Today the only env is `default`. Holds user-app runtime
workloads on cluster `cloud-dp-oc-dp`.

### `workflows NS` (WP) — `workflows-wc-<orgUUID8>-<orgHash8>`
The workflow-plane namespace on `cloud-dp-oc-ci`. **Hosts aep's
`dockerfile-builder` WorkflowRuns** (image builds — exactly WP's purpose).
Coding-agent work never runs here and no longer runs as a WorkflowRun at all: a
run cycle is an OpenChoreo Component, and its Job renders into the project's
release NS on the DP.

### `release NS` (DP) — `dp-<orgPrefix>-<projectPrefix>-<env>-<hash>`
The component-release sub-namespace minted by OC's `renderedrelease-controller`
per `ReleaseBinding`. Holds the rendered user app pods **and** the rendered
coding-agent cycle Jobs: a cycle's ephemeral `coding-agent` Component binds to
the project's `default` environment, so OC renders its `batch/v1 Job` and
the ExternalSecrets it needs here, beside the project's own workloads.
App-factory writes nothing into this namespace directly — every create and
delete goes through the OC API on the CP.

---

## Project model

### `OC Project`
A logical grouping inside the **org NS** (CP), identified by labels on
Component/Workload CRs. **Not a Kubernetes namespace.** Multiple OC Projects
share the same org NS and the same org-env NS — credential
isolation is per-org, not per-project.

### `aep Project` (Postgres)
The platform's own project entity (`ComponentTask.ProjectID`, etc.).
One-to-one with an OC Project; the link is the OC Project name (a project
handle).

---

## Secrets

### `SecretReference`
An OpenChoreo CR (`openchoreo.dev/v1alpha1`) that points at a KV path in the
central secret backend. It **must live in the same control-plane namespace
as the Workload/ReleaseBinding that `secretKeyRef`s it** — OpenChoreo
ReleaseBinding collect looks up the CR in `releaseBinding.Namespace`, not
in the vault path. On local OSS that CP namespace is the OC org handle
(`default`); on cloud it is the org NS. `OrgBaseNamespace` (`wc-…`) is
only the vault path segment (`user-app-secrets/<wc-…>/<name>`). Do not
author the CR into `wc-…` unless that is also the Workload's CP
namespace. ESO materializes the reference into a K8s `Secret` in the
consuming-plane NS. Only the reference (KV path) crosses plane boundaries;
the value never does.

### `GitSecret`
An OpenChoreo CR for build credentials, bound to `ClusterWorkflowPlane/default`
in AM's pattern. App-factory's path for GitHub PAT delivery to the build pod.

### `SM API` — Secret Manager API
The platform secret backend service. **WriteOnly** — `GetSecretWithValue`
returns `ErrNotSupported`. Authorizes via inbound user JWT. Implements
`ManagesSecretReferences()=true` — the server itself owns
`SecretReference` CR creation, so the calling BFF must not author SRs in
addition.

- **Server source:** `wso2cloud/backend/secret-manager-api/` (full Go
  service with its own Dockerfile, `cmd/secret-manager-api/main.go`).
- **Client library:** `agent-platform/agent-manager-service/secrets/`
  (the Go HTTP client that the BFF calls).

AEP selects one secrets provider per process (no fallback chain):
- **Cloud / overlay:** SM-API HTTP client (`ManagesSecretReferences()=true`) —
  the server owns `SecretReference` CR creation.
- **Local / OSS:** OpenChoreo's Secret API (`ManagesSecretReferences()=true`)
  — OpenChoreo writes the value to the target plane's secret store and creates
  the `SecretReference` in the Workload control-plane namespace. See
  `services/aep-api/design/composition-seam.md`.

### `OpenBao`
HashiCorp Vault fork. The local/OSS secret store behind OpenChoreo's planes
(their `ClusterSecretStore`). Neither aep-api nor aectl talks to it: aep-api
stores secrets through OpenChoreo, and aectl writes the platform's own
secrets into a Kubernetes Secret (`aep-platform-secrets`) that the platform
chart's PushSecret pushes to that same store, whose name aectl reads from the
plane. Cloud overlay may use a different
backend via SM-API.

### `effective-key` — retired
The git-service endpoint that returned the org's Anthropic key for the spec
agents. aep-api never reads the key: the org's `default-key` Org secret is
mounted into the org's `ae-design-agent` env by reference when the key is saved;
the pod rolls.

---

## Workflow dispatch

### `ClusterWorkflow`
An OC cluster-scoped CR that defines a reusable workflow template. App-factory
authors one: `dockerfile-builder` (image build). Coding-agent work is **not** a
ClusterWorkflow — it uses the per-org job ComponentType defined below.

### `coding-agent` ComponentType
The **namespaced, per-org** OC ComponentType (`workloadType: job`) the BFF seeds
into the org NS and lazily re-seeds at dispatch, so a pre-rollout org works on
first use. Every run cycle — `coding | conflict | fix | validation` — is one
ephemeral Component of this type in the **milestone's own project**, so OC
renders the cycle's `batch/v1 Job` into the project's release NS and materialises
its ExternalSecrets from the org's secret store (refs only; the BFF writes no
secret material). The type pins the cost envelope: `backoffLimit: 0`,
`activeDeadlineSeconds` (by default 5h for a coding cycle, 2h for a validation
cycle; `CODING_AGENT_DEADLINE`, `CODING_AGENT_VALIDATION_DEADLINE`),
`ttlSecondsAfterFinished`, and schema-bounded CPU/memory requests and limits.
The type name is also the key wso2cloud's entitlement gate reads
(`job/coding-agent`, `coding-agent`): a create over the org's cap answers `402`,
which the platform reports as a **blocked** run, never a failed one. Not a
`ClusterComponentType`, and never seeded through wso2cloud's
org-default-resources bootstrap. Design:
`services/aep-api/internal/delivery/codingagent/design/oc-job-dispatch.md`.

### `WorkflowRun`
An OC CR that instantiates a `ClusterWorkflow`. The OC `workflowrun-controller`
projects it onto the appropriate plane via the `ClusterWorkflowPlane` mTLS
bridge.

### `ClusterWorkflowPlane`
The OC primitive that tells the `workflowrun-controller` **which cluster** to
project a WorkflowRun onto. Points at the CI cluster (`cloud-dp-oc-ci`), which is
where aep's image builds belong. Nothing about coding-agent dispatch depends on
it any more.

### `spec.resources` (on ClusterWorkflow)
The template block for per-run resources (`ExternalSecret` for credentials) that
OC projects alongside the workflow. Verified working on dev cloud for
agent-platform. **Not relevant for aep's coding-agent** — a run cycle is a job
Component, and its ExternalSecrets are rendered by the `coding-agent`
ComponentType from the org's secret store.

### `cluster-gateway-proxy`
A wso2cloud-team-owned HTTP→DP-cluster reverse proxy
(`wso2cloud/backend/cluster-gateway-proxy/`, deployed in
`openchoreo-control-plane` on `cloud-dp-oc-cp`, also exposed externally
at `cluster-gateway-proxy.openchoreo.dp.${cloud_base_domain}`). Forwards
namespace-scoped K8s API calls to a DP cluster via OC's cluster-gateway +
cluster-agent WebSocket tunnel. Allowlist-gated by
`CLUSTER_GATEWAY_PROXY_ALLOWED_CRS`. **Enforces no authentication today**
— middleware chain is logger-only; the `JWKS_URL` env var on the deployment
is dead config. Network-level isolation (in-cluster service URL +
HTTPRoute) is the actual protection.

The wso2cloud `ou` service is its caller — it dispatches per-org bootstrap to DP
**without any `Authorization` header**, only `X-Correlation-ID`
(`wso2cloud/backend/core/internal/ou/repository/cpapi.go`). **App-factory is not
a caller.** Its BFF reaches no cluster directly: cycle Jobs are OC Components
created and deleted through the OC API, their status comes from the OC resource
tree, and their live logs come from the OC resource-logs endpoint. aep-api holds
no Kubernetes client and no `CLUSTER_GATEWAY_PROXY_URL`.

### `AEP_BFF_TO_REMOTE_WORKER` — **legacy, unused**
Pre-provisioned Thunder OAuth2 M2M client (client_credentials grant) in
cloud's platform-idp, secret in Vault as
`aep-bff-to-remote-worker-client-secret`. **Provisioned for the
now-removed long-lived `remote-worker` service component**; not used by the OC
job-Component dispatch that replaced it. A cycle pod authenticates to aep-api
with the org's publisher `client_credentials` token (MCP and internal
callbacks); app-factory calls no proxy. Kept in the deployment configs as
historical bookkeeping; consider for cleanup later.

---

## Identity and tokens

### `Thunder`
WSO2's IDP. Issues OIDC tokens for users and client-credentials tokens for
service-to-service. The cluster runs it in **two tiers**: one **platform IdP**
and one **environment Thunder** per `(org, environment)`. See
`deployments/design/two-tier-thunder.md`.

### Platform IdP (T1)
The IdP people sign in to for the platform's consoles, the issuer of the
platform's service-to-service tokens, and the issuer OpenChoreo's control plane
is configured with. One per install. It is either a ThunderID in the cluster on
which `aectl` registers AE's clients (`platform.idp.clients: thunder`; on a
local cluster, release and namespace `thunder`, installed by
`deployments/scripts/setup-env-for-aectl.sh`), or an IdP outside the cluster
that its admin runs, such as an Asgardeo organization (`imported` or
`asgardeo`). A ThunderID here is owned by neither product: each publishes its
own bootstrap bundle (AEP's is `deployments/single-cluster/thunder-resources/`)
and the installer composes the documents ThunderID keeps only one of. The users
of a generated app never sign in here: see **Environment Thunder (T2)** and
**IdP application**. ADR-0027, ADR-0028, ADR-0054.

### Environment Thunder (T2)
One ThunderID per `(org, environment)` — release and namespace
`thunder-<org>-<env>`, issuer `http://<env>-idp.amp.localhost:8080`, installed
by `aectl platform install` (`tools/aectl/internal/envidp`). It holds what
belongs to what is *deployed* in that environment: generated apps' end-user
identity, and the roles and test users a version declares. It trusts the
platform IdP as an issuer only where that IdP is a ThunderID `aectl`
administers (ADR-0054, decision 7), and it is never interchangeable with it — a
platform token is refused at an environment's gateway. ADR-0029.

### IdP binding record
How an environment says which IdP is its own, and how each consumer reaches it:
ConfigMap `idp-binding-<org>-<env>` (selected by
`aep.wso2.com/kind=idp-binding` + `/org` + `/env`), the credential mirrored
as a Secret into `idp-app-operator-system` for `idp-app-operator` and stored
through OpenChoreo's Secret API as `idp-binding-<org>-<env>` for `aep-api`,
and the non-secret half projected onto the OpenChoreo `Environment` as
`aep.wso2.com/idp-*` annotations (with `aep.wso2.com/thunder-system-resource-identifier`,
which only a ThunderID has). Nothing derives an issuer from a name; everything reads the record.

### Environment gateway
The API Platform gateway for one environment — `api-platform-<org>-<env>` in
namespace `<org>-<env>`, installed by
`deployments/scripts/setup-environment-gateway.sh`. Its only Thunder keymanager
is the T2 named in that environment's binding, so it is where a managed API's
authentication is terminated against that environment's identity and no other.
The `api-configuration` trait stamps `restapi-target: api-platform-<org>-<env>`
on every RestApi; `aep-api` derives the same host in
`internal/projects/gateway_address.go`.

### IdP application
A `platform-resource` dependency (`resourceType: idp-app`) representing a
per-project OAuth (PKCE) client registered on the **environment's** Thunder.
Declared under the *same* dependency name by both the SPA performing sign-in and
the service whose API it protects. Provisioned like any other platform resource
— via an `IDPApplication` CR reconciled by the in-repo `idp-app-operator`
against Thunder's admin REST API — never by an application-plane component
calling Thunder directly. The operator resolves its target per CR from the
binding record for the CR's `(org, environment)`; a CR with no binding registers
nowhere and says so. Formerly called a *Thunder application*.

### `callerIdentity` — retired
The implicit per-component field this dependency replaces. Design agents no
longer emit it, and the design.json codec's `DisallowUnknownFields` decoding
rejects any design still carrying the key rather than silently dropping or
migrating it — such files must be hand-edited before they parse again.

### `M2M client secret`
A `client_credentials` OAuth client provisioned in Thunder for service-to-
service auth (e.g. `AEP_BFF_TO_PLATFORM_API`,
`aep-bff-to-remote-worker-client-secret`). Stored as a SecretReference
sourced from Vault on cloud; a literal env var locally.

### `Publisher client`
The organization's Thunder confidential OAuth app (`aep-publisher-{org}`).
The coding-agent Job authenticates to aep-api as this client
(`client_credentials`) for platform callbacks and MCP — local and cloud.
Distinct from other M2M clients and from AE Studio's
`ae-studio` client.

### `Task JWT` — retired
The BFF no longer mints identity JWTs and serves no JWKS
(`/auth/external/jwks.json` is 404). The coding-agent Job's bearer is the
organization's publisher client token (`client_credentials`), a Thunder token
that aep-api verifies against Thunder's published keys; a JWT signed by any
other key is rejected with 401.

---

## Source repositories (reference layout, all under `wso2/software-factory/`)

- `lab-aep/` — this repo. Platform code.
- `agent-manager/` — OSS open-core AM (the reference "right way"). Source of
  the `secretmanagersvc` interfaces.
- `agent-platform/` — Enterprise AM superset deployed on WSO2 Cloud. Source
  of the `secret-manager-api` provider (private overlay artifact).
- `wso2cloud/` — wso2cloud platform code. `backend/core/internal/ou/` is the
  org-unit provisioner; its `util.GenerateNamespaceName` is the canonical
  source of the `wc-<orgUUID8>-<orgHash8>` shape.
- `wso2cloud-deployement-main/` — GitOps repo for cloud deployments. Holds
  aep's release-bindings, ClusterWorkflow CRs, Vault SecretReference
  definitions.
- `openchoreo/` — OC source. Authoritative for what
  `ClusterWorkflow`/`WorkflowRun`/`SecretReference`/`GitSecret` actually mean.

---

## Dependency management

### Dependency kinds
`component` (sibling in the same project), `org-service` (another project's
org-published component, addressed by project-prefixed catalog name),
`external` (third-party service consumed via configured values), and
`platform-resource` (platform-provisioned infrastructure from a typed catalog,
e.g. `postgres-cnpg`, `idp-app`). Authored in
`specs/design/components/<name>/design.json`
under `dependencies[]`. The word **connection** is banned for these concepts —
in OC it means a consumed endpoint (WorkloadConnection), the opposite side.

### Resource-type marker
A PE-authored label or annotation (the `aep.wso2.com/` prefix) on a
`ClusterResourceType`, telling aep-api which generic consumption behavior a
`platform-resource` type needs — `role: end-user-auth` (stamp
`exposesAPI.auth` on dependents), `consumer-url-env-config` /
`consumer-url-path` (patch the consuming web-app's callback URL into an
env-config key), `skill` (auto-attach a named skill to the design). aep-api
keys behavior ONLY on markers, never on a `resourceType` name — adding a new
type, including a new auth flavor, is a cluster install plus a skill, never
an app-factory code change. See [ADR-0007](decisions/ADR-0007-metadata-driven-resource-consumption.md).
_Avoid_: reserved name, well-known type name (no `resourceType` value carries
platform-level meaning; see ADR-0007's rejected alternatives).

### External resource registry
The org-namespaced OpenChoreo `ResourceType` (ADR-0009). Domain terms live in
[`CONTEXT.md`](../CONTEXT.md): **Registered External resource**, **Project
External resource**, **consumption instructions**.

A Registered External's values are org-held (org-catalog vault path); a Project
External's values are per-project. Secret bytes never leave the secret store.
After aep-api restart the ResourceType still marks Registered (ADR-0021). The
design agent discovers rows via MCP `list_external_resources`.

### Unset
A declared external dependency config key authored on its binding with an empty
value. Nothing stands in for the value, so do not call it a placeholder. For a
secret key, the corresponding empty value is the binding's `secretStorePath`.

### Configured
Every config key the design currently declares for an external dependency has a
non-empty value. This is distinct from OpenChoreo binding **Ready**, which remains
true while values are unset; use `configured` for the AEP value state.

### Proceed-gate
`design/save` refuses (409) while any dependency is unresolved, naming the
component, dependency, and reason.

### Deploy gate
The milestone run's refusal to promote until every external dependency is
**configured** and every platform resource is provisioned (ADR-0023). It is not
a build gate: Build never blocks on a value, the coding agent runs with its env
vars defined and empty, and values are collected on the builds page meanwhile.
The two blockers are kept apart because they are different facts — a resource
still provisioning is the platform working, so the stage polls; an unconfigured
dependency is a person who has not acted, so the run parks in `waiting` with
reason `external-values` and names what it is waiting on. A Registered External
is outside the gate: its values are org-held and no project surface could clear
it.

---

## Milestone execution

> The decision and its costs:
> [ADR-0011](decisions/ADR-0011-milestone-is-the-unit-of-execution.md). The
> mechanism: `services/aep-api/internal/delivery/README.md`.

### Milestone
The GitHub milestone titled after a `v<N>` spec tag. It **is** the version:
the delivery increment and the version's ledger both. Its **number** is the
platform key everywhere — titles are renamable, and GitHub's title filters are
case-insensitive while its create-uniqueness is not, so a `?tag=` query
resolves number-through-run-rows and never matches a title.

### Milestone run
One supervised pass over one milestone — the platform's single dispatch door.
Kind is `dev` (delivers a version), `task` (a defect inside a delivered version)
or `validation` (re-judges a shipped one) — every platform predicate is written on
it, and only `dev` takes the one-build-per-project mutex. Origin (`spec-build`,
`incident-adoption`, `revalidate`) records where the run came from. State is
`planning | waiting | running | succeeded | failed | cancelled | blocked`.
`planning` is the fill window — the row is admitted (arming the mutex) before its
milestone is written, so it names work the platform is doing; `waiting` is the
unbounded wait, where something outside the platform is needed; `blocked` is
terminal and is not a failure — the org has no agent concurrency slot left.
A `waiting` run may carry a **waiting reason**: empty for the ordinary
between-cycles park, `external-values` for the [deploy gate](#deploy-gate), which
also names the dependencies it is blocked on so the console can link to them.
A milestone sees **sequential** runs across its life, so the workflow id is reused.
A run dispatches its cycles **one at a time**, so an org's concurrent-agent
entitlement counts in-flight milestone runs rather than tasks.

### Cycle
One dispatch within a run: `coding | conflict | fix | validation`. The cycle
record is where branch, PR number and merge SHA live, all **learned from
webhooks** — the agent derives its own branch identity, so the platform is
never told at dispatch. The run's loop POSITION is read from its latest cycle;
it is never stored as a phase enum, because fix and conflict cycles re-enter
earlier phases.

A cycle is also the **unit the coding agent runs as**: each one dispatches
exactly one ephemeral `coding-agent` job Component into the milestone's project,
never reused across cycles. While its pod lives, progress is the pod's own log
read through the OC API. Once the pod is gone, the cycle's log is an observer
query filtered on the Component UID the cycle stored at dispatch: by component
scope while the Component exists, by project scope once it is deleted. Every
closed cycle's Component is **deleted at settle**: its Job is suspended, and
once no pod is left (two no-pod reads a grace apart) the Component goes, which
frees the org's entitlement slot. The cycle's log stays readable
(`recording: kept`) until `OBSERVER_LOG_RETENTION` after it ended, then reads
`expired`; `unavailable` means only that a recent read failed. The platform
keeps no second copy beyond the observability plane.

The console calls one of these a **build session** — the same object, under a
name that reads as a unit of work rather than as loop machinery. The rename is
copy only: the model, the wire, the routes and the budgets all stay `cycle`
(`RunCycle`, `cycleCeiling`, `cycle-ceiling`, `/cycles/{cycleId}/builds`). The
bare word *session* never means this — that belongs to the spec-collaboration
Room.

A cycle also records what the merge policy decided about its pull request:
`resolves` (the matched agent-work issues, i.e. what the merge closes — the only
durable answer to "what did this cycle work", since the boundary read the
supervisor dispatches on returns counts), and `mergeVerdict` +`mergeReason` when
something decided against merging (`declined` by the policy, `refused` by the
host).

### Crew
The agents of ONE cycle, arranged as the tree the runtime declared, each carrying
how long it has been going and how long it has been quiet. Built by
`buildCrew(events, now)` in `@aep/progress-view` and rendered by the console's
crew view ([`design/crew-view.md` at `classic-console`](https://github.com/wso2/labs-agentic-engineer/blob/classic-console/apps/console/design/crew-view.md)); the playground reads the same
model, so a run looks the same wherever it is watched.

A crew is not a log. The feed answers *what happened*; the crew answers *who is
doing what, and is anything stuck* — which a flat log cannot, because a stall on
a log surface is indistinguishable from a log that has scrolled. Every member
carries a **state**: `working` while events arrive, `waiting` while it is blocked
inside a FOREGROUND agent it spawned (never idle, and never a warning — the
silence is explained by a row one level down), `stalled` after 60 seconds of
silence with a tool call still unanswered, and `done | failed | cancelled` once
the runtime says so. **Silence is never a verdict**: an agent quiet for ten
minutes with nothing outstanding is still `working`, with the age stated beside
it.

The counterpart view over the same model is the **timeline** — one lane per
agent on the cycle's own time axis, each lane split into the stretches its agent
worked and the stretches it spent blocked. That split is the point: a lead that
took 55 minutes is not slow if 41 of them were one spawned agent.

A **crew of one** is not a crew, and gets neither tree nor lanes — a validation
cycle runs a single validator, and the tree would be chrome around a fact
already on screen.

### Arming label
`aep`, and it says one thing: something may work this issue. It carries no
meaning about WHAT the work is — that is the kind — and it is also the
GitHub-side **adoption** trigger, so a human stamping it hands an issue to the
agent. Platform-written labels come back as webhook echoes and are dropped by
sender, which is what keeps arming a human act.

### Kind
Exactly one per issue, and the axis every routing predicate tests **positively**:
`development` (planned work from the spec), `bug` (a defect, from anywhere),
`conflict` (a pull request that will not merge), `validation` (judge the deployed
system), `provision` (a dispatch gate). A `bug` also carries a **source** —
`src/user`, `src/incident`, `src/validation`, `src/build`, `src/deploy`, absence
reading as `src/user` — which says who found it.

### Working set
Open, armed issues in the milestone whose kind the loop works: `development`,
`bug` or `conflict` for a build run; `bug` or `conflict` alone for a bug-fix run,
which works the deployed version and must never pick up the work of the version
being built — a build that gave up leaves its plan open, and only another build
may continue it. A **validation** run has none at all. A run settles when its own
working set is empty; the verdict is a separate run's answer about the version.

### Build issue
The one `development` issue a version's plan mints into its milestone, titled
`Build <version>` (ADR-0050). Its body is an ordered checklist of **items**
plus the version's facts (`Product-wide:`, `Held back:`), and nothing the
specs already say. The plan turn writes the checklist with `planBuild`; the
plan tap mints the issue when the turn completes, with dedupe key
`build:<project>:<milestone>`. It closes when a pull request `Resolves` it
with every item ticked. It replaces the per-feature-per-component Tasks of
ADR-0041 decision 4.

### Item
One line of a build issue's checklist: `foundation` (shared setup and the
carried product-wide items), a carried feature (`F2`), or `spec` for a version
that carries no features. The coding agent works items in order, one wave of
build subagents per item (one per component it names), one commit per item
ending `(#<issue> <item>)`. A tick (`- [x]`) is the item's done-ness: the run's
no-progress rule counts the unticked items (`OpenBuildItems`), and a restart
skips items whose commit is on the branch.

### Advances
`Advances #N` in a pull request body: a coding cycle finished some items of
the build issue and not all. The merge policy admits it only for the
milestone's build issue, and GitHub does not treat it as a closing keyword,
so the issue stays open for the next cycle. The coding counterpart of
`Validates #N`.

### Halted issue
Work a FAILED run could not finish, stamped `aep:halted` with a comment naming
the terminal reason. The reconcile sweep skips it, which is what makes a budget
mean something: open work on a milestone with no live run is otherwise
indistinguishable from work nobody started, so the run that gave up would be
replaced within a tick by one with fresh budgets. Cleared by a rebuild, or by a
person removing the label.

### Acceptance oracle
Every `specs/validation/acceptance/<slug>.feature` in its JUDGING role — the
source of truth a validation run grades the deployed system against. *Oracle* names what the set
DOES, not what it is: the console calls the documents themselves the **Acceptance
criteria** (`apps/console/design/lexicon.md` holds that mapping), and one
`Scenario:` inside them is an **acceptance criterion**. Different axes, so both
words are correct and neither is a leftover. Authored from the requirement prose
alone by the `acceptance-criteria` skill, deliberately blind to the design and the
code it will grade — one file per capability, and the scenario text IS the test
(ADR-0029). A version with no acceptance oracle has nothing to validate: no
validation task is filed, nothing will ever judge it, and the verdict settles
`skipped` rather than staying silent.

### Green ending
The only thing that CLOSES a milestone: zero open working-set issues **and** a
terminal verdict on the version's newest validation run. A **build** settling at
deployed-green therefore leaves the milestone OPEN — the version is deployed and
unjudged, and the validation task it just filed is what judges it; the exception is
a version with no acceptance oracle, where no task is filed, nothing is coming, and
the milestone closes. A **validation** run settling succeeded closes it. A **bug-fix**
run never does, and no FAILED run of any kind does, because the way forward from a
failure is more work in the same version. Milestone state is display only —
nothing branches on it — except through one agent-side read: the validation agent
finds its work with `gh issue list --milestone`, which resolves by title and sees
only OPEN milestones, so a milestone closed at the hand-off hides the very task it
was closed over.

### Cancelled issue
Work a CANCELLED run had in flight, closed with a comment and stamped
`aep:cancelled`. Closing it is what makes the cancel stick: the reconcile sweep
starts a run over a milestone's open WORK when no run is live on it, so an issue
left open would have the run restarted within a tick. What a cancel reaches is per
run species — a **build**'s takes everything the increment was carrying, its
dispatch gates included, and closes the milestone with them, because the increment
is abandoned; a **bug-fix** run's takes only its bugs and conflicts and leaves the
version standing. Two populations survive even a build's cancel: the version's
**validation task**, because cancel reverts nothing and that task is a handle on
software still deployed, and the **ledger**, which the platform never touches at
all. Only issues that were OPEN at cancel time are marked,
which is what the marker is for: a build of an UNCHANGED spec reopens exactly them
and clears the label, while work a cycle genuinely finished stays closed. Nothing
is reverted — merged commits stay on `main` and promoted components keep serving.
Compare a **halted issue**, which stays open because that run may be retried.

### Dispatch gate
A `provision` issue. Never agent work — a **dispatch hold**: while one is open
the run dispatches nothing, and a hand-filed one mid-run is a deliberate human
brake. Gates are minted and resolved by `dependencies/provisioning`, and carry no
arming label, which is both why nothing works them and why they are counted on
their own rather than subtracted from the work waiting behind them.

### SRE handoff
The OpenChoreo SRE remediation extension's hand-over to AE. It is intentionally
issue-shaped: the SRE agent may call `ae_search_related_issues` for context and
must call `ae_create_issue` once for any RCA report with an identified root
cause. AE owns classification, dedupe, recurrence, adoption, and coding-agent
dispatch after that create call.

### SRE attention reason
A server-derived reason an SRE issue needs human attention in the Console:
`unverified_fix` for a low-confidence or disarmed fix, `no_change_verdict` for a
terminal `not_planned` code-agent verdict, and `escalated` for repeated
recurrence. The browser renders this field but does not infer it from labels or
issue text.

### Ledger issue
An issue in a milestone that is **not armed**. Part of the version's record;
never worked, never stalling settle, and never written to — a cancel does not
close it and the sweep does not start a run for it, because it is nobody's work
until a human arms it. It may still be classified — a red-main
incident is filed as a `bug` so a human can see what it is — because
classification is not permission. Adding `aep` **adopts** it into the next cycle.

### Terminal reason
Why a non-succeeded run stopped. Each value names exactly ONE failure class —
`redispatch-budget`, `build-retrigger-budget`, `fix-chain-budget`,
`conflict-budget`, `no-progress`, `cycle-ceiling`, `validation-failed` — so a
reason is an explanation rather than a label. A run that settles for anything
outside this list is a bug in the loop, not a new state.

### Supersede
What the next build does to the previous version. A **plan** is replaced by a
plan: `v<N>`'s open `development` and `provision` issues are closed with a
`Superseded by v<N+1>` comment, and so is a `conflict`, which names a branch of
the version being superseded. A **defect** is not superseded by anything: open
`bug` issues are MOVED into `v<N+1>`'s milestone, because they are still broken
and the new version is what will ship the fix — "bug" read the way the working
sets read it, so an ARMED issue carrying no kind (the human hand-over) moves too. Then the old milestone is closed
and `v<N+1>` is planned fresh from the new spec. Moving is not arming — an
unadopted bug arrives still ledger-only. It is also half of what keeps the
reconcile sweep sound: a superseded milestone holds nothing workable, because its
plan is closed and its bugs have left.

## Model connection

### Model connection
The one endpoint every agent of an organization calls: an API **format**
(`anthropic` Messages or `openai-compatible`), a **base URL**, a **key** and a
**model**. One row per org in `org_model_connections` (absent = not connected),
the key only in the vault (the org secret `default-key`); the `/config` section `llm`. Anthropic's
own API is one connection among others, not a special case. What a connection
supports (Claude Code, the Claude subscription, web search, native PDFs, image
input, generated agents) is its **capabilities**, computed only by
`modelconn.CapabilitiesOf` in aep-api from format and host
([ADR-0038](decisions/ADR-0038-an-organization-has-one-model-connection.md)).

### Incident issue
A GitHub issue AE files from the SRE handoff's `ae_create_issue` call. Always
carries the label `incident`, stamped server-side — never something the SRE
agent's request controls — alongside its `kind` and
any `componentName`/`actionStatuses` the RCA report carried. Deduplication,
suppression and recurrence (see [SRE attention reason](#sre-attention-reason))
all key on this label plus the server-owned incident identity, not on
anything the agent asserts.

### SRE handoff key
The one long-lived key the OpenChoreo SRE (RCA) agent authenticates to
aep-api's SRE handoff with. `aectl sre install` generates it and writes it
into the agent's Secret (`AEP_MCP_TOKEN`) and aep-api's (`SRE_HANDOFF_TOKEN`).
It authenticates the agent, not an org: each tool call names its org, which
aep-api verifies against the observer's recorded alerts. The agent's own model is set the
same way, at install, into its Secret. See
[ADR-0040](decisions/ADR-0040-the-sre-agent-is-configured-at-install.md) and
`services/aep-api/design/sre-handoff.md`.

### Connection fingerprint
`format@host`, recorded on each spec-agent turn's journal entry. The history
filter (`historyFor`) replays turns with the current fingerprint byte for byte
and strips reasoning and provider-executed tool calls from the others. A turn
with no fingerprint counts as `anthropic@api.anthropic.com`. The model is left
out on purpose: Anthropic's API accepts one Claude model's signed thinking
replayed to another, so a model change on the same host keeps the history.

### Provider limit
A model provider's 429 that means "the plan is spent", not "wait a moment": a
`retry-after` past 5 minutes, or 5 minutes of 429s in all. One rule decides in
the design agent and the runner. A spec turn ends with a `provider_limit`
frame; a coding run settles **blocked** with reason `model-provider-limit` and
the reset time when the provider gave one, spending no re-dispatch budget.
Shorter 429s are **waits**, retried and reported ("waiting on the model
provider").

## aep-api platform concepts

### Tenant gate
The deny-by-default middleware in aep-api's `edge` that binds every request to an
org taken ONLY from a verified JWT claim — never a path, query, or body — so one
org can never address another's data. Domains read the bound org from context; a
request carrying no verified org is refused. See `services/aep-api/README.md`
(Platform invariants).

### Committed-truth
aep-api's rule that a spec (requirements + design) is authoritative only once it is
committed to git `main`. An agent turn's file edits land in the Room; the Room's
committer commits them to `main`. The git commit — not any draft buffer — is the
source of truth.

## Design

### Prototype (UI contract)
A web application's `prototype.json` (roles, display states, screens with the
roles that reach each, flows per role) and `prototype.tsx` (each screen on
`@wso2/prototype-kit`), written by the Design run after the data model and
the roles (ADR-0042, ADR-0051); `/prototype` only regenerates it. It replaced
`wireframes.dsl` as what Build reads: the coding agent builds one route per
manifest screen, the shell screens included, each kit element as a real
element and each display state as a condition on its screen's route
(`skills/prototype/references/implementing.md`), and the mock walk follows its
flows. Fidelity is structure, not pixels. The build gate requires a web
application's prototype and validates it. The console calls it the
**Prototype** (`apps/console/design/lexicon.md`).

## Skills

### Skill audience
`metadata.aep.audience` on a `SKILL.md` — a list over `design` and `coding`,
naming which agent the guidance is written for. **Absent means both**, so
narrowing is opt-in and an unmarked or org-authored skill is never hidden by
omission. The design agent's catalog still *lists* a coding-audience skill (it
has to name one in order to pin it) but `load()` refuses to serve the body.
Audience never crosses a service boundary: the design agent is always the
design side, the runner always the coding side. ADR-0014.

### Skill availability (enabled / disabled)
Whether an org serves a skill at all, stored as `disabled` on the org's
`skills-manifest.json` entry rather than in frontmatter — frontmatter is part of
the content hash, so writing availability there would make a disabled skill read
as a divergence from the platform. Stored as the negative so the Go zero value
means *enabled*. A disabled skill is still reconciled and still surfaces platform
updates: disabled means "do not serve", not "do not track". ADR-0015.

### Pinned skill (`skillsPinned`)
Skills a component's `design.json` names as needed for its build, written by the
design agent. A pin does two things: it forces the skill into the project-repo
mirror even if audience or availability would withhold it, and it puts that
skill's body into the coding agent's context at startup. Named "pinned" rather
than "applied" (past-tense provenance) or "needed" (the list is deliberately not
exhaustive).

### Skill mirror
The `.claude/skills/` directory the BFF writes into a project repo, holding the
skills that build's agent may use: `(audience ∋ coding AND enabled) OR pinned`.
Written at project creation, pre-tag and dispatch, diff-first, and best-effort —
it can never fail a creation, publish or dispatch. The mirror *is* the filtered
set, so the runner applies no policy of its own.

### Skill allowlist
The SDK's `skills:` array. A skill the session discovered but which is absent
from this array is rejected outright when invoked, so the runner lists the whole
mirror, not just the pins. Membership grants a name and a description in the
model's catalog — **not** the body, which arrives on invocation. This is why a
pin additionally appends its body to the system prompt.

## Design review

The loop is Design → Address comments → Build
([ADR-0051](decisions/ADR-0051-design-is-a-review-loop-and-build-reads-the-prototype.md)),
and its review state is one spec file, `specs/design/review.json`
([ADR-0052](decisions/ADR-0052-a-designs-review-state-is-a-file-in-the-spec-repo.md)).
The domain terms live in [`CONTEXT.md`](../CONTEXT.md) § Design review: **Design
review**, **Gap check**, **Technical decision**, **Prototype**, **Checked**,
**Review comment**, **Address comments**, **Revision**.

### `wireframes.dsl` — retired
The per-web-application screen sketch that Design drew and Build read. It is
replaced by the prototype (`prototype.json` + `prototype.tsx`), which is now
the build's screen brief and the build gate's mandated artifact for a web
application. Design no longer writes it, the `wireframes` skill is deleted,
and the gate neither reads nor accepts it. A project designed with wireframes
has to be designed again before it can build.

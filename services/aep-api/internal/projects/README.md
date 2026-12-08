# projects — Project & Components

> **L2 · a domain.** Part of the [aep-api architecture](../../README.md).

Manage a project's lifecycle and its components, and render the whole pipeline from a single read: the
Stage aggregate (spec/build/deploy/validation), live version, components, deployments, env-config, and
per-component OpenAPI. **The OpenChoreo `Project`/`Component` aggregate roots live in OC; this domain is
their write-authority + the read projection.**

```mermaid
flowchart LR
  API(["/api/v1"]) --> HTTP
  subgraph projects
    HTTP["httpapi — projectcrud · componentread · componentbuild · componentconfig · projectusage"]
    ROOT["root — Service · ComponentService · ConfigService · DeploymentService + shared HTTP vocab (httperrors.go)"]
    HTTP --> ROOT
  end
  ROOT -->|Project/Component CRs · builds · deployments| OC[[OpenChoreo]]
  ROOT -->|ComponentConfig env vars| CFG[("component_config")]
  ROOT -->|repo/webhook bootstrap on create| SC[[sourcecontrol]]
  ROOT -->|design read · spec-stage snapshot| SPEC[[spec]]
  ROOT -->|build/exec status for the Stage aggregate| DEL[[delivery]]
```

## Structure — flat-root domain
Unlike `delivery` (kernel-root), `projects` is the flat-root-of-services shape `spec`/`organization` use: the
services (`Service`, `ComponentService`, `ConfigService`, `DeploymentService`) live in the root package
`projects`, so `Deps` sits in the root and `httpapi/` assembles the slices from it. The two merged features
(project + component) had zero symbol collisions, so the domain is one flat package plus its HTTP slices.

| Slice | Ops | Root service |
|---|---|---|
| `projectcrud` | list / create / get / delete project + get-project-status (the Stage aggregate) | `*Service` |
| `componentread` | list-components / get-component | `ComponentService` |
| `componentbuild` | trigger-build / list-builds / build-logs / list-deployments / component-openapi | `ComponentService` |
| `componentconfig` | get / update component env-config | `ConfigService` |
| `projectusage` | list-project-usage (org-wide per-project usage cards, #291) | `*UsageService` — folds spec-turn + coding-execution per-project usage, labels by live projects, orders by stamped cost |

The shared HTTP vocabulary — `RequireSlug`, `RequireComponentSlugs`, `MapProjectError`, `MapComponentError`
and the private `errFromStatus` — lives in the ROOT (`httperrors.go`), because a slice may not import a
sibling (`slice ⊥ sibling`); the slices call the exported root helpers. This is the flat-root analogue of
delivery's kernel: shared behaviour belongs in the root the slices import.

## Ports
| Port | Dir | Peer · contract |
|---|---|---|
| repo/workspace bootstrap · repo-name conflict | needs | `sourcecontrol` — on project create/delete |
| design read · spec-stage snapshot | needs | `spec` — the Stage aggregate's spec column + component OpenAPI source |
| `descriptorWriter` | needs | `spec` — stamps `specs/.agentic-engineer.toml` on create (best-effort; nil is a no-op) |
| `kickoffStarter` (`SetKickoffStarter`) | needs | `spec` — fires the new project's opening `/start` turn (#562), after the descriptor commit the turn reads the idea from and before the create returns. Bounded + error-swallowing on its own side; nil is a no-op |
| `projectCellProvisioner` (`SetProjectCellProvisioner`) | needs | `openchoreo` client — authors the `ProjectReleaseBinding` that materializes the project's cell namespace in each pipeline environment; the project's write target is that pipeline's root (see `openchoreo.WriteTargets`, ADR-0039). NOT an optional port despite the setter: from OpenChoreo 1.2.0 a Project alone only cuts a ProjectRelease, so a project without a binding reports Ready and then fails every component deploy with `namespace ... not found`. A provisioning failure is fatal to the create and compensates. The create then waits (bounded, 10s) for the Project to report Ready, which OpenChoreo decides in the second it is created: `ProjectTypeNotFound` (the org's platform did not seed `ProjectType/default`) is fatal too, compensates and maps to 422 `project_type_not_found`; a Project not Ready within the bound, or whose readiness cannot be read, is kept and logged at WARN. The cell namespaces take minutes on a remote data plane (2-4 in wso2cloud dev), so the request never waits for them: a detached watch (bounded, 5 min) logs `project cell namespaces provisioned` once every binding is Ready, or the last state OpenChoreo reported if not. An UNSET provisioner logs at ERROR and lets the create through, because refusing to create projects at all is the worse failure |
| `specTurnRows` (`SetSpecTurnSource`) | needs | `spec` — the newest `agent_turns` row (off `ix_agent_turns_project_newest`), folded into the Stage aggregate's `spec.agent`. Nil serves `""`, degrading to the pre-#562 reading rather than failing the poll |
| build/exec status (`SetStageSources` port) | needs | `delivery` — the build/deploy columns of the Stage aggregate, wired at the root |
| `runAbandoner` (`SetRunAbandoner`) | needs | `delivery` — ends the supervisors of a deleted project's live runs, wired at the root (nil is a no-op) |
| per-project agent usage (`UsageService`) | needs | `delivery` — the agent-usage ledger, keyed by lifetime (`contracts.UsageScope`) |
| OC `Project`/`Component`/`ReleaseBinding` CRUD | needs | `openchoreo` client — OC is the store |
| agent record name (`SetAgentRecordNamer`) | needs | `delivery/agentgovernance.AgentRecordName`, wired at the root — `list-deployments` sets `agentManagerUrl` on a row when that environment's binding names an Agent Manager console (`aep.wso2.com/amp-console-url`) AND the agent's own AMP key is stored (the same "governed" test as model access; the key doubles as the ai-agent test). Best-effort: any failed lookup leaves the row without a link. Nil namer = no links |
| `Deployer` · `DeploymentReader` | offers | `delivery/run` — plan a reconcile pass over the version's state, promote each target at its OWN commit, and read back whether components are serving. The supervisor owns the verdict and what to do with a held component; this domain owns the plan and the OpenChoreo writes, which is what keeps a cluster client out of the run loop |
| `BindingConverger` (`Converge`) | offers | the config slice — an env-var edit pushes onto the live binding through the deploy path rather than patching a field of it, so the two can never write different desired states onto one object |
| `ComponentEnvVarReader` · `RuntimeFileProvider` | needs | the config slice and `dependencies/runtimeconfig` — the two projections whose values ride the binding's workload overrides. Both are declared consumer-side and both distinguish "no values" from "cannot compute yet": an unready projection leaves its field UNMANAGED rather than writing an empty one over the user's values |
| `IdpAddressBook` (`SetIdpAddressBook`) | needs | `identity` (`idp_setups`, through `app/identity_adapters.go`) — set only when the environment IdP is its admin's (`imported`). The deploy pass records each web app's addresses there and reads the entered client ids and the confirmed addresses (`idp_setup_wait.go`) |
| CRT catalog · binding patcher · `IDPApplicationReader` | needs | after OC Ready, a web-app whose platform-resource CRT carries `ConsumerURLEnvConfig` stays pending until the IDPApplication CR carries THAT web app's callback. Registration is PROJECT-scoped and happens once per read, ahead of the per-component fold (`idpAppPass`), because several web apps can share one dependency and therefore one callback field. Wired via `SetResourceCatalog` / `SetResourceClient` / `SetIDPApplicationReader`. Any nil (or a nil store) skips the wait, so OC-only `DeploymentState` tests stay green. Service components never enter it. This domain consumes `IDPApplicationView`; it does not GET Kubernetes |
| `EndpointGate` | needs | after OC Ready, a component that advertises an external URL stays pending until that URL ANSWERS. ONE gate, wired via `SetEndpointGate` onto BOTH the deploy-stage read (`DeploymentState`) and the status poll (`holdUnreachable`), so the supervisor and the console cannot answer differently about one component and the first probe serves both. The URL rides `ReleaseBindingSummary.ExternalURL` — the same object, no second request. Nil skips the gate, and the composition root wires one only when the data-plane gateway fronts TLS: a plane without it has no certificate to wait for, and its `*.openchoreoapis.localhost` names resolve to loopback from this process. A component that advertises no URL passes untouched |
| `GatewayIDPKeyManagerReader` | needs | `clients/openchoreo`, the Environment — the NAME of the environment gateway's key manager for the IdP of generated apps, which the gateway's installer publishes on the Environment (`aep.wso2.com/gateway-idp-keymanager`). A deploy pass reads it once (`resolveSignInPin`, `sign_in_pin.go`) and pins every API behind END-USER sign-in to it, with the project's audience: the gateway's jwt-auth policy takes `issuers` as key manager names, not issuer URLs. An API called by services takes no pin, because the platform does not mint its callers' tokens, and a design with no sign-in API reads nothing. Fails closed: a name that cannot be read, or an Environment that publishes none, refuses the deploy (logs `deployment: the gateway's IdP key manager is unreadable; the deploy is refused`, `orgID`, `projectID`, `environment`) before any component is written, because an unpinned API accepts a token of every key manager the gateway has. The error is plain, not `ErrDeployPermanent`, so the promote activity retries; for an Environment that publishes no name it says to run `aectl platform install` again. The read runs before governance, so a refused deploy registers nothing. The org's IdP profile (`organization`) is not read by a deploy |
| `SignInClientReader` | needs | `dependencies/provisioning` (`SignInClientIDs`) — the ids of the project's sign-in OAuth clients in one environment, found in the components of the design the deploy pass already read, so the pin and the components it lands on come from one read. Read only under the audience rule `client-id` (`ENVIRONMENT_IDP_AUDIENCE_RULE`, `config.AudienceRule`, `SetSignInAudience`), for an IdP that puts the client's id in a token's `aud`: the pin's audiences are then those ids. Under the default rule, `resource`, the audience is the project's resource-server identifier, derived and never read. Strict and fail closed like the key manager read: under `client-id` a read that fails, or a project with an API behind sign-in and no client, refuses the deploy, and so does a deployer that was given no rule (logs `deployment: the sign-in audience is unresolved; the deploy is refused`, `orgID`, `projectID`, `environment`, `rule`), because a sign-in API with no audience accepts a token minted for any client of the IdP |
| `ProjectLister` | needs | `sourcecontrol`, at the root — every project the platform tracks, for the converge sweep. The git-repository index rather than the executions table, because the run loop mints no execution rows and a sweep reading those saw nothing on that rail |
| `Service` · `ComponentService` · `ConfigService` | offers | the edge — every op this domain serves. The authoritative list is `edge/method_origin_test.go`'s `opOwner` ledger (a reflection gate fails if an op is served by an embed the ledger does not name), so it is not restated here to go stale |

## Owns
- The OC `Project`/`Component` aggregate roots (OC is the store) and `ReleaseBinding` write-authority; the
  `ComponentConfig` env-var rows.
- **The DEPLOY** (`DeploymentService`): cut a component's release from the Workload its build posted, compose
  the whole desired binding, write it once, and report what the cluster says back. Plus `ConvergeWatcher`,
  the sweep that re-asserts deployed bindings for drift no event causes.
- **The desired-state projection** (`DesiredDeploymentFor`, `api_traits.go`, `api_operations.go`,
  `alert_rule_trait.go`, `gateway_address.go`): design facts → the two objects the platform owns, as pure
  functions.
- **Persistence**: the `component_config` gorm and its entities live in this domain (`repository_config.go`
  over `component_config.go`), single write-authority.

## Invariants — don't break
- **One object, one writer.** `DeploymentService` is the only writer of a user component's ReleaseBinding.
  Three services used to patch disjoint fields of it on three different triggers, each soft no-opping when
  the binding did not exist yet and each relying on somebody else to retry; the binding is now created
  COMPLETE, so there is no partial state to retry out of. This is not a style preference: a writer that PUTs
  the object must carry every field it owns, or it silently drops the others'.
- **The projection is pure; the service does the I/O.** `DesiredDeploymentFor` takes facts and returns the
  Component CR's trait shape AND the binding's per-environment config together, because a trait attached
  without its config does not degrade — it fails the whole binding render. The two halves land at different
  times (the shape on the Component, since a ComponentRelease freezes it; the config at deploy, since it needs
  a release to bind) and that split is forced by OpenChoreo, not chosen. The shape is written before the build
  (`EnsureComponent` from the fan-out) AND re-asserted by the deploy immediately before it cuts the release
  (`SetComponentEnsurer`): the build can be long past, and a trait change since (a design edit, auto-RCA
  turned off) would otherwise never reach a release, or reach one the platform refuses. A failed re-assert
  fails that component's deploy rather than releasing stale traits. Converge cuts nothing and re-asserts only
  the binding. Release names are per commit and an existing release is kept, so the re-assert reaches a
  release only when that commit's release has not been cut yet: a trait change lands at the component's next
  commit, not by redeploying the same one.
- **Auto-RCA follows the SRE handoff, as one switch for both halves.** The default "error → RCA"
  `observability-alert-rule` trait exists to start the SRE loop (an error log, an alert, the OpenChoreo SRE
  agent's RCA, the handoff back to this platform), so it rides a service component only where that loop is
  wired: the SRE handoff is configured (`SRE_HANDOFF_TOKEN`; the chart's
  `sreAgent.*`, set by `aectl sre install`), and the design does not set `disableAutoRca`. `ComponentService` (the trait) and
  `DeploymentService` (its config) take the same value from the composition root. wso2cloud configures no
  handoff, so it attaches none, which its org ComponentTypes also require: they accept only the org's
  namespaced alert-rule `Trait`, whose contract (`notificationChannel`, `enableAiRootCauseAnalysis`) is not the
  `ClusterTrait` one attached here.
- **The gateway's operation table is projected, and refused rather than guessed** (`api_operations.go`).
  A component behind END-USER sign-in gets one `operations` row per (method, path) in its openapi.yaml —
  `public: true`, a `jwt-auth v1` policy carrying one `scopes.anyOf` scope (the operation's handle under its
  name on the IdP), or a `jwt-auth v1` policy with
  NO `scopes` param, which is how "signed in, no particular permission" is expressed (`anyOf: [openid]`
  would admit every signed-in account in the org, silently). Three rules hold it together. The document is
  read by `spec.OpenAPIOperations` — the SAME classifier the openapi.yaml security gate judges it with, so
  a spec the gate passed cannot be projected as something else. An `OPTIONS` row is SYNTHESISED per path,
  because routing runs before policy and an undeclared method+path is a 404 the CORS policy never sees.
  And anything unrenderable is refused whole: one operation the RestApi CRD rejects leaves EVERY path on
  that API 404 — policy-free siblings included — so the projection falls back to the trait's `/*` default
  (every operation needs a token, none needs a scope) and reports why in `APIOperationsProblem`. The
  rendered parameter keys must all be declared by the trait's schema: OpenChoreo PRUNES an undeclared key
  silently, which does not fail a deployment — it serves the operation without the policy it was meant to
  carry. `api_operations_test.go` asserts the rendered keys against the trait yaml itself for that reason.
  The scope rides the trait PARAMETER (the contract, one value for every environment) while the key manager
  (the trait's `issuers`) and the audience ride `traitEnvironmentConfigs` (the environment): the operation
  names the permission, the environment names whose tokens count.
  A scope is written under its name on the IdP of generated apps (`securityspec.ScopeName`): the
  project's scope prefix (`ENVIRONMENT_IDP_SCOPE_PREFIX`, `config.ScopePrefix`, empty for none) followed
  by the handle. It is one value of the install with two writers here, each given it by the composition
  root: `ComponentService` writes each operation's scope with the trait's shape, before a build, and the
  deployer writes `jwtAuth.scopePrefix` on the binding, which the trait hands a service as
  `GATEWAY_SCOPE_PREFIX` only when it is set, with or without a gateway assertion. Like the pin, both
  apply it only to an API behind end-user sign-in.
- **A protected sibling is addressed through the gateway** (`gateway_address.go`). OpenChoreo resolves a
  `component`-kind dependency to the provider's project Service — right for a trusted service-to-service
  caller, wrong for a consumer that forwards UNTRUSTED traffic, because a SPA's nginx proxying the browser's
  `/api` then carries it into the project's trusted lane with nothing authenticating it. So for every
  dependency whose provider passes `ResolveAPISecurityEnabled`, the projection also publishes
  `<DEP>_GATEWAY_URL`, and the `react-webapp` proxy prefers it. Two couplings this file must keep:
  `APIGatewayContextPath` mirrors the `api-configuration` trait's `RestApi.spec.context` template (a
  mismatched prefix 404s at the gateway, it does not degrade), and the provider's endpoint must list
  `internal` or the gateway is not admitted by the component's NetworkPolicy (it authenticates, then 503s).
  The address rides the binding's env field and is overlaid ONLY when that field is already managed —
  merging into an unmanaged (nil) one would replace the user's whole config with the platform's variable.
- **OpenChoreo Ready is not deployed for a Thunder SPA.** A web-application with a platform-resource whose CRT carries `ConsumerURLEnvConfig` stays pending until `IDPApplication.spec.redirectUris` CONTAINS that web app's callback and that generation is ready (`status.ready` and `observedGeneration >= generation`). Under an environment IdP its admin runs (`imported`), AE cannot register the callback on the admin's client, so a web app that is up and answers is then held (`AwaitingIdpAddresses`) until a person confirms its addresses on Sign-in setup — each web app on its own, against the addresses as last confirmed — and the entered client id is set beside the callbacks on every pass. A web app whose client has no id yet is held with a reason that says it is entered on Sign-in setup. A patch or CR GET error is returned for activity retry, not invented as Failed. `FilesForComponent` is a different seam — this wait does not grade the callback onto env-config.js.
- **A consumer-URL dependency is registered from the whole PROJECT, never from one component.** `cell-design` models `user-auth` as one external that several components edge into, so two web apps legitimately share one sign-in client, one `ResourceReleaseBinding` and one `redirectUris`. The value written is therefore the SORTED set of every declaring web app's resolved callback, computed once per read and written once per dependency. Sorted because the binding client skips an unchanged value: a set joined in map order would differ between two identical reads and turn every deploy poll into a real write. A component whose external URL has not resolved contributes nothing and is the one held. **Undeploy** is dropped from the set outright — a web app being withdrawn must not keep a redirect URI — while **Failed** is deliberately kept, because its previous release is usually still serving at that URL and de-registering it would sign users out of an app that works. Neither is waited on.
- **Every hold states its cause on `ComponentDeploy.Reason`.** A held component is PENDING, not Failed, and the deploy budget reports the still-pending set as the failure when it expires — less the components blocked behind a provider that is not met, which `WaitingOnProvider` (read off OpenChoreo's `ConnectionsPending`) lets the run loop tell apart, and less the web apps waiting for a person to confirm their addresses (`AwaitingIdpAddresses`), which the run parks on instead — so this is the only channel by which "what was it waiting for" reaches the fix issue that expiry mints. `classifyCycleDeploys` carries reasons for pending components as well as failed ones, and the expiry branch files the ones it does not excuse.
- **OpenChoreo Ready is not reachable.** OC reports a binding Ready when the control plane is done —
  release rendered, workload rolled out. Every consumer reads it as a claim about the EDGE: the
  validation sweep dispatches on it, the console counts components live by it, and a person clicks the
  URL because of it. On a cloud plane a component that has never been deployed gets a hostname that has
  never had a certificate, and cert-manager's ACME order has no happens-before edge to the binding, so
  the two are minutes apart. A component that advertises an external URL is therefore not Ready here
  until that URL answers — any HTTP response counts and only a transport failure does not, which is
  [ADR-0006](../../../../runners/remote-worker/design/decisions/ADR-0006-the-runner-proves-endpoint-reachability.md)'s
  rule and the runner's preflight is its other implementation — narrowed to the ONE URL the binding
  advertises, since the certificate is issued per host and that URL is the one a person clicks.
  A held component is `converging`, which the deploy stage already waits on and its deadline
  already fails. The first POSITIVE answer per
  release is memoised for ever, so this is not health monitoring; a negative one is memoised for a
  short retry window, because both readers are polled and a fresh connect per unreachable component
  per poll is latency a person waiting on the project page would see. The console's counts run
  through the SAME gate
  (`holdUnreachable` downgrades a Ready binding whose URL does not answer, before `deployStageStatus`
  and `countReady` see it), so the overview reads "Deploying · 1 of 2" for that window rather than
  claiming a component is live at a moment clicking its link returns a TLS error.
- **Deploy is DRIVEN, never inferred.** Components carry `autoDeploy: false`, so nothing promotes a release
  except a call to `Deploy`. That is what lets the run supervisor place validation after a version is
  genuinely serving — see [ADR-0017](../../../../docs/decisions/ADR-0017-the-platform-owns-deploy.md).
- **The deploy stage counts USER components only.** Every coding-agent cycle creates a real
  ReleaseBinding in the write target owned by the user's project, and that binding wraps a `batch/v1 Job`
  for which OpenChoreo registers no health check — it reports `Ready=True` over a Job that is still
  running or has already failed. So the marked (`aep.wso2.com/internal`) ones are excluded in
  `ListProjectReleaseBindings`, exactly as `ListComponents` excludes the matching Components. Without
  that, one finished cycle was enough to report a project "deployed" before anything was deployed, and
  `none` became unreachable for the rest of the project's life.
- **A converge never re-pins.** `Converge` re-asserts wiring at whatever release is already serving; a user
  editing env vars must not be able to move which release is live. It also skips components with no binding
  yet — writing one with no release pinned produces an object OpenChoreo cannot render. The deploy stage's
  own last pass is a converge for the same reason: it finishes wiring that only became knowable once
  everything was up, and re-promoting to do it would re-cut a release OpenChoreo then refuses.
- **The deploy PLAN is over the version's state, ordered by the design's connections**
  (`wiring_graph.go` over `spec.ConnectionEdges`, ADR-0026). `deploymentWaves` takes what each
  component should be serving against what it is, promotes only the behind ones whose providers are
  serving or promoted ahead of them, and returns the rest as HELD with the providers each waits on.
  The edges are read over the whole design: a provider with no serving release is a real unsatisfied
  edge, not an assumed-satisfied one. The fixpoint is not one pass — a consumer waiting on a provider
  that is itself held has to fall out too, or OpenChoreo holds its binding on a connection nothing in
  the pass can resolve.
  A provider a consumer's workload connects to deploys first, so the consumer's connection resolves the
  first time its binding renders. What flows back from consumer to provider (CORS origins, an OIDC
  callback) orders nothing and is written by the converge. A cycle among connections shares one wave —
  OpenChoreo publishes a component's endpoint URLs before it checks its outbound connections — see
  [ADR-0019](../../../../docs/decisions/ADR-0019-deploy-order-follows-the-hard-wiring-edges.md).
- **A create needs the org's AE Studio serving before the OC project exists** ([ADR-0045](../../../../docs/decisions/ADR-0045-design-work-runs-in-the-organizations-ae-studio.md),
  `SetAEStudioReady`, served by the `aestudiotools` adapter's endpoint resolve): absent answers 409
  `github_not_connected`, not serving 503 `ae_studio_unavailable`, and nothing is half-made.
- **Everything after the OC project + repo is best-effort; the repo is not.** Skills provisioning, the
  webhook, and the project descriptor are each logged-and-continued on failure: none of them may destroy
  a creation the user already committed to. A hook that failed is installed later by the eventcore
  sweep's hook repair (a ready row with no hook id). A failed repo create compensates the project away
  and fails the create with the repo error unchanged: a name conflict reads as one, and an AE
  Studio answer reaches the edge's classifier (409 `github_not_connected`, 503 `ae_studio_unavailable`).
  A create-repo answer lost after GitHub made the repo leaves it standing, and a retry under the same
  name reads as the name conflict. The compensation runs on the request's values but
  not its cancellation (bounded, 30 s), so a client that went away still leaves no OC project. A
  missing descriptor costs the user one question from
  the `/start` skill, nothing more. The OC project delete a compensation makes takes the
  ProjectReleaseBindings the create authored with it (OpenChoreo's Project finalizer).
- **Delete marks the repo row, runs the OC project first, then the platform's half.** The row is marked
  `deleting` first (no sweep lists it, no hook id lands on it); a delete that could not reach OpenChoreo
  puts the mark back and stops before it touches anything else (an already-gone OC project goes on). Then the run
  supervisors, the repo hook, the pod's mirror and reference documents (`DeleteRepo` trashes them
  through the pod before it drops the row that names them), the repo row, the executions and the runs,
  each best-effort. The GitHub repository stays.
- **A create finishes a leftover delete.** A create whose `CreateRepo` meets the row of a delete that
  stopped after its OC project went (`ErrRepoDeletePending`) logs `project.create_finishing_teardown`,
  runs that delete's post-OC half (`finishTeardown`: supervisors, hook, repo row, executions, runs; it
  never touches OpenChoreo) and asks `CreateRepo` once more. A row still `deleting` after that
  compensates like any repo failure and maps to 409 `project_delete_pending`.
- **Slug guards run before any service touch.** projectName/componentName/buildName path params are validated
  as DNS-label slugs (`RequireSlug`) and 400 on malformed BEFORE the OC client / repo is reached.
- **The wire quirks the contract-first cutover pinned stay pinned**: get-component-config returns a literal
  JSON `null` 200 when no row exists (not `{}`); get-component-openapi returns 409 *with* the componentType
  body for a non-service component.
- **Build logs are read live from OpenChoreo, as aep-api, and only for as long as OpenChoreo keeps the
  build.** get-build-logs reads the WorkflowRun first — its state, and that it is the path's
  project/component (404 otherwise; aep-api is the only access check, since it reads OpenChoreo with its
  own identity) — then `workflowruns/{run}/logs` from the build's pods. The cursor is the newest line's
  timestamp at full precision; tail reads ask OpenChoreo for a window reaching back past it and drop what
  they re-read. A run OpenChoreo has deleted at the builder workflow's `ttlAfterCompletion` answers 410
  `build_expired`: that retention is the product's, and nothing is stored to outlive it. An OpenChoreo
  failure answers 503. The observer is not on this path.
- **The Stage aggregate is one cheap poll (5s active / 30s idle), strict-join.** get-project-status runs
  four sources concurrently — spec from a fetch-free local-mirror snapshot, build from the newest
  `milestone_runs` row (a version's delivery IS its run), deploy from the project's `development`
  USER-COMPONENT release bindings, and the newest `agent_turns` row — with no GitHub API, Temporal
  query, or origin fetch. Any source failure fails the whole read (the console keeps last-good), with
  two carve-outs: a deploy tag missing from the local mirror degrades to a 0 denominator, not a 500;
  and the org's AE Studio being absent, unavailable or misconfigured (the snapshot, the deploy count or
  the design-staleness baseline) answers 200 with `spec.availability = "unavailable"` and `spec.unavailableReason` (the edge code of the cause), the git-derived
  spec facts and the flat hasSpec/hasDesign/specStatus/phase unset, build and deploy intact.
- **`spec.agent` is the one spec field git cannot answer.** exists/version/dirty all read committed truth,
  and a turn writes nothing until it lands — so through the whole kickoff (#562), the busiest moment in a
  project's life, git says the project is untouched. The newest turn row says otherwise, and folds to three
  values: `never-started`, `""`, `working`, `failed`. A COMPLETED turn folds to `""` rather than to a
  value of its own, because whatever it produced is already in git and a second vocabulary for the same
  fact could only disagree with the first. `never-started` is NOT that gap: it says no turn has ever
  run, which is the one case an empty workspace should offer to start rather than wait on.
- **The build stage carries NO task counts** — not zeroed ones, none at all. Their only honest source is
  the version's milestone on GitHub, and a 5s poll may not spend GitHub rate, so the field is absent from
  the contract rather than present and always zero; the console renders counts from the list-tasks
  response it already holds, on the surface that already pays for it.
- **A validation failure is attributed to validation, not the build.** A run whose terminal reason is
  `validation-failed` reports the Build stage `succeeded` and the failure rides `deploy.validation =
  failed`: every coding cycle landed. The carve-out keys on the run's own terminal reason, which names
  exactly one failure class, so no tally or recency heuristic is needed. Every other terminal reason keeps
  the Build card as the catch-all. `deploy.validation` itself is the run row's VERDICT column; the report
  and the per-cycle detail behind it live on the version's run story (list-build-runs).
- **`deploy.validation = none` means a verdict is EXPECTED; `cancelled` means one is not.** `none` is
  PENDING — a run is live, or a dev run filed the version's validation task and the reconcile sweep has
  not started judging it yet — so a consumer must not read it as "there is nothing to wait for". That is
  what `skipped` and `inconclusive` say, and reading `none` that way is what offered production a version
  nothing had checked. The one no-verdict state that IS settled is `cancelled`: somebody stopped the
  judging, so nothing answers until they re-ask. Every other route to no verdict — a failed increment, an
  agent that died — stays `none`, because refusing an unjudged version is the safe answer when nobody
  chose otherwise. The derivation is gated on the run's KIND (`delivery.RunValidates`), never its state
  alone: the selector feeding it falls back to the DEV run, and a cancelled dev run is an ABANDONED
  INCREMENT, so the ungated form would report an abandoned version as having nothing left to wait for.
- **A project delete takes its run SUPERVISORS down before its run ROWS.** Purging the rows does not stop
  the workflows that write them: nothing else ends a run workflow, its milestone poll retries unbounded
  against a repository the same delete removes, and its id is keyed on (org, project, milestone) alone —
  so a project later created under the same name collides with the survivor and its first run is refused
  as already-started, leaving it unsupervised. Order is therefore abandon → repo → rows, and every step is
  best-effort because the OC delete upstream has already been committed.
- **Deleting a project does not delete what it cost.** The delete purges its runs and cycles; delivery's
  `agent_usage_ledger` is retired, not purged, so Settings → Usage keeps the greyed card the page was
  always designed to show. A slug deleted and recreated therefore renders TWO cards — the live project
  billed only for its own work, and the incarnation that spent the rest — because a slug is not an
  identity. Spec-turn spend carries no lifetime marker and sits whole on whichever card is current.

- Platform-wide rules (tenant gate, secrets fence, feature-free domains) → [../../README.md](../../README.md).

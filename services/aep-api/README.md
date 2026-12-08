# aep-api — the platform BFF

aep-api is the platform's Go **backend-for-frontend**: a contract-first HTTP service
organized as **domain-oriented modules with vertical slices**. A request enters through
`edge` (which authenticates it and binds its tenant), fans out to one of **eight
domains**, and each domain does its work over **ports** — to its peers and to a shared
**platform kernel**. The boundaries below aren't a style guide; they're compiled and
CI-enforced by `internal/arch`.

> **L1 · the map.** Zoom up → the repo overview [`docs/architecture.md`](../../docs/architecture.md).
> Zoom down → each domain's own README (linked in the table). Ground truth → the tests in
> `internal/arch` and each package's `doc.go`.

## The map

```mermaid
flowchart TB
  SURF(["route groups — /api/v1 · /internal/v1 (runs/ · ae-studio/ · mcp · sre-handoff/mcp)"])
  subgraph AEPAPI["aep-api"]
    direction TB
    EDGE["edge — route-group gates · tenant gate · composition root"]
    subgraph DOMAINS["the eight domains — each self-contained, wired only through ports"]
      direction LR
      ORG["organization"]
      SPEC["spec"]
      DEL["delivery"]
      DEP["dependencies"]
      PROJ["projects"]
      SC["sourcecontrol"]
      OPS["ops"]
      IDN["identity"]
    end
    PLAT["platform/ — the kernel: auth · secrets · tenant · database · designspec …  (imports no domain)"]
    EDGE --> DOMAINS
    DOMAINS --> PLAT
  end
  SURF --> EDGE
  DOMAINS --> PG[("Postgres")]
  DEP --> OC[[OpenChoreo]]
  SC --> AES[["the org's AE Studio pod (git + GitHub)"]]
  IDN --> TH[["an environment's ThunderID"]]
  DEL --> TMP[[Temporal]]
```

**Legend (the same shapes at every zoom level):** `subgraph` = the unit you're looking
inside · `["box"]` = a package within it · `[[Name]]` = something *outside* the current
unit — another domain or an external system, always reached over a port · `[(store)]` = a
datastore · `(["/prefix"])` = an inbound route group.

## The eight domains

| Domain | Owns | Shape | README |
|---|---|---|---|
| **organization** | tenant onboarding + every per-org config (GitHub / model connection / IDP), behind `/config` | flat-root | [→](internal/organization/README.md) |
| **spec** | git-committed requirements+design spec, `v<N>` version tags, the finished-turn ledger, the org Skill library | flat-root | [→](internal/spec/README.md) |
| **delivery** | the version's **milestone run loop**: plan, dispatch the coding agent, merge, build, validate | kernel-root | [→](internal/delivery/README.md) |
| **dependencies** | resource-type catalog + provisioning + runtime-config convergence | kernel-root | [→](internal/dependencies/README.md) |
| **projects** | OpenChoreo `Project`/`Component` write-authority + the whole-pipeline Stage aggregate read | flat-root | [→](internal/projects/README.md) |
| **sourcecontrol** | repos / issues / webhooks / git content through the org's AE Studio pod, behind the `Git` and GitHub ports | flat-root | [→](internal/sourcecontrol/README.md) |
| **ops** | incident RCA reports, correlated live against Task executions | flat-root | [→](internal/ops/README.md) |
| **identity** | the SHARED identity-provider Roles and Test users a build provisions from `security.json`, and Sign-in setup, where a person hands AE what the admin of an environment IdP AE does not administer created | flat-root | [→](internal/identity/README.md) |

## The kernel, the edge, and the rest

- **`platform/`** — the shared **kernel**: `auth` (the inbound verifiers and
  gates, reading the platform IdP's claims through `auth/dialect`;
  [README](internal/platform/auth/README.md)), `secrets`, `tenant`,
  `database`, `designspec`, `orgconfig`, `modelconn`, `netguard`, `patch`, `validate`, `httpkit`, `k8sname`, `obs`,
  `securityspec` and `idpobjects` (the pure reading of a design's security document, and the list an
  environment IdP its admin runs needs from it),
  plus the test kits (`componenttest`, `dbtest`, …). It carries no business logic and
  **imports no domain** — the dependency arrow only ever points *into* it.
- **`edge/`** — the **composition root**: the single package that wires every domain
  together, mounts the route groups each behind its own gate, and runs the
  deny-by-default **tenant gate**. It is the only place domains meet. The gate table:
  [`design/route-groups.md`](design/route-groups.md); how aep-api reaches git:
  [`design/git-boundary.md`](design/git-boundary.md).
- **`clients/`** — outbound adapters to external systems (`openchoreo`, `thundersvc`,
  `idpapp`, `secretmanagersvc`, `oauth`, `oidc`, `observability`).
  `thundersvc` — the admin client of an environment's Thunder (directory, resource servers,
  roles) for the identity domain; aep-api administers nothing on the platform IdP.
  `idpapp` — Kubernetes GET of IDPApplication CRs for the web-app deploy wait.
  `kubeauth` — the bearer/token-file Authorization and cluster-CA transport both share.
  `aestudiotools` — each org's ae-studio-tools `/internal/v1` (turns, references,
  git content, issues, milestones, pulls, repos, hooks, skills mirror, GitHub
  identity) as aep-api's AE-only M2M client with `X-Impersonate-Org` = the pod's
  OU id, behind `sourcecontrol`'s ports; pod problem codes map to `sourcecontrol`'s
  sentinels, and reads at a 40-hex sha are served from one bounded LRU (64 MiB per
  replica); `aestudiotest` is the in-memory pod
  (git content, issues, milestones, pull requests, hooks, failure injection) every
  package's tests run against.
- **supporting:** `app` (public composition **seam** — `Run(Options)`), `config`,
  `migrate` (ordered schema steps), `gen`/`igen` (generated contract types),
  `arch` (the executable rules).

## Composition seam (`app.Run(Options)`)

Process lifecycle lives in the importable package
`github.com/wso2/aep/aep-api/app`. Callers build `Options` (via
`NewOSSOptions` or an overlay's own wiring) and call `Run`, which loads config.
Auth seam contracts live in public `github.com/wso2/aep/aep-api/ocauth`. Domain
graph assembly stays in `internal/app`; only the composition **seam** is
exported.

**Nil `Options` fields are feature off-switches** — they disable a capability
cleanly, never panic, and never silently pick a different OpenChoreo credential
path or secrets backend:

| Field | Nil means |
|---|---|
| `AuthProvider` | no bearer on M2M OC calls |
| `RequestAuthStrategy` | all-M2M / never pass-through (**direct-OC mode**) |
| `ImpersonateOrgResolver` (+ optional late-bound builder) | no `X-Impersonate-Org` |
| `SecretsProvider` | OpenChoreo's Secret API when the entry asks for it (OSS does), else secrets delivery off |
| `ResourceLabels` | no extra labels on OpenChoreo writes |

**OSS `cmd/aep-api`** runs in **direct-OC mode**: M2M `AuthProvider` when service
auth is configured, `DirectOCStrategy` (always M2M), a nil impersonation
resolver, and secrets stored through OpenChoreo's Secret API on
`SECRET_TARGET_PLANE_*`.
An **overlay module** is a separate process entry that imports the same `app`
package and injects different `Options` — typically a **PAS strategy** for auth
an sm-api-backed `SecretsProvider` for cloud delivery, and the wso2cloud
`ResourceLabels` (`cloud.wso2.com/product-name`). The sm-api client
lives in the overlay (outside OSS CI); that is an accepted trade-off — public
coverage never exercised it either. Detail →
[`design/composition-seam.md`](design/composition-seam.md).

**`cmd/design-derive`** is a second, offline entry: it runs the POST /build
platform-resource derivation (`spec.DerivePlatformResourceFacts`) over a design
directory on disk, with the resource-type catalog decoded from manifest files
(`openchoreo.ResourceTypeDir`). The playground runs it before each coding run
(playground ADR-0003).

**`cmd/build-plan`** is a third offline entry, over a spec folder on disk: `scope`
runs POST /build's feature selection behind its hard gate (`spec.GatedSelection`:
the spec gate `SaveSpec` runs before it cuts a tag, build gate included) and prints
what the build carries with the plan turn's scope; `issue` renders the build
issue the plan service mints (`BuildScope.Issue`) from the planner's checklist.
The playground's tasks phase runs both (playground ADR-0003).

## Conventions

- **Contract-first.** Every HTTP op is generated from
  `packages/contracts/api/…/openapi.yaml` into a strict server interface; handlers fill
  it. Change the contract → `make gen-api` → let the compile errors drive the handlers.
- **Vertical slice.** A use-case is *one folder* — HTTP handler + service + wire mapping —
  not a layer smeared across the tree.
- **Two domain shapes.** *flat-root* (services live in the domain's root package; `Deps`
  in the root) for simple domains; *kernel-root* (root = shared types + ports only;
  feature logic in sub-packages that import only the root; `Deps` in `httpapi`) when
  features are densely cross-coupled. Default to flat-root.
- **Persistence in the domain.** Each domain owns its gorm in `<domain>/repository.go`
  and its entities alongside it. There is no shared `models/` or `repositories/`.
- **The composition root.** `edge` is the only package that wires domains together;
  domains never import each other's packages — only each other's **ports**.

## Vocabulary (structural terms used across every README)

| Term | Meaning |
|---|---|
| **domain** | one of the eight top-level capabilities; owns its data and its slices |
| **vertical slice** | one use-case as one folder: handler + service + wire mapping |
| **port** | a typed seam between domains — *needs* (an interface a domain requires) / *offers* (one it exposes). Domains meet only at ports |
| **flat-root** | domain shape: services in the root package; slices import the root |
| **kernel-root** | domain shape: root holds only shared types + ports; feature logic in sub-packages importing only the root |
| **edge** | the composition root — wires all domains, mounts the route groups, runs the tenant gate |
| **aggregator** | a domain's `httpapi` package that embeds its slice handlers and declares no methods of its own |
| **milestone run** | delivery's single dispatch door — one supervised loop over one GitHub milestone, dispatching the coding agent cycle by cycle until the version settles |
| **seam / Options** | public `app.Options` injectables that are the only place deployment behaviour differs at process start |
| **direct-OC mode** | OSS default: all-M2M OpenChoreo auth, never user-JWT pass-through, no impersonation header |
| **PAS strategy** | overlay-supplied `RequestAuthStrategy` that decides pass-through vs M2M (+ impersonation) per OC request |
| **overlay module** | separate Go module / `main` that imports `app` and wires cloud-specific `Options` |

*Product & platform terms (committed-truth, tenant gate) → [`docs/glossary.md`](../../docs/glossary.md).*

## Platform invariants

Cross-cutting rules live here once; each domain README carries only its *domain-specific*
invariants. **If a rule here and its named test disagree, the test wins** — these docs
point at enforcement, they don't restate it.

**Structural — CI-enforced by `internal/arch`** (run `go test ./internal/arch/...`):

- Persistence lives in the owning domain (`<domain>/repository.go`); no shared
  `models/`/`repositories/` → `TestGormFencedToDomainRepository`
- The platform kernel imports no domain → `TestPlatformImportsNoDomain`
- Domains name no `internal/feature/*` and reach peers only through ports →
  `TestDomainsAreFeatureFree`
- A domain root never imports its own slices; a slice never imports a sibling →
  `TestDomainRootNeverImportsItsSlices` · `TestSliceNeverImportsSibling`
- HTTP aggregators declare no methods → `TestAggregatorsDeclareNoMethods`
- delivery's `task ⊥ run` split — dispatch has exactly one door →
  `TestTaskRunSplit`
- the machine-block encoding stays a pure domain leaf → `TestTaskmetaIsPure`
- The legacy flat layout is gone; every domain landed → `TestFlatPackagesDeleted` ·
  `TestAllDomainsLanded`
- Secret-backend SDKs are fenced to `platform/secrets` → `TestImportFences`
  (in `platform/secrets`)
- Every package that imports the DB harness terminates its container in
  `TestMain` (`dbtest.Main`), so `make test-db` leaves no Postgres on the host →
  `TestDBTestPackagesShutDownTheirContainer`

**Hygiene — CI-enforced by `make deadcode-check`:**

- No function is unreachable from the `cmd/aep-api` main, with tests *not* counting
  as callers → `scripts/deadcode.sh` (rationale + marker policy inline). Test seams
  and unwired infra carry a `//deadcode:keep` marker.

**Runtime — enforced by middleware + component tests:**

- **Deny-by-default tenant gate.** A request's org comes only from a verified JWT claim —
  never from a path, query, or body — so cross-org access is unrepresentable →
  `edge/tenant_gate_test.go` + every domain's `*_component_test.go`
- **One org per install.** A token that does not declare the install's org handle reads
  as no org, on the user edge and on every machine-token verifier; aep-api asks no IdP
  about an org → `platform/auth/dialect/dialect_test.go` (`TestOrg_OnlyTheInstallsOrg`)
- **Who creates the objects on the IdP of generated apps.** One install-wide setting
  (`ENVIRONMENT_IDP_OBJECTS`, `config.EnvironmentObjects`): `thunder`, AE on a ThunderID it
  administers, or `imported`, the IdP's admin by hand. With `imported` aep-api holds no admin
  credential and has no directory there (`identity.ErrObjectsImported`); the sign-in operator
  reads the same setting. With `thunder`, the `client-id` audience rule and a scope prefix stop
  aep-api at start: a ThunderID can honour neither. → `config/config_test.go`,
  `app/identity_targets_test.go`
- **One name for a scope on the IdP of generated apps.** A design names a permission scope by
  its handle (`claims:read`). Where the install's IdP puts a text before each scope of a project
  (`ENVIRONMENT_IDP_SCOPE_PREFIX`, `config.ScopePrefix`), every part that names or reads a scope
  gets the install's one value from the composition root: the sign-in client's scope list
  (`dependencies/provisioning`) and each operation's scope on the gateway (`projects`), both
  spelled by `securityspec.ScopeName`; a service's `GATEWAY_SCOPE_PREFIX` (`projects`, through the
  `api-configuration` trait); and a web app's `<DEP>_SCOPE_PREFIX` (`dependencies/runtimeconfig`).
  The empty value is no prefix, and then none of them changes a thing. The value is set when the
  install is made and is not changed after: a project's sign-in client keeps the scope list it was
  first provisioned with, and a release keeps the policy it was cut with →
  `platform/securityspec` (`TestClientScopesCarryTheScopePrefixOnHandlesOnly`) ·
  `projects/api_operations_test.go` (`TestDesiredDeploymentFor_ScopePrefixNamesTheScopeAsTheIdPDoes`)

## Where to look

- A domain's boundaries, ports, and local invariants → its README (table above).
- Why a structural rule exists / how it's enforced → the named test in `internal/arch`,
  or the package's `doc.go`.
- Decisions → [`docs/decisions/`](../../docs/decisions/) (this ladder is
  [ADR-0008](../../docs/decisions/ADR-0008-architecture-in-readme-ladder.md)).
- Why delivery executes a version as one milestone run, and what that costs →
  [ADR-0011](../../docs/decisions/ADR-0011-milestone-is-the-unit-of-execution.md).

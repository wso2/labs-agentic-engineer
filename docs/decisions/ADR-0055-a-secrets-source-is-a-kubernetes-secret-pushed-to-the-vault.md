# ADR-0055 — A secret's source is a Kubernetes Secret, pushed to the vault

**Status:** Accepted · 2026-11-30
**Amends:** [ADR-0047](ADR-0047-an-org-secrets-value-lives-only-in-vault.md)
(decision 2: where a write goes)
**Detail:** `services/aep-api/internal/clients/openchoreo` (the secrets
provider over OpenChoreo's Secret API), `tools/aectl/internal/platformsecrets`
(the platform's source Secret), the platform chart's
`templates/external-secrets/` (`push-secret.yaml`, `_helpers.tpl`),
`tools/aectl/AGENTS.md` and
`deployments/README.md` ("Local OpenBao restart recovery")

## Context

AE wrote secrets straight into OpenBao in two places. aep-api wrote each org
secret under its own OpenBao policy, and aectl port-forwarded to OpenChoreo's
OpenBao, borrowed a service account's token and wrote the platform's own
secrets (the Postgres password, the IdP client secrets, the relay seed) under
`aep/*`. Both knew OpenBao's address, auth and API. The local OpenBao keeps
everything in memory, so a pod restart lost every `aep/*` key, and aectl
carried code to restore each one from the Secret ESO had last synced it into.

## Decision

**AE never talks to the vault. Every secret AE writes has a Kubernetes Secret
as its source, and an ESO PushSecret copies it to the vault.**

1. **Org secrets go through OpenChoreo's Secret API.** aep-api stores each
   one there. OpenChoreo keeps it as a Secret in `openchoreo-kv-<ns>` and
   pushes it to the plane's store. This replaces "locally straight to OpenBao"
   in ADR-0047 decision 2; the rest of that decision holds.
2. **The platform's own secrets are one Secret that aectl writes.**
   `aep-platform-secrets` in `aep-kv` (`platform_secrets.namespace`) holds one
   key per path: the path without `aep/`, `/` as `.`. aectl creates the
   namespace; Helm owns neither, so uninstalling the chart keeps them.
3. **The chart pushes it to OpenChoreo's store.** One PushSecret
   (`updatePolicy: Replace`, `deletionPolicy: None`) copies the Secret to the
   ClusterSecretStore that the OpenChoreo plane `oc.secret_target_plane`
   names (`spec.secretStoreRef`), the same store OpenChoreo's Secret API
   writes the org secrets to. The chart creates no store: aectl reads the
   name from the plane and passes it as `platformSecrets.secretStore`, and
   the chart does not render without it. The ExternalSecrets that pods read
   use the same store.
4. **The Secret is one store entry, as OpenChoreo pushes its secrets.** The
   PushSecret pushes the whole Secret as one value to the entry
   `platformSecrets.storeKey` (default `aep-platform-secrets`), and each
   ExternalSecret reads its key as a property of that entry. The entry name
   is lowercase letters, digits and `-`, with `/` between segments; the chart
   refuses to render one that is not. A test renders every config and checks
   that each property the chart and the SRE ExternalSecrets read is a key
   aectl writes.
5. **Write once is aectl's.** A generated secret is created only when its key
   is absent; an input is overwritten; an imported one is only checked. aectl
   stops before Helm when a key the chart pushes is missing.
6. **Only a complete Secret is pushed.** A push replaces the whole entry, so a
   Secret missing a key would drop that property for every reader. The
   PushSecret selects the Secret by the label
   `aep.wso2.com/platform-secrets: complete`, not by name. A write never sets
   the label: aectl seals the Secret once it holds every key the platform
   reads (`platform install`, `platform update`, and `secret import` when
   nothing is missing). A Secret recreated by an import stays unsealed, and
   ESO pushes nothing from it, on its schedule or on a force-sync.

## Consequences

- A plaintext copy of every secret sits in etcd: OpenChoreo's
  `openchoreo-kv-<ns>` Secrets and `aep-platform-secrets`. Kubernetes RBAC on
  those namespaces is what protects them.
- OpenChoreo's Secret API returns a secret's value to a caller with read
  rights on it.
- A restart of the in-memory local OpenBao loses nothing: each PushSecret
  pushes its source back within the hour, or at once on a force-sync.
- Losing `aep-platform-secrets` loses the only copy aectl keeps. A new
  install then generates new values, which rotates them behind the Postgres
  volume, Thunder and GitHub.
- The vault behind the store is OpenChoreo's choice. Replacing it, or
  renaming the store, needs no change to aep-api, aectl or the chart.
- AE runs on the stores OpenChoreo's Secret API runs on: the store must
  accept a whole Secret pushed as one value, which OpenChoreo's Secret API
  needs too. One entry also keeps the push free of per-key deletes, which
  AWS Secrets Manager and Azure Key Vault apply to the whole secret.
- The entry name is the only name AE puts in the store. A store that rejects
  `/` in names, such as Azure Key Vault, takes the default or any name
  without `/`.
- An install upgraded from the per-path layout keeps its old `aep/*` entries
  in the store: `deletionPolicy: None` never deletes them, and nothing reads
  them.

## Alternatives considered

- **aectl writes the vault directly** (the previous design). Rejected: it
  ties the installer to OpenBao's address, auth and API, and needs its own
  recovery after every local OpenBao restart.
- **Plain Secrets, no vault.** aectl writes the Secrets the pods read.
  Rejected: the observability namespace reads the same paths through the
  store, and an operator could no longer put a real vault behind the chart.
- **The platform's secrets through OpenChoreo's Secret API.** Rejected: the
  platform's pods are not OpenChoreo components, and aectl's own client
  secret would have to be stored through the API that needs it.
- **PushSecret `updatePolicy: IfNotExists`.** Rejected: when the vault and
  the source disagree, the vault silently wins and the source stays wrong, so
  aectl would read a value the pods do not use.
- **One Secret and one PushSecret per path.** Rejected: about twenty of each
  for no gain once aectl checks every pushed key before Helm.
- **The chart's own ClusterSecretStore.** Rejected: it repeated OpenChoreo's
  store with the vault's address, auth role and service account in the chart,
  so AE still knew the vault.
- **A default store name in the chart, or Helm's `lookup`.** Rejected: a
  default is a guess when OpenChoreo names its store differently, and
  `lookup` returns nothing under `helm template` and dry runs.
- **Flat keys that every provider accepts** (no `/`). Rejected: OpenChoreo's
  own keys use `/`, so AE would be stricter than the platform it runs on for
  no store it could then add.

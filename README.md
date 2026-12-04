# Flux4Swarm

**Move from Docker Swarm to Kubernetes one service at a time, with the
data, without a big-bang weekend.**

Flux4Swarm is GitOps for Docker Swarm that reads the same Git repository as
[Flux v2](https://github.com/fluxcd/flux2) on Kubernetes. One repository of
genuine Flux objects and plain Kubernetes manifests runs both platforms:
stock Flux applies it to Kubernetes, and Flux4Swarm builds it with the real
kustomize library and turns it into Swarm services, configs, secrets,
volumes and Traefik labels.

- **Start from what runs today.** `flux4swarm import` turns a live Swarm
  (stacks, Traefik labels, configs, secrets) into Flux and Kubernetes
  manifests in GitHub or Azure DevOps, with a readiness report of what still
  blocks each service on Kubernetes.
- **Keep teams shipping.** With `import --watch` the Swarm stays the source
  of truth: every `docker stack deploy` becomes a commit that Flux rolls out
  on Kubernetes too, so platform work starts while production runs.
- **Bring the data along.** Volumes on any driver, however exotic, are
  backed up incrementally with restic and restored by VolSync into the
  matching PersistentVolumeClaims, continuously if you like, so the copy on
  Kubernetes is minutes behind.
- **Cut over by label.** Put `flux4swarm.io/migrate=kubernetes` on a
  service: Flux4Swarm stops it on Swarm, copies the last increment, hands it
  to Kubernetes in Git and keeps it stopped on Swarm. Downtime is the last
  increment, and a rollback is one deleted directory.
- **Watch it happen.** Prometheus metrics, Grafana dashboards and alerts
  cover the Swarm controller, the export, every volume sync and every cutover.
- **Or just run Swarm the GitOps way.** `flux4swarm controller` reconciles
  the repository to Swarm like Flux's kustomize-controller, with drift
  detection, pruning and notifications.

See [docs/architecture.md](docs/architecture.md) for the design and the
complete mapping.

## Modes

| Mode | Command | Use it to |
|------|---------|-----------|
| **Import** | `flux4swarm import` | Export services, configs, secrets (as ExternalSecrets), volumes and Traefik routes (as Gateway API HTTPRoutes) from a running Swarm to a directory or straight to a GitHub / Azure DevOps repository. |
| **Merge** | `flux4swarm merge` | Combine the imports of several Swarms (development, acceptance, production) into a shared Kustomize base plus a small overlay per environment that only patches what differs. |
| **Continuous import** | `flux4swarm import --watch` | Keep the Swarm as the source of truth (teams keep using `docker stack deploy`) and commit every change to Git, so Flux keeps a Kubernetes cluster in sync while the platform team adds Kubernetes-only features on top. |
| **GitOps** | `flux4swarm controller` (loop) / `flux4swarm reconcile` (one pass) | Pull the repository, build it like Flux's kustomize-controller, apply it to Swarm, prune what was removed and wait for services to converge. |
| **Volume data** | `flux4swarm volume-backup` / `import --volsync-sync` | Copy Swarm volumes (any volume driver) to restic repositories that VolSync restores into the matching PersistentVolumeClaims, once or continuously while the services keep running on Swarm. |
| **Kubernetes import** | `flux4swarm kube-import` | Export what was deployed to a Kubernetes cluster without Flux (kubectl, Helm, operators) as Flux manifests, once or continuously (`--watch`), to bring it under GitOps, keep a versioned Git backup, or rebuild it on another cluster or a Swarm. |
| **Kubernetes volume backup** | `flux4swarm kube-backup` | Back up PersistentVolumeClaims with VolSync to restic, once or on a schedule, so another cluster restores them (`kube-import --volsync`), for disaster recovery or a move between clusters. |
| **Service-by-service cutover** | `flux4swarm import --watch --migrate` | Move one labelled service at a time: stop it on Swarm, copy the last data increment, hand it to Kubernetes in Git, and keep it stopped on Swarm until you roll it back. |

A typical migration: import once with `--bootstrap`, review the commit,
start the controller on the Swarm, and point Flux on Kubernetes at the same
repository (`flux bootstrap` adds `gotk-components.yaml`). With several
Swarms (development, acceptance, production), import each into its own
`clusters/<env>` and run `flux4swarm merge` before reviewing, so the shared
manifests live once in `apps/base` and each environment only keeps its
differences (see [Several Swarms](#several-swarms-shared-base-and-per-environment-overlays));
with `import --watch --merge ...` on every Swarm the base and overlays are
kept up to date continuously. Kubernetes-only
features (sidecars, httpGet probes, autoscalers, canaries, HelmReleases, ...)
never fail the Swarm side: they are skipped with a warning, so new
Kubernetes work can start while Swarm is still live. See
[docs/kubernetes-and-swarm.md](docs/kubernetes-and-swarm.md) for the policy
and a repository layout for the migration.

## Install

Releases publish binaries for Linux, macOS and Windows (amd64, arm64) on the
[releases page](https://github.com/olljanat-ai/flux4swarm/releases) and
multi-arch images (linux/amd64, linux/arm64) to
`ghcr.io/olljanat-ai/flux4swarm` (tags `X.Y.Z`, `X.Y` and `latest`). Each
release has SPDX SBOMs and keyless [cosign](https://github.com/sigstore/cosign)
signatures for the checksums file and the images:

```sh
cosign verify ghcr.io/olljanat-ai/flux4swarm:latest \
  --certificate-identity-regexp 'https://github.com/olljanat-ai/flux4swarm/.github/workflows/release.yml@refs/tags/.*' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

Or build from source:

```sh
go install github.com/olljanat-ai/flux4swarm/cmd/flux4swarm@latest
# or
make build          # bin/flux4swarm
docker build -t flux4swarm .
```

`flux4swarm version` prints the version, commit and build date.
To cut a release, push a `vX.Y.Z` tag, or run the **release** workflow from the Actions tab with the version (e.g. `0.1.0`); it tags the head of the selected branch and runs GoReleaser.

Flux4Swarm talks to the Docker Engine API of a Swarm **manager** and honours
`DOCKER_HOST`, `DOCKER_TLS_VERIFY` and `DOCKER_CERT_PATH`.

## Import an existing Swarm

```sh
# To a local directory
flux4swarm import --cluster prod --output ./fleet --bootstrap --secret-store-provider vault

# Straight to GitHub
export GIT_USERNAME=git GIT_PASSWORD=<GitHub PAT with contents:write>
flux4swarm import --cluster prod --bootstrap --git-url https://github.com/acme/fleet --branch main

# Straight to Azure DevOps
export GIT_USERNAME=pat GIT_PASSWORD=<Azure DevOps PAT with Code read & write>
flux4swarm import --cluster prod --bootstrap --git-url https://dev.azure.com/acme/platform/_git/fleet
```

Result (one directory per Docker stack = Kubernetes namespace):

```
clusters/prod/
├── flux-system/
│   ├── gotk-sync.yaml              # GitRepository + Kustomization (Flux format)
│   └── kustomization.yaml
└── apps/
    ├── kustomization.yaml
    ├── shop/                       # stack "shop"
    │   ├── namespace.yaml
    │   ├── deployment-api.yaml     # service shop_api
    │   ├── service-api.yaml        # ClusterIP for the Traefik backend port
    │   ├── service-api-public.yaml # LoadBalancer for published ports
    │   ├── configmap-appconf.yaml
    │   ├── externalsecret-dbpw.yaml
    │   ├── secretstore.yaml
    │   ├── persistentvolumeclaim-apidata.yaml
    │   ├── httproute-api.yaml      # from traefik.http.routers.api.*
    │   ├── middleware-api-auth.yaml # Traefik Middleware CRD (no Gateway API equivalent)
    │   └── kustomization.yaml
    └── traefik/gateway.yaml        # GatewayClass + Gateway, one listener per entrypoint
```

Docker never returns secret values, so put each secret into the store under
the key in its ExternalSecret `remoteRef.key`. Env values, however, are
returned as they are, so a `DB_PASSWORD` from `docker stack deploy` would
end up in Git. Import therefore moves env vars whose name contains a
well-known secret word (case-insensitive: `PASSWORD`, `PASSWD`, `SECRET`,
`TOKEN`, `API_KEY`, `APIKEY`, `ACCESS_KEY`, `PRIVATE_KEY`, `CREDENTIAL`,
`CONNECTION_STRING`, `CONNECTIONSTRING`) into one ExternalSecret per service,
`externalsecret-<service>-env.yaml`, with the remote key
`<prefix><swarm service name>-<ENV_NAME>`, and the Deployment uses
`valueFrom.secretKeyRef`. A note lists each converted variable and key; put
the current value into the store. Names ending in `_FILE`, `_PATH` or `_DIR`
(`MYSQL_PASSWORD_FILE=/run/secrets/db`), empty values and Swarm templates stay
plain. Add your own name parts with `--secret-env-name LICENSE` (repeatable)
or turn the built-in list off with `--no-default-secret-env-names`. Only
names are matched; values are not inspected, so a secret under another name
is still exported as is. Everything that has no
Kubernetes equivalent (update policies, extra labels, placement preferences,
...) is kept in the `swarm.flux4swarm.io/service-spec` annotation, so
reconciling the export gives the same Swarm services back. `--adopt` keeps
the running image digests and, after the export is written, labels every
service the export reproduces exactly as owned by the `flux-system`
Kustomization (`--adopt-owner`), so the first reconcile changes nothing.
Only labels are changed, so no task restarts. Services that use secrets are
left for the first reconcile, because their new secret versions are created
from the secret store. Import prints every Swarm object it did not export
(`skipped: Service/tmp_debug (matches --exclude)`), so nothing is dropped
silently.

### Migration readiness report

Every export also writes `clusters/<cluster>/MIGRATION.md`: per service, a
checklist of what stands between it and Kubernetes. **Blockers** must change
first: bind mounts (hostPath), the Docker socket, ports published in host
mode, placement constraints with no nodeSelector equivalent, and environment
variables that look like plain text credentials (`*_PASSWORD`, `*_TOKEN`,
URLs with a password; values are never written to the report). **Checks**
work after the move but need a decision on the cluster: load balancers for
published ports, node labels, storage classes for volume drivers, log
drivers, attached networks, and Swarm-only settings that Kubernetes ignores.
The file has no timestamps, so with `--watch` it changes only when the Swarm
does, and the Git history shows the checklist shrinking. For a one-shot run
without writing anything:

```sh
flux4swarm migration-report --cluster prod            # Markdown to stdout
flux4swarm migration-report --json --fail-on-blockers # for CI; exit 2 while blockers remain
```

### Moving volume data

`import --volsync` adds a [VolSync](https://volsync.readthedocs.io)
ReplicationDestination to every PersistentVolumeClaim, and
`flux4swarm volume-backup shop_db` copies the Swarm volume to the restic
repository that it restores from. The copy is read through Docker with the
volume's own driver, so NFS options, plugins and cluster volumes work the
same as local volumes. For large volumes, `volume-backup --every 15m` and
`import --volsync-schedule` keep both sides in sync incrementally, so the
cutover only copies the last changes. `volume-backup --restore` copies the
other way for a rollback.

With `import --watch` all of it runs on its own:

```sh
flux4swarm import --watch --cluster prod --git-url https://github.com/acme/fleet \
  --volsync-sync 15m --migrate
docker service update --label-add flux4swarm.io/migrate=kubernetes shop_db
```

`--volsync-sync` keeps a sync service running for every volume and
restores on a matching schedule. It takes an interval (`15m`) or a cron
schedule (`0 1 * * 1-5`), and the service label
`flux4swarm.io/volume-sync-schedule` sets it per application, so the
largest volumes copy outside business hours. `--migrate` cuts over each labelled
service: it stops the service on Swarm, backs up the last increment, moves
it to `migrated/` in Git, where Flux restores the data before it starts
the workload, and keeps it stopped on Swarm until it is rolled back. Every
step is logged and recorded in `migrated/<namespace>/<name>/MIGRATED.md`.
`--volsync-restore-first` instead builds clusters from scratch, such as a
nightly test cluster, that restore the newest data before the applications
start ([CI examples](examples/nightly-test-clusters/README.md) for Azure
DevOps and GitHub Actions, with Kubernetes or Swarm as the target). See
[docs/kubernetes-and-swarm.md](docs/kubernetes-and-swarm.md#moving-volume-data-restic--volsync)
and the [metrics and dashboard](docs/monitoring.md#volume-sync-and-migration).
[docs/performance.md](docs/performance.md) has measured times for one 10 GB
volume and for 100 volumes of 100 MB: first copy, increments, restores and
cutover downtime.

### Keep exporting (Swarm stays the source of truth)

`import --watch` keeps running: it exports again after every Swarm service,
config or secret event (after `--debounce`, default 5s, so one `docker stack
deploy` gives one commit) and every `--interval` (default 10m), and commits
only when the export differs. Swarm is not changed (`--adopt` is refused),
except by the sync services of `--volsync-sync` and the cutovers of `--migrate`.
The export owns `clusters/<cluster>/apps/` and `MIGRATION.md` and rewrites them every time; files
anywhere else, such as `flux-system/` or the platform team's overlays and
patches, are created once when missing and then left alone. That is how
Kubernetes-only features are added on top, see
[docs/kubernetes-and-swarm.md](docs/kubernetes-and-swarm.md#keep-kubernetes-in-sync-with-a-live-swarm).
Before each commit the tree is kustomize-built like Flux does, including
those overlays; if an overlay no longer matches Swarm (a patched service was
renamed or removed) the export is not pushed and the failure is logged, so
Flux keeps the last export that worked.

Each commit message says what changed, grouped by namespace, so the Git
history reads as an audit log of the Swarm, for example
`shop: api image 1.4→1.5, removed tmp-debug`. When the list is too long for
one line the subject counts the changes (`Sync Docker Swarm state: 12
changes in shop, web`) and the body lists them. `--commit-message` sets a
fixed message instead.

```sh
flux4swarm import --watch --cluster prod --bootstrap --git-url https://github.com/acme/fleet
```

To run it as a Swarm service see
[deploy/flux4swarm-export-stack.yaml](deploy/flux4swarm-export-stack.yaml),
which also backs up every exported volume with restic each night at 01:00
UTC and keeps a week of snapshots (`--volsync-sync "0 1 * * *"
--volsync-keep 7`), to Azure Blob Storage or S3 (see
[Repository: S3 or Azure Blob Storage](docs/kubernetes-and-swarm.md#repository-s3-or-azure-blob-storage)),
with the restic settings read from Docker secrets through
`RESTIC_PASSWORD_FILE` and friends.
A failed export is retried, so watch mode never exits on an expired token or
a rejected push. It serves `/healthz`, `/status` and `/metrics` on
`--listen` (default `:9797`); `/healthz` fails once no export succeeded for
`--unhealthy-after` (default 3 x `--interval`). See
[docs/monitoring.md](docs/monitoring.md#import---watch) for the metrics and
alerts.

### Several Swarms: shared base and per-environment overlays

Import each Swarm into its own cluster directory, then let `merge` move
what they share into `apps/base` and rewrite each `clusters/<env>/apps` as
an overlay with only that environment's objects and patches (image tags,
replicas, env vars, config data, Traefik hosts, ...):

```sh
DOCKER_HOST=ssh://dev-manager  flux4swarm import --cluster development --bootstrap --output fleet
DOCKER_HOST=ssh://prod-manager flux4swarm import --cluster production  --bootstrap --output fleet
flux4swarm merge --env development --env production --output fleet
```

Every overlay is checked to build back to exactly its import. See
[docs/kubernetes-and-swarm.md](docs/kubernetes-and-swarm.md#several-environments-one-shared-base).

#### Several Swarms with a shared base, continuously

The recommended setup for live Swarms: one `import --watch` per Swarm
(for example as a service like
[deploy/flux4swarm-export-stack.yaml](deploy/flux4swarm-export-stack.yaml)
on each Swarm), all pushing to the same repository with `--merge`:

```sh
flux4swarm import --watch --cluster production --bootstrap \
  --merge development --merge acceptance --merge production \
  --git-url https://github.com/acme/fleet
```

Each commit holds that Swarm's fresh export plus a deterministic
regeneration of `apps/base` (`--base-path`) and every listed environment's
overlay already in the repository, exactly as `merge` would write them.
Each watcher only reads the Swarm of its own `--cluster`; the other
environments come from their last commit, so their overlays keep building
to the same objects. Give the same `--merge` list, in the same order, to
every watcher (the first environment wins ties). Environments not exported
yet are left out until they are. When two watchers push at the same time,
the loser clones again and redoes its export on the new tip (up to 5 tries).
`--merge` needs the default `--path`.

### Services outside a stack

Services, configs and secrets without a `com.docker.stack.namespace` label
(made with `docker service create` and friends) go to the namespace given
with `--default-namespace` (env `FLUX4SWARM_DEFAULT_NAMESPACE`, default
`default`). The controller treats that namespace the same way: objects in it
are deployed without a `<namespace>_` prefix or stack label, and manifests
without `metadata.namespace` land in it. To move several dedicated Swarms
into one shared Kubernetes cluster, give each its own namespace and use the
same value for `import` and `controller`:

```sh
flux4swarm import --default-namespace team-a --cluster prod --output ./fleet
flux4swarm controller --default-namespace team-a --config clusters/prod/flux-system/gotk-sync.yaml
```

Stacks keep mapping to the namespace of the same name. Don't pick a default
namespace that is also a stack name on that Swarm, because both would then
share one Kubernetes namespace.

## Import and back up a Kubernetes cluster

Clusters that were set up by hand (`kubectl apply`, `helm install`) can be
brought into the same Git layout, backed up, and moved to another cluster.
`kube-import` reads the cluster of your kubeconfig (`--kubeconfig`,
`--context`, `KUBECONFIG` or in-cluster) and writes one directory per
namespace to `clusters/<cluster>/apps`, to `--output` or straight to Git:

```sh
flux4swarm kube-import --cluster prod --bootstrap --git-url https://github.com/acme/fleet \
  --secret-store-provider vault --secret-values ./prod-secrets.json
```

- **Only what is not in Git yet.** Objects Flux applied, objects with an
  owner (ReplicaSets, Pods, Jobs of CronJobs, Secrets of ExternalSecrets,
  cert-manager certificates), runtime objects (Events, Endpoints, Leases, the
  `default` ServiceAccount, `kube-root-ca.crt`) and the system namespaces
  (`kube-*`, `flux-system`, `volsync-system`) are skipped, and each skip is
  printed. `--namespace` picks namespaces (system ones too, when named),
  `--exclude` takes a regular expression on `namespace/Kind/name`,
  `--include-flux-managed` keeps Flux's objects, and `--cluster-scoped` adds
  ClusterRoles, ClusterRoleBindings, CRDs, StorageClasses, IngressClasses,
  PriorityClasses, GatewayClasses, ClusterIssuers and ClusterSecretStores to
  `apps/_cluster`.
- **Portable manifests.** Everything the cluster fills in (uid,
  resourceVersion, managedFields, status, last-applied-configuration,
  clusterIP, allocated nodePorts, a claim's volumeName and binding
  annotations, Job selectors) is removed, so the export applies to an empty
  cluster and `--watch` commits only real changes. `--storage-class
  local-path=managed-csi` renames storage classes for a target with other
  storage.
- **No secret values in Git.** Every Secret becomes an ExternalSecret with
  one store key per value, `<prefix><namespace>-<secret>-<key>`, keeping
  its type (`kubernetes.io/tls`, `dockerconfigjson`, ...), labels and
  annotations; binary values use `decodingStrategy: Base64`.
  `--secret-values FILE` writes the current values, by store key, to a local
  JSON file (mode 0600) for loading into Vault or Key Vault; delete it
  afterwards.
- **Helm releases** are exported as the manifests Helm rendered, and a note
  names each release and chart so you can turn it into a HelmRelease.
- **Keep a Git backup.** `kube-import --watch --interval 10m` exports again
  every interval and commits only what changed, with a commit message that
  says what changed, so the Git history is an audit log of hand-made
  changes.

The export is the repository format Flux4Swarm already uses, so Flux on
another Kubernetes cluster applies it as it is, and `flux4swarm controller`
deploys its Deployments, Services, ConfigMaps and claims to a Swarm (the
Kubernetes-only kinds are skipped with a warning).

### Back up volume data and move it to another cluster

`kube-backup` creates a VolSync ReplicationSource (restic mover) and its
repository Secret for each claim on the source cluster (VolSync must be
installed there). Each claim goes to its own repository,
`<RESTIC_REPOSITORY>/<namespace>/<claim>`, the same layout as
`volume-backup` on Swarm, so the ReplicationDestinations that `kube-import
--volsync` writes restore it on the target cluster, and `volume-backup
--restore` into the Swarm volume of the same stack and name:

```sh
export RESTIC_REPOSITORY=s3:https://s3.example.com/backups/k8s-prod RESTIC_PASSWORD=... AWS_ACCESS_KEY_ID=... AWS_SECRET_ACCESS_KEY=...
flux4swarm kube-backup --all                       # one backup of every bound claim now, waits for it
flux4swarm kube-backup shop/data --schedule 1h     # keep backing up in the cluster, incrementally
flux4swarm kube-backup --all --schedule "0 1 * * *" --keep 7 --copy-method Snapshot   # nightly CSI snapshots, a week kept
flux4swarm kube-backup --all --delete              # stop: remove the ReplicationSources (the data stays)
```

`--copy-method Direct` (default) reads the claim as it is and works on any
storage; `Snapshot` or `Clone` take a point-in-time copy of a claim in use
and need a CSI driver (`--volume-snapshot-class`). The restic settings come
from the environment or from `<NAME>_FILE` files, like `volume-backup`.

To move everything to a new cluster with the data:

```sh
# 1. Pre-seed while the old cluster runs (repeat or --schedule for large volumes)
flux4swarm kube-backup --all
# 2. Stop the workloads that mount the claims and take the last increment
flux4swarm kube-backup --all --final
# 3. Export the old cluster for the new one: restore every claim first, then start the apps
flux4swarm kube-import --cluster new --bootstrap --volsync-restore-first \
  --git-url https://github.com/acme/fleet --storage-class gp2=managed-csi
# 4. Store the base repository, password and credentials under the volsync-* keys
#    of the secret store, then flux bootstrap the new cluster on clusters/new
```

`--final` scales the Deployments and StatefulSets that mount the claims to 0
and records their replica counts in the annotation
`flux4swarm.io/stopped-replicas`; `kube-import` exports those counts, so the
new cluster starts them as they ran. With `--volsync-restore-first` Flux applies the
claims and their one-off restores from `clusters/new/data` first and starts
`apps/` only once every claim is restored. For a warm standby instead,
`kube-import --volsync --volsync-schedule "0 * * * *"` keeps restoring into
the target's claims while its workloads that mount one are held (0
replicas, Jobs and CronJobs suspended).

## Run the GitOps controller

```sh
# From the Flux manifests written by import (or by flux bootstrap)
flux4swarm controller --config clusters/prod/flux-system/gotk-sync.yaml

# Or with flags
flux4swarm controller --url https://github.com/acme/fleet --branch main --path ./clusters/prod

# One pass for CI or debugging; exits non-zero if anything is not Ready
flux4swarm reconcile --path ./clusters/prod --dry-run      # local directory
flux4swarm reconcile --url https://dev.azure.com/acme/platform/_git/fleet --path ./clusters/prod --wait
```

Sources can be a `GitRepository` (branch, tag, commit or `ref.semver`, e.g.
`--semver '>=1.0.0 <2.0.0'`) or an `OCIRepository` with artifacts pushed by
`flux push artifact`:

```sh
flux push artifact oci://ghcr.io/acme/fleet:1.4.0 --path ./clusters/prod \
  --source "$(git config --get remote.origin.url)" --revision "1.4.0@sha1:$(git rev-parse HEAD)"
flux4swarm controller --url oci://ghcr.io/acme/fleet --semver '1.x'
```

or the same objects in a `--config` file (`kind: OCIRepository`,
`spec.ref.semver`, `spec.secretRef` with a `.dockerconfigjson`).

## See drift before applying

`flux4swarm diff` takes the same flags as `reconcile` and prints a unified
diff of every service and config that would change, like `flux diff
kustomization`. Docker defaults, IDs and pinned image digests are left out,
so only real differences show. Secret values are never shown. It exits 0
when Swarm matches Git, 1 when it differs and 2 on errors, so it works as a
CI gate.

```console
$ flux4swarm diff --path ./clusters/prod
Kustomization flux-system/flux-system:
► Service/shop_web drifted (spec changed)
--- live/Service/shop_web
+++ desired/Service/shop_web
@@ -5,7 +5,7 @@
 Mode:
   Replicated:
-    Replicas: 2
+    Replicas: 1
  skipped: policy/v1 PodDisruptionBudget shop/web (kind has no Swarm equivalent)
```

## Manage a running controller

`get`, `suspend` and `resume` talk to a running controller's status API, like
the flux CLI talks to Kubernetes (`--server`, default
`http://127.0.0.1:9797` or `FLUX4SWARM_SERVER`):

```sh
flux4swarm get all                     # or: get kustomizations, get sources git; -A, -o json
flux4swarm suspend kustomization apps
flux4swarm resume kustomization apps   # waits until it reconciled (--wait=false to skip)
flux4swarm suspend source git flux-system
```

A suspend through the API is kept in memory until `resume` or a controller
restart; for a lasting one set `spec.suspend: true` in Git (which `resume`
cannot override). Set `--api-token` (or `FLUX4SWARM_API_TOKEN`) on the
controller to require `Authorization: Bearer <token>` on the POST endpoints;
the CLI sends the same variable.

## One shared Key Vault for many namespaces

Several teams can share one Azure Key Vault, each reading only its own
secrets, with
[Azure ABAC conditions on the secret name](https://learn.microsoft.com/en-us/azure/key-vault/general/rbac-abac)
(preview). Name every secret `<namespace>--<name>`, give each namespace its
own identity, and give that identity **Key Vault Secrets User** on the vault
with the condition:

```
(
  !(ActionMatches{'Microsoft.KeyVault/vaults/secrets/getSecret/action'})
  OR
  @Resource[Microsoft.KeyVault/vaults/secrets:name] StringStartsWith 'shop--'
)
```

Flux4Swarm reads each value by name (`getSecret`) and never lists the vault,
so the condition doesn't break it. Three options put the pieces in place:

- **`import --secret-key-format '{namespace}--{name}'`** (and `kube-import`)
  names the store keys after their namespace: `shop--dbpw` for the Docker
  secret `shop_dbpw`, `shop--web-DB-PASSWORD` for a secret env var of
  `shop_web`, `shop--volsync-restic-password` for the VolSync repository.
  `{name}` is the name inside the namespace; `--secret-key-prefix` still
  goes in front. Import fails when a namespace contains the separator
  (`--` here), because `shop--` would also match `shop--admin--*`.
- **`controller --namespaced-store-credentials`** (env
  `FLUX4SWARM_NAMESPACED_STORE_CREDENTIALS=true`; `reconcile` and `diff`
  too) scopes store credentials to namespaces, as Kubernetes does with the
  Secrets a SecretStore names: the `authSecretRef` `{name: azure-keyvault}`
  of a SecretStore in `shop` reads the credential `shop.azure-keyvault`
  (`<dir>/shop.azure-keyvault/clientId` or
  `<dir>/shop.azure-keyvault_clientId`). A SecretStore can't name another
  namespace's credentials, and namespace names have no dots, so no
  manifest can log in as another namespace's identity. A ClusterSecretStore
  reads the plain name, or `<namespace>.<name>` when its reference sets
  `namespace`. The SecretStore that import writes stays as it is: give each
  namespace its own service principal as Docker secrets named
  `<namespace>.azure-keyvault`.
- **ClusterSecretStore `spec.conditions`** are honoured like ESO:
  `namespaces` and `namespaceRegexes` limit which namespaces' ExternalSecrets
  may use the store (a store with `namespaceSelector` is refused, because
  Swarm namespaces have no labels). Keep platform stores to platform
  namespaces this way.

```yaml
# The shop namespace's service principal, for the controller service
secrets:
  shop-kv-client-id:     { external: true }
  shop-kv-client-secret: { external: true }
services:
  flux4swarm:
    environment:
      FLUX4SWARM_NAMESPACED_STORE_CREDENTIALS: "true"
    secrets:
      - { source: shop-kv-client-id,     target: shop.azure-keyvault_clientId }
      - { source: shop-kv-client-secret, target: shop.azure-keyvault_clientSecret }
```

On Kubernetes the same ExternalSecrets work with ESO and one SecretStore
per namespace using workload identity (`authType: WorkloadIdentity`). This
limits which vault secrets each namespace reads; it is not a security
boundary on Swarm as a whole: whoever can change a namespace's manifests can
also set the `swarm.flux4swarm.io/service-spec` annotation, bind mounts or
the Docker socket. Review tenant changes before they reach the branch the
controller reads.

## Deploy

As a Swarm service see [deploy/flux4swarm-stack.yaml](deploy/flux4swarm-stack.yaml).
Credentials (the `secretRef` of a GitRepository or SecretStore) are files in
`--credentials-dir` (default `/run/secrets`): `<name>/<key>` or
`<name>_<key>`, so Docker secrets such as `flux-system_password` work as is.
Status is served on `:9797`: `/status` (like `flux get all`, including the
`skipped` objects of each Kustomization and why), `/metrics`
(Flux-compatible Prometheus metrics, see [docs/monitoring.md](docs/monitoring.md)),
`/healthz`, `/readyz`, `POST /reconcile`,
`POST /suspend/{kind}/{namespace}/{name}` and `POST /resume/...`.

## Notifications and webhook receivers

Put Flux's own notification objects in the repository; stock Flux and
Flux4Swarm both use them. Alerts send the Kustomization and GitRepository
events of Flux4Swarm to Providers, and Receivers trigger a reconcile when Git
(or a registry) calls a webhook.

```yaml
apiVersion: notification.toolkit.fluxcd.io/v1
kind: Provider
metadata:
  name: slack
  namespace: flux-system
spec:
  type: slack             # or msteams, generic, generic-hmac, github, azuredevops
  channel: deployments
  secretRef:
    name: slack-webhook   # key "address" = the webhook URL
---
apiVersion: notification.toolkit.fluxcd.io/v1
kind: Alert
metadata:
  name: slack
  namespace: flux-system
spec:
  providerRef:
    name: slack
  eventSeverity: info
  eventSources:
    - kind: Kustomization
      name: '*'
    - kind: GitRepository
      name: '*'
---
apiVersion: notification.toolkit.fluxcd.io/v1
kind: Receiver
metadata:
  name: github
  namespace: flux-system
spec:
  type: github            # or gitlab, bitbucket, generic, generic-hmac, harbor, ...
  events: ["ping", "push"]
  secretRef:
    name: webhook-token   # key "token"
  resources:
    - kind: GitRepository
      name: flux-system
```

As with Git credentials, the secrets are files in `--credentials-dir`, e.g.
Docker secrets `slack-webhook_address` and `webhook-token_token`. For commit
statuses, point a `github` Provider at `https://github.com/acme/fleet`
(`token` = PAT, or the GitHub App keys) and an `azuredevops` Provider at
`https://dev.azure.com/acme/platform/_git/fleet` (`token` = PAT, or
`tenantId`/`clientId`/`clientSecret`), and alert on Kustomizations.

Receivers are served on `--receiver-listen` (default `:9292`, the port of
Flux's webhook-receiver) at the path Flux computes,
`/hook/sha256(token+name+namespace)`; `/status` shows it as `webhookPath`.
Publish only that port to the Git server, not `:9797`. Supported: Provider
types `generic`, `generic-hmac`, `slack`, `msteams`, `github`,
`azuredevops`; Receiver types `generic`, `generic-hmac`, `github`, `gitlab`,
`bitbucket`, `harbor`, `dockerhub`, `quay`, `nexus`, `acr`. CEL expressions
(`commitStatusExpr`, `resourceFilter`) are not evaluated.

## How Kubernetes objects map to Swarm

| Kubernetes | Swarm |
|------------|-------|
| Namespace `shop` | Docker stack `shop`: names `shop_<name>`, label `com.docker.stack.namespace`, network `shop_default` (the `--default-namespace`, `default` unless set, has no prefix) |
| Deployment / StatefulSet / DaemonSet / Job | replicated / replicated (slot-templated volumes) / global / replicated-job service |
| Service `LoadBalancer` / `NodePort` | published ports (`externalTrafficPolicy: Local` = host mode) |
| Service (any) | network alias, so `http://<service>` resolves like in Kubernetes |
| ConfigMap / Secret volume, env, envFrom | Docker configs / secrets (one per key, versioned by content) or env values |
| ExternalSecret + SecretStore | value fetched from Vault, Azure Key Vault or the fake provider, then a Docker secret |
| PersistentVolumeClaim | named volume `<ns>_<claim>`; driver and options from annotations |
| emptyDir / hostPath | anonymous volume or tmpfs / bind mount |
| HTTPRoute (+ Gateway, Traefik Middleware) | Traefik Swarm provider labels on the backend service |
| imagePullSecrets | registry auth for the service |

Swarm-only settings are annotations on the workload, which Flux ignores:
`swarm.flux4swarm.io/name`, `swarm.flux4swarm.io/networks`,
`swarm.flux4swarm.io/service-spec` (JSON merge patch on the Docker
ServiceSpec), `swarm.flux4swarm.io/container` (the container of a
multi-container pod that runs) and `swarm.flux4swarm.io/ignore`. Flux
components (`app.kubernetes.io/part-of: flux`) and kinds with no Swarm
meaning (RBAC, Ingress, CRDs, HPA, ...) are skipped; each skipped object and
the reason is listed under `skipped` in `/status` and in `reconcile` and
`diff` output. Fields Swarm cannot run are dropped and listed under
`warnings`; `--strict` makes them fail the Kustomization instead. Flagger
Canary targets roll back a failed update and autoscaled workloads run
`minReplicas`
([details](docs/kubernetes-and-swarm.md)).

## Git authentication

| Host | How |
|------|-----|
| GitHub | PAT: `username` + `password`. GitHub App: `provider: github` with `githubAppID`, `githubAppInstallationID`, `githubAppPrivateKey`. |
| Azure DevOps | PAT: `username` + `password`. Service principal: `provider: azure` with `tenantId`, `clientId`, `clientSecret`. |
| Any | `bearerToken`, or SSH with `identity` + `known_hosts`. |

## Flux compatibility notes

The most Flux compatible option was chosen wherever Swarm differs:

* One process replaces source-controller, kustomize-controller and
  notification-controller. Status is
  served over HTTP because Swarm has no custom resources.
* Builds use kustomize like Flux, including the generated
  `kustomization.yaml`, `targetNamespace`, `namePrefix/Suffix`, `patches`,
  `images`, `components`, `commonMetadata` and `postBuild.substitute`.
  `postBuild.substituteFrom` reads directories in the credentials directory.
* SOPS decryption is not supported; SOPS encrypted Secrets are skipped, use
  ExternalSecrets.
* Docker configs and secrets are immutable, so they are versioned
  (`<name>-<hash>`) and services roll when content changes.
* `provider: azure` uses a service principal instead of workload identity.
* Pods with more than one container cannot be one Swarm service: only the
  main container runs (`swarm.flux4swarm.io/container`, else the first).

## License

Apache License 2.0, see [LICENSE](LICENSE). Files under
`internal/swarm/tfdocker/` are derived from
[kreuzwerker/terraform-provider-docker](https://github.com/kreuzwerker/terraform-provider-docker)
and stay under the Mozilla Public License 2.0; see [NOTICE](NOTICE) and
[LICENSES/MPL-2.0.txt](LICENSES/MPL-2.0.txt).

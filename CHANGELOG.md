# Changelog

Everything a user would notice, release by release. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and the version
numbers follow [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

Corium is below 1.0, and semantic versioning reserves 0.y.z for initial
development: a minor release may change or remove configuration that an
earlier one accepted. When that happens it is listed under **Changed**, with
what to do about it. Which image tag to follow, and what each one promises,
is covered in [upgrades](docs/upgrades.md#choosing-what-to-track).

## [Unreleased]

### Fixed

- **A day-two apply on an HA controller no longer renders an empty VRRP
  password.** A controller whose `ha.authPassFrom` resolved its password at
  bootstrap, and which then received a `cctl apply` that re-rendered
  `k0s.yaml` — an add-on or a `k0s.patch` change — wrote `authPass: ""` into
  `spec.network.controlPlaneLoadBalancing` and restarted the controller on
  it, leaving one node disagreeing with its peers about the password they
  share. The apply now carries forward the password the running `k0s.yaml`
  already holds, which `ha` being immutable makes the right one by
  definition; the secret source is not re-resolved, since on day two it may
  no longer be reachable. An operator who already applied a change on such a
  node: its `/etc/k0s/k0s.yaml` carries the empty password, and the real one
  is what the cluster's other controllers hold — write it back into the file
  (mode `0600`) and restart `k0scontroller`, and from this version on the
  apply keeps it there.

### Added

- **The `corium:` configuration has a JSON Schema, generated from the code
  that parses it.** Editors running yaml-language-server (VS Code, Neovim,
  Helix, JetBrains) now complete and check a node's configuration while it is
  being written: an unknown key or a value no enum accepts is the same error
  in the editor as at validation, because both read the same lists. Two
  schemas are published on the documentation site — one for a cloud-config
  carrying a `corium:` key, one for the standalone shape — under a versioned
  path and as `latest`, and every file under `docs/examples/` carries the
  modeline pointing at them. The schema checks shape, not meaning:
  `corium-agent validate` remains the authority for everything cross-field,
  and the [reference](docs/reference.md) says which is which.

- **Air-gapped nodes run the system images of the Kubernetes version they
  actually run.** A node that pins a `kubernetes.version` through
  `kubernetes.mirror` now also pulls the k0s air-gap bundle of that exact
  version, from the sibling repository `<mirror>-airgap`
  (`ghcr.io/corium-os/k0s-airgap` by default), published and signed like the
  extension and verified by the same `policy.json`. The bundle lands in
  `/var/lib/k0s/images` before k0s starts, on every role that runs a kubelet,
  and the previous version's bundle is removed on a version change. A mirror
  must now carry both repositories. Helm add-ons are not in the bundle. See
  [ADR 13](docs/adr/0013-airgap-bundle.md) and
  [reference §3.20](docs/reference.md#320-kubernetes).

- **The parsers that read input Corium does not control are fuzzed.** Six
  native Go fuzz targets now hold the properties the agent has been resting
  on untested: a document that parses validates without panicking and
  survives the round trip through its recorded form; the same configuration
  renders byte-identical `k0s.yaml` every time, which the HA agreement
  depends on; the kernel command line tokeniser never invents a parameter
  and never extracts a value that was not written; a k0s version that parses
  keeps its identity; an arbitrary operator CA is answered, never tripped
  over; and the unauthenticated enrolment route always answers in the 2xx or
  4xx range, claims the node exactly when it says it did, and never lets the
  pairing code outlive a successful claim. The seed corpus is the
  repository's own material — every example under `docs/examples/` and
  `deploy/proxmox/`, and the k0s releases pinned in `build/k0s.lock` — so
  `mise run test` exercises the seeds on every run. A path-filtered workflow
  runs each target for thirty seconds on the pull requests that touch the
  packages they cover, and weekly on main, preserving any crasher it finds as
  the regression input for its fix.

### Fixed

- **A day-two apply no longer reports a change the operator never made.** Two
  writings of the same configuration could decode differently, so a node's
  recorded baseline and a freshly parsed copy of the identical document
  compared unequal and the apply re-rendered and restarted the controller over
  nothing. A whole number with leading zeros in a passthrough map (`k0s.patch`,
  `addons[].values` — `000000008:` rather than `8:`) decoded as a float while
  the recorded form decoded as an int, and a collection spelled empty
  (`addons:` with a null entry, `labels: {}`) decoded as present-but-empty
  while its recorded form read as absent. Both now decode to one tree; the
  rendered `k0s.yaml` is identical either way, so nothing a node runs
  changes. Found by the `FuzzParse` round trip on its first two runs, kept as
  regression inputs in `testdata/fuzz/FuzzParse/`.

- **A `corium.config` value that is not valid UTF-8 reaches the loader as it
  was written.** The tokeniser that reads the kernel command line walked the
  line by runes, and a rune walk rewrites every byte it cannot decode into the
  replacement character — so a bootloader path with one such byte was handed
  to the file loader with that byte replaced, and a node told to boot from
  `corium.config=/run/<byte>.yaml` went looking for a file nobody wrote. The
  tokeniser now walks bytes and takes its parameters as slices of the line
  itself, and the separators and quotes it acts on are all ASCII, so nothing
  else moves. Found by `FuzzSplitCmdline` on its first run, kept as a
  regression input in `testdata/fuzz/FuzzSplitCmdline/`.

## [0.6.0] - 2026-11-21

### Added

- **Rollouts no longer take a controller out while etcd is short a member.**
  `cctl upgrade` and `cctl k8s upgrade` check every etcd member before and
  after each controller, and stop with the member at fault named. A member on
  none of the controllers given also stops them, since it counts against the
  quorum. Controllers answer on the new `GET /v1/etcd`; one too old to has its
  member reported as unchecked.

- **A controller snapshots its datastore before changing its Kubernetes
  version.** Between the drain and the stop, `k0s backup` saves etcd or
  kine/SQLite to `backup.path` (default `/var/lib/corium/backups`), `0600`,
  under the same retention as scheduled backups. `cctl k8s upgrade` and
  `cctl apply` print the archive's path. A snapshot that fails cancels the
  change and uncordons the node. See
  [upgrades](docs/upgrades.md#a-controller-snapshots-its-datastore-first).

- **`cctl k8s upgrade` checks every node before moving the first.** A node
  that is unreachable, unhealthy, listed in the wrong stage, in another cluster
  or refusing the version now stops the rollout with nothing changed, instead
  of half-way through. `--dry-run` runs the check alone. Nodes answer it on the
  new `POST /v1/kubernetes/check`. It also warns about a worker the
  controllers report that the rollout was not given.
- **`cctl upgrade` checks every node before rebooting the first.** A node that
  is unreachable, unhealthy, in another cluster, listed twice or whose signing
  policy refuses the image now stops the rollout with nothing changed, instead
  of after the first nodes have rebooted. `--dry-run` runs the check alone.
  Nodes answer it on the new `POST /v1/upgrade/check`; an older node is
  reported and still checks the image when staged.

- **`cctl k8s upgrade --json` reports each node's outcome as JSON.** Address,
  stage, source and target version, result and error, on standard output for
  automation; progress moves to standard error.

- **`cctl k8s upgrade` resumes safely.** Nodes already on the target version
  are skipped, and the check refuses a rollout whose remaining nodes start from
  different minors, naming them.

- **`cctl config <node>` reads a node's configuration back.** The management
  API could write a `corium:` document and not return one: a node recorded what
  it applied, diffed the next `cctl apply` against that record, and offered no
  way to ask what the record said. An operator arriving at a fleet somebody else
  built could change a node's configuration without being able to read it.

  It prints the document to standard output and everything else to standard
  error, so `cctl config node-01 > node-01.yaml` and
  `diff <(cctl config node-01) node-01.yaml` both work. What it returns is
  `/var/lib/corium/applied.yaml` — what the node *acted on* — in preference to
  `/etc/corium/config.yaml`, which is only what somebody wrote; that is the same
  order `cctl apply` diffs against, and when the two disagree it warns that the
  edit in `/etc` is not running. A node with neither file, having bootstrapped
  from cloud-init or the kernel command line, says so rather than inventing one.

  It is `corium:admin`, for what a document may carry rather than for what
  reading it does: an inline `join.token`, a VRRP `authPass`, a WireGuard
  `privateKey`, or a `k0s.patch` holding anything at all.

### Changed

- **A controller refuses a Kubernetes minor that would strand a worker.** A
  worker left out of `cctl k8s upgrade` stays one minor behind, which k0s
  allows; at the next minor it would be two behind, which k0s does not. The
  controller now checks its kubelets before a minor change, refuses that one
  and names the worker. `POST /v1/kubernetes/check` returns the kubelets left
  one minor behind. See ADR 12.

- **The k0s floor is v1.36.6+k0s.0** (Kubernetes 1.36.6, etcd 3.6.16,
  containerd 2.3.6). A node that sets no `kubernetes.version` moves to it with
  the next image. v1.34.12+k0s.0, v1.34.13+k0s.0, v1.35.9+k0s.0,
  v1.35.10+k0s.0, v1.36.5+k0s.0 and v1.36.6+k0s.0 join the window; the releases
  already in it stay, so a configuration pinning one keeps working.

- **The ZFS variant is skipped, with the reason, while Fedora's kernel is
  newer than OpenZFS supports.** Fedora 44 moved to kernel 7.3 and no OpenZFS
  release declares support for it — 2.4.4, the newest, caps at
  `Linux-Maximum 7.2` — so every `corium-zfs` build failed in `configure` and
  the image workflow went red over something no change here could fix. The
  workflow now reads the base image's kernel and the pinned release's ceiling
  before building, and when the kernel is over it, publishes nothing and puts
  the numbers and the reason on the run; a build that fails past that point is
  a real regression again. Nothing is published for the variant until a release
  supports the kernel, so a node on `corium-zfs` stays on the last image
  published for it and receives no OS updates meanwhile, Fedora security fixes
  included. Raising `ARG ZFS_VERSION` in `deploy/zfs/Containerfile` to that
  release ends it, and the next run builds. The base image is unaffected.

### Fixed

- **A Kubernetes version change finishes even if `cctl` goes away.** A client
  that disconnected once the node had started draining — `^C`, a laptop going
  to sleep, `cctl k8s upgrade --timeout` — left the node cordoned, or with k0s
  stopped. The node now carries the change through on its own, and refuses a
  second one with a 409 while it runs.

- **A Kubernetes version change made through the API now takes effect.** Since
  0.4.0, `cctl k8s upgrade`, `cctl apply` with `kubernetes.version` and
  `POST /v1/kubernetes` reported the new version, but k0s restarted on the old
  one. The API merged the extension in its own mount namespace, which the k0s
  service does not see. The merge now goes through systemd, and the node checks
  the binary that actually started. If it is not the requested one, the change
  fails and a drained node stays cordoned.

  **If you changed a Kubernetes version this way on 0.4.0 or 0.5.0**, the node
  still runs the old version and loads the new one at its next reboot. Reboot
  those nodes one at a time, controllers first, and wait for each to be Ready
  before the next. `kubectl get nodes` shows the version each kubelet really
  runs, and `kubectl version` the API server's.

- **A new node can start on a Kubernetes version below the floor.** A node
  pinning, say, 1.34 on an image whose floor is 1.36 refused to bootstrap,
  treating it as a downgrade, so every minor below the floor was unreachable.
  The skew rules now apply only once k0s has state on the node.

## [0.5.0] - 2026-09-29

### Added

- **An install guide for a PC in front of you.**
  [Bare metal](docs/install/baremetal.md) covers a desktop, a tower or a
  mini-PC from two USB sticks: the unattended ISO on one, a NoCloud seed on the
  other. It says which firmware settings matter, why the boot order has to be
  disk first and USB second, and why booting once without the seed costs
  nothing — no bootstrap marker is written, so the node configures itself on
  the next boot. A section covers installing with no seed at all, which the
  API default below turns into a supported path rather than a dead end: the
  node prints a pairing code and waits to be enrolled. This path was previously
  two rows in a table pointing at the quick start.

### Changed

- **The management API is on by default.** A node with no `api:` block now runs
  `corium-apid` and can be claimed with the pairing code on its console, instead
  of running no daemon at all. This is what makes a machine installed from the
  installer ISO reachable: it used to come up with no account, no API and k0s
  stopped, and the only way back in was physical. `cctl enroll <address> --code
  <code> --config node.yaml` now turns it into a node. See
  [ADR 11](docs/adr/0011-api-on-by-default.md).

  Three limits keep this from being a bigger change than it reads as:

  - **Nothing new is held.** A document that names a role still builds it on
    first boot. Maintenance mode — `api.enabled: true` with no CA — is still the
    only thing that makes a node wait, and still has to be asked for by name.
  - **Enrolment closes when the node bootstraps.** A node running workloads
    cannot be claimed, whatever its configuration says. Taking one over still
    means `cctl reset`.
  - **The daemon only runs where it can do something.** A node that has
    bootstrapped and names no operator CA binds no port, because it would have
    nobody to authenticate.

  What actually changes for a node already in service is the window between boot
  and bootstrap — roughly a minute, on every boot including after an upgrade —
  during which the node listens and demands a pairing code. `api.enabled: false`
  keeps the old posture, and is now the only way to have no port at all.

- **`api.insecure` is still opt-in.** ADR 11 makes the port default, not the
  openness: a node with no `api:` block demands the pairing code. Writing
  `insecure: true` on its own is a validation error, as it was.
- **`awaitConfig`, and omitting `role`, now need an explicit `api:` block.**
  Both used to be accepted whenever the API was on, and the API being on no
  longer means anybody asked for anything. Without this a typo in `role:` would
  produce a node that waits for ever instead of a validation error.

- **Downloads is shorter and in the order you would do it.** Install `cctl`,
  fetch the artefact, check it, or build it yourself — with the reasoning for
  why nothing is attached to the GitHub release moved below the instructions
  instead of interleaved with them. Nothing about how artefacts are published
  changed.
- **`corium-agent validate` is documented as `mise exec -- go run`**, so the
  command works on a machine that has never installed Go — `mise.toml` pins the
  toolchain already.
- **The documentation's examples name 0.4.0.** Every version in a command, a
  filename or an image tag was still 0.3.6, and the version ladder still told
  you to track `0.3`.

## [0.4.0] - 2026-09-27

### Added

- **`cctl ui` shows your nodes in a browser.** A dashboard served from your own
  machine, on `127.0.0.1:7500`: one card per node with role, cluster, k0s
  version and whether its service is running, greenboot, uptime, and a mark
  when an image is staged and waiting for a reboot. A node that did not answer
  keeps its card and says why. Opening one gives the full `cctl status` report,
  the service list, and a journal window. It can restart a unit, cordon,
  uncordon and drain — the `corium:operator` half of the API — and nothing
  irreversible: no reboot, shutdown, reset, apply or upgrade, and it fetches no
  kubeconfig and no join token. Naming no node shows every node `~/.corium`
  already knows a fingerprint for. Nothing changes on a node because you opened
  a browser: it is your client certificate talking to the same mutual-TLS API
  `cctl` has always used, and no machine gains a port. The link it prints
  carries a token that lives as long as the process; see
  [the CLI guide](docs/cli.md#a-dashboard-in-the-browser).

- **A node can back its own control plane up, on a schedule.** A new `backup:`
  block in the `corium:` document turns `k0s backup` into a systemd timer:
  `enabled`, an `OnCalendar` `schedule` (default daily), a target `path`
  (default `/var/lib/corium/backups`) and a `keep` count (default 7). Each run
  writes one archive of the etcd or kine datastore, the PKI, `k0s.yaml`, the
  manifests and the Helm configuration, then deletes the oldest beyond `keep`
  -- and only archives Corium named itself, so a `k0s backup` you took by hand
  into the same directory is left alone. The archive is `0600` in a `0700`
  directory, because it holds the cluster CA's private key and every Secret in
  etcd. A `backup:` block on a `role: worker` node is rejected at validation
  rather than ignored: `k0s backup` needs a control plane, and a timer failing
  every night on a node you believe is backed up is the worse outcome.
  Restoring stays manual -- see
  [reference §3.18](docs/reference.md#318-backup) for the `k0s restore`
  command and what it needs.

- **`manifests[]` ships plain Kubernetes YAML with the node.** Declare a stack
  and the files in it, and `corium-agent` writes them to
  `/var/lib/k0s/manifests/<stack>/` before k0s starts, where k0s's
  [Manifest Deployer](https://docs.k0sproject.io/stable/manifests/) applies
  them and keeps them applied. This is for the objects that have no chart of
  their own — a MetalLB `IPAddressPool`, a cert-manager `ClusterIssuer`, a
  `StorageClass` — which previously meant a `write_files` entry, or publishing
  a chart to ship three lines of YAML. `addons[]` is still where anything with
  a chart belongs.

  The names and the content are checked offline by `corium-agent validate`,
  before a node boots: a stack or file name with a slash, `..` or a leading
  dot, a duplicate, empty content, or content that is not YAML is reported with
  every other problem in the document. A file name ending in `.yml` is refused
  too, because the deployer reads `.yaml` and no other extension — that one
  would otherwise be skipped in silence.

  Like every field but `addons` and `k0s.patch`, `manifests[]` cannot be
  changed on a node that has already bootstrapped: `cctl apply` refuses it and
  says so. Change a live stack with `kubectl`. See
  [`docs/examples/manifests.yaml`](docs/examples/manifests.yaml) and
  [the reference](docs/reference.md#319-manifests).

- **The Kubernetes version is now an axis of its own.** A node can pin a k0s
  version with `kubernetes.version`, independently of the OS image it booted:

  ```yaml
  corium:
    role: single
    kubernetes:
      version: v1.36.4+k0s.1
  ```

  This is what lets a Fedora security fix land without a Kubernetes minor bump,
  and a Kubernetes minor bump land without a Fedora rebase — previously the same
  act, in both directions. The version arrives as a signed system extension that
  overlays `/usr/bin/k0s`, pulled by `skopeo` and gated by the same
  `policy.json` that already guards an OS image; `kubernetes.mirror` points a
  site at a registry it can reach.

  An image supports three Kubernetes minors, listed in
  `/usr/lib/corium/k0s.window`, and the width comes from k0s's own skew rules.
  Reaching a version outside the window is still an OS upgrade. A change that
  breaks those rules — skipping a minor, or going back one — is refused with the
  rule named, before anything is stopped.

  Day two, `kubernetes.version` is re-applied by `cctl apply` alongside `addons`
  and `k0s.patch`. It is the one apply that takes a node out of service: it
  drains, stops k0s, swaps the extension, clears the staged binaries, starts k0s
  and uncordons. The download happens before any of that, so an unreachable
  registry costs nothing, and a drain a pod disruption budget refuses cancels the
  change rather than forcing it. There is no automatic rollback if k0s does not
  come back — the node stays cordoned and says why.

  Across a cluster, `cctl k8s upgrade --version <version> --controllers ...
  --workers ...` moves one node at a time and stops at the first that fails.
  Controllers go first because k0s requires it, and a worker may never be newer
  than the controllers it talks to. A stopped rollout leaves the cluster in a
  state k0s supports — controllers one minor ahead of workers — so there is no
  hurry to finish it.

  Nothing changes for a node that says nothing: it runs the version its image
  ships, needs no network to do it, and existing nodes are unaffected. Note that
  rolling a Kubernetes version *back* is not the free operation an OS rollback
  is, because k0s does not support downgrading a minor. The reasoning is in
  [ADR 10](docs/adr/0010-kubernetes-version-axis.md).

### Changed

- **`build/k0s.lock` changed shape, and `mise run k0s-lock` became
  `mise run k0s-window`.** The file used to pin one version as a few shell
  assignments; it now names a `K0S_FLOOR` — the version baked into
  `/usr/bin/k0s` — above a table of the versions extensions may be built for.
  This affects nobody running Corium: the lock is a build-time trust anchor and
  never ships in the image. It does affect anyone **deriving an image** who
  reads or rewrites that file, or who scripted the old task name, because the
  old format no longer parses as shell. See
  [upgrades](docs/upgrades.md#upgrading-kubernetes-specifically) for the new
  layout and what each half of it decides.

- **The disk and ISO builder is pinned, and comes from image-builder.**
  `bootc-image-builder` was archived upstream in June 2026 and folded into
  [image-builder](https://github.com/osbuild/image-builder), which keeps
  publishing the same entry point as `ghcr.io/osbuild/bootc-image-builder`.
  Builds now use that image, pinned to a release and a digest, instead of a
  `quay.io` tag that stopped moving the day the repository was archived and
  whose base has since left support. `mise run artefact-*`, the files it
  writes and the published artefacts are unchanged, and `BIB=` still overrides
  the builder.
- **The qcow2 and the raw disk are now built by `image-builder` itself**, with
  `image-builder build --bootc-ref`, from `ghcr.io/osbuild/image-builder`
  pinned to the same release and its own digest. That is the code path
  upstream develops, rather than the one it preserves; the compatibility entry
  point is now used for the installer ISO and nothing else. `mise run
  artefact-qcow2` and `mise run artefact-raw` still write
  `output/qcow2/disk.qcow2` and `output/image/disk.raw`, and the published
  qcow2 is the same artefact built the same way. Two things are worth knowing
  if you build your own: the image has to be in **root's** container store
  before the build, as before, and a warning during manifest generation now
  stops the build, where the old entry point carried on past some of them.
  `IMAGE_BUILDER=` overrides the disk builder the way `BIB=` overrides the ISO
  one. The rest of the plan — an installer ISO of our own, once upstream's
  `anaconda-iso` type is retired — is in
  [ADR 9](docs/adr/0009-image-builder.md).

### Fixed

- **`cctl apply` silently ignored a change to `zfs[]` on a running node.** The
  field was missing from the set the node refuses day-two, so a document that
  added, removed or altered a pool was reported as applied while nothing on the
  machine changed — the one outcome an operator cannot see, since neither a
  refusal nor an effect shows up. It is now refused by name, alongside `raid[]`
  and every other field that defines what the node is, and a test now fails the
  build if a field is ever added to the `corium:` block without being classified
  one way or the other.

- **The ZFS image stopped building whenever Fedora shipped a new kernel.** The
  variant compiles the OpenZFS module against the exact kernel the base image
  ships, and installs `kernel-devel` pinned to it. Fedora's `updates` repository
  keeps only the newest kernel, so the hour a new one went stable, that pinned
  `kernel-devel` vanished from it — while the base image still shipped the older
  kernel for days, until it was rebuilt upstream. Every ZFS build in between
  failed on a package that had existed the day before. It now falls back to
  Koji, which keeps every build and addresses it by exact version, so the module
  is still compiled against the kernel the image actually boots.

## [0.3.6] - 2026-09-22

### Fixed

- **`cctl upgrade` could never reboot a single-node cluster, and reported a
  misleading failure when it did not.** `apply` drains a control-plane node
  before rebooting, but draining the only node in a cluster has nowhere to move
  its pods, so eviction blocks on their disruption budgets and the drain can
  never finish — cancelling the upgrade and leaving the node staged but never
  rebooted. A `single` node (or any cluster of one) now skips the drain and
  reboots straight into the staged image, the same as a worker does. Separately,
  `cctl`'s post-reboot check accepted the first reply from the node without
  confirming it had actually rebooted: because the drain-and-reboot runs
  asynchronously, the node kept answering on its old image, and `cctl` read that
  as "came back on the wrong digest". It now waits for the node's uptime to drop
  below what it was before the reboot, and on a node that never reboots it times
  out saying so rather than blaming the image.

## [0.3.5] - 2026-09-22

### Added

- **`cctl apply` re-applies the `k0s` escape hatch day-two, instead of refusing
  it.** Changing `k0s.patch` on a node already in service — adding an OIDC
  `extraArgs` to the API server, say — used to return `409 Conflict` and send
  the operator to `cctl reset`, which on a single node meant destroying a
  cluster to change one flag. `k0s` now joins `addons` in the safe subset: the
  node regenerates `/etc/k0s/k0s.yaml` and cycles the control plane so k0s
  reconciles against it, at the cost of the same brief control-plane pause an
  add-on change already carries. The patch re-applies with the contract it has
  at bootstrap — Corium checks only that the result is valid YAML, and a patch
  that breaks the cluster is yours to own. Every field Corium models (`role`,
  `cluster`, `network`, and the rest) stays immutable in service and still
  needs a reset. See [ADR 8](docs/adr/0008-day-two-reconcile.md).

## [0.3.4] - 2026-09-21

### Fixed

- **A node seeded from a rescue system booted inert, and nothing said why.**
  `ds-identify` decides whether cloud-init runs, and it runs as a systemd
  generator — before any mount unit, so on an ostree system it cannot see the
  stateroot's `/var`. A seed written to `/var/lib/cloud/seed/nocloud`, which is
  how a dedicated server is configured from rescue mode, was therefore
  invisible at the moment the question was asked; ds-identify returned
  notfound, and the default policy turned that into "disable cloud-init for
  this boot". Neither `corium-bootstrap` nor `corium-apid` started either,
  because both are `WantedBy=cloud-init.target` and only cloud-init's generator
  enables that target. The result was a machine that booted healthy and did
  nothing: no account, since the image creates none, no API, and a console
  showing a login prompt and no way in. The image now ships
  `/etc/cloud/ds-identify.cfg` with `notfound=enabled`, so cloud-init starts
  and repeats the search with `/var` mounted. A node with no seed at all now
  searches every datasource before giving up, which costs it the
  metadata-service timeouts on a boot that had nothing to do regardless.

- **The rescue-mode install guide could not be followed as written.** Its
  SELinux labelling step pointed at `../seed` from inside `seed/nocloud`, which
  resolves to a directory that has never existed, so the loop failed on its
  first path and left the seed unlabelled — the exact failure the page opens by
  warning about. The step is now anchored on `/var/lib/cloud`, checks all four
  paths in one command, and says what to do when a parent directory is
  unlabelled too. The page also names the `attr` package that provides
  `setfattr`, which OVH's rescue does not ship and which its ramfs discards on
  every boot; shows how to fetch the qcow2 on a rescue system that has no
  `oras`; and warns that `efibootmgr -c` adds another boot entry every time it
  runs rather than reconciling one. Checked by running the whole route on a
  dedicated server.

- **Documentation pinned 0.3.0.** The quick start, downloads and install guides
  told you to pull artefacts three patch releases old. The configuration and
  `cctl` references also promised a *new since* marker that no field or command
  carried, because the markers name the version that introduced them instead.

## [0.3.3] - 2026-09-20

### Fixed

- **The ZFS variant's kernel module now loads at boot.** The `corium-zfs` image
  shipped `zfs.ko` under `/usr/lib/modules/<kver>/extra/zfs/` but with no
  matching entry in `modules.dep`, so on a node `modprobe zfs` failed with
  "Module zfs not found", the module never loaded, and pools never imported —
  the whole point of the variant, silently broken. The image now runs `depmod`
  explicitly after installing the kmod, and CI verifies the module *resolves*
  (`modprobe --show-depends`) rather than only checking the file exists.

## [0.3.2] - 2026-09-20

### Fixed

- **Nodes trust the signed `corium-zfs` variant out of the box.** 0.3.1 published
  and signed the variant, but the image shipped a signing policy that named only
  `ghcr.io/corium-os/corium`, so `cctl upgrade` onto `corium-zfs` was refused
  ("the node's signing policy does not require a signature for this image") and a
  hand `bootc switch` would have pulled it unverified. The shipped
  `policy.json` now requires the signature for `corium-zfs` too, and
  `registries.d` enables the sigstore-attachment lookup for it, without which the
  signature sits in the registry and is never consulted. A node already running
  ZFS gets this on its next upgrade; the same two lines can be added by hand
  meanwhile.

## [0.3.1] - 2026-09-20

### Added

- **ZFS pools on data disks, declared in the `corium:` block.** A `zfs[]` block
  builds pools from whole disks before k0s starts, on the same footing as
  `raid[]`: k0s is made to wait for their mounts, a pool is created only when it
  is not already there — an existing pool is imported and adopted rather than
  rebuilt, and its datasets reconciled rather than duplicated — and a disk that
  already holds data is refused rather than consumed. Checksummed, compressed,
  snapshot-capable local storage behind a persistent-volume provisioner or an
  image cache. See [ZFS on data disks](docs/zfs.md) and
  [ADR 7](docs/adr/0007-zfs-data-disks.md).

- **A signed ZFS image variant, `ghcr.io/corium-os/corium-zfs`.** OpenZFS is a
  kernel module Fedora does not ship, so it stays out of the base image; this
  variant bakes in the module built against the release's exact kernel and is
  published and signed on the same tag ladder as the base. A node that runs it
  adds a matching signing scope to its policy to enforce that signature. You can
  still build your own from [`deploy/zfs/`](deploy/zfs/). See
  [ZFS on data disks](docs/zfs.md).

## [0.3.0] - 2026-09-20

### Added

- **A configuration may leave `role` out, and that is how a node says it is
  waiting to be told what it is.** Two lines — `api.enabled: true` and nothing
  else — are now a valid document: the node runs its API, holds its bootstrap,
  and builds nothing until an operator sends a document with `cctl enroll
  --config` or `cctl apply`. It was previously a validation error, which failed
  both `corium-apid` and `corium-bootstrap` and left a machine with no API and
  no cluster. `api.awaitConfig` still works and is still the way to ask for the
  wait in a document that *does* name a role; it is no longer needed in one
  that does not. A document with no role is still refused when the API is off,
  because the answer could never arrive. See
  [ADR 4](docs/adr/0004-management-api.md).

- **`cctl apply` can change the safe part of a running node's configuration,
  without a reset.** A node that has already bootstrapped used to refuse every
  apply and send you to `cctl reset`; it now re-applies the add-on set in place —
  regenerating the k0s configuration and cycling the control plane to pick it up —
  and refuses the fields that define what the node is (its role, cluster, name,
  network, disks and the like), naming the offending field when it does.
  Removing an add-on is refused too, because k0s leaves a dropped chart's release
  running — take it off with `kubectl delete chart`. An apply that matches what
  the node is already running is a no-op. Implements the first cut of
  [ADR 8](docs/adr/0008-day-two-reconcile.md); the set of fields a running node
  will re-apply is expected to grow.

- **A controller can hand out a worker's configuration.** `cctl worker-config
  <controller>` asks a controller to mint a fresh worker join token and prints
  the `corium:` block a new worker needs to join — role, the inline token, and
  an optional `--name` and `--label` — ready to paste into a cloud-config. It
  saves minting a token by hand with `k0s token create` and pasting it: the token
  is generated on the controller over the management API (`corium:admin`, and only
  a controller can answer), embedded in the clear, and short-lived by default
  (`--expiry`, default `1h`). The block is a secret and goes to standard output
  alone, so `> worker.yaml` writes only YAML.

- **The console says what the node is, above the login prompt.** A getty used to
  show the Fedora banner and nothing else; it now shows the node's role, its
  cluster, whether k0s is running, greenboot's verdict, the booted image and any
  image staged for the next reboot. It is a drop-in in `/run/issue.d` that a
  timer keeps current and reprints with `agetty --reload` only when the state it
  shows actually changes, so a console left open tracks a node joining a cluster
  or an upgrade staging without redrawing itself into a wall of stale banners.
  On a node still waiting to be claimed it sits above the pairing code, not
  instead of it.

- **A host WireGuard overlay can be declared from the `corium:` block.** A new
  `wireguard:` list brings up encrypted interfaces at first boot, before k0s, so
  nodes across sites or providers can form one cluster over a private overlay.
  Mark an interface `nodeAddress: true` and k0s registers the overlay address
  rather than the physical NIC — the piece a cloud-init recipe cannot get right,
  because the address is chosen inside the agent, after cloud-init has run. The
  private key resolves through the same secret references as a join token
  (`privateKeyFrom`), is written `0600`, and is never logged; `wireguard-tools`
  now ships in the image, present but inert until an interface is declared. See
  [ADR 6](docs/adr/0006-host-wireguard-overlay.md).

### Changed

- **`cctl enroll` asks before claiming a node that would bootstrap
  immediately.** Claiming is what releases a held bootstrap, so a node whose
  own cloud-init names a `role` starts building that node the instant it is
  claimed — and undoing it is `cctl reset`. The node now refuses such a claim
  and names the role, node name and cluster it would build; `cctl` shows that
  and asks. Nothing is claimed while the question is open and the pairing code
  is not spent, so answering costs nothing. A node waiting to be told what it
  is — one whose document names no role — is claimed without a question,
  because claiming it builds nothing.

  **This breaks scripted enrolment of nodes whose configuration names a role:
  pass `--yes`.** Without a terminal the refusal is returned rather than asked,
  and the message names the flag.

### Fixed

- **The WireGuard guide described the feature as unbuilt.** It opened by saying
  Corium had no native field for a host interface and spent the page on a
  cloud-init workaround, in the same tree that added `wireguard:`, documented
  it in the reference and shipped an example using it. It now documents the
  field, and keeps the cloud-init route as the escape hatch it is.
- **Documentation pointed at 0.1.0.** The quick start and the install guides
  told you to pull artefacts two releases old, and the quick start and
  configuration reference both still said `cctl` had no published binary.
- **Two copy-and-paste failures.** The HA guide shipped a join token through a
  `$TOKEN` that nothing assigned, writing an empty file while the controllers
  waited in silence; Downloads printed the `mise use` command with an unbalanced
  quote, on the page that explains why the quotes matter.

## [0.2.0] - 2026-09-19

### Added

- **The API can grant SSH access to a node.** `cctl access ssh add`, `list` and
  `revoke` trust an SSH key for a user that already exists, so getting a shell
  on a node no longer means a reset or a trip back through cloud-init. Corium
  creates no account and keeps a key file of its own, separate from the user's
  own `~/.ssh`; the account, its password and its shell stay cloud-init's.
  Adding a key is `admin` and logged by fingerprint, listing is `readonly`, and
  a reset removes every key the API was trusting.

- **The pairing code is on the node's screen, above the login prompt.** It was
  written to `/dev/console`, which on a node booting with
  `console=tty0 console=ttyS0` reaches the last of those and no other — so it
  went to the serial port and the hypervisor's own console view never showed
  it. It is now also an issue drop-in in `/run/issue.d`, which every getty
  reprints each time it draws a prompt, so it survives whatever scrolls past
  and is there on the screen an operator is actually looking at. It is removed
  when the node is claimed, so a prompt never advertises a code that no longer
  works.

- **The documentation uses the CLI where it earns its place.** The quick start
  gains a fifth step for managing a node without SSH; the upgrade guide leads
  with `cctl upgrade` and keeps the manual sequence as what it does; the HA
  guide gains the two things that are genuinely easier with it, both about the
  virtual IP. The install walkthroughs keep their SSH narrative and gain a
  pointer — a guide whose job is to boot a node should not acquire a PKI step.
  Downloads says plainly that `cctl` has no published binary yet, which is a
  gap rather than a decision.

- **A management API, and `cctl` to drive it.** A node can now be read,
  restarted, upgraded, drained and reset without an SSH session — which on an
  immutable OS was always a poor fit, since the shell you land in is a shell
  over a system where almost nothing you type persists. `corium-apid` serves
  JSON over HTTP and mutual TLS on `7443`, and is **off unless asked for**: a
  node with no `api:` block runs no daemon and binds no port, exactly as before.

  Trust is anchored in an operator CA. A node is given its *certificate* and
  never its key, which is what makes `api.operatorCA` safe to write in clear in
  cloud-init — unlike a join token, a certificate leaks nothing. `cctl pki init`
  makes the CA and prints it ready to paste; `cctl pki issue --role admin`
  signs the certificate a node checks on every call. Three roles, carried in
  the certificate's organisation, and every route names the lowest one that may
  use it.

  See [ADR 4](docs/adr/0004-management-api.md) for the whole decision, and
  [docs/cli.md](docs/cli.md) for every command.

- **Maintenance mode, for nodes nothing should be told in advance.** Set
  `api.enabled: true` with no CA and the node validates its configuration, then
  **stops before bootstrapping k0s**, printing a single-use pairing code and
  its certificate fingerprint on the console. `cctl enroll` claims it and
  releases the bootstrap.

  A node waiting to be claimed is in no cluster, and the rule holds both ways:
  a node cannot return to maintenance mode while it is a member, so `cctl reset`
  takes it out of the cluster on the way. Enrolment is one-way and survives
  reboots — otherwise power-cycling a machine would be enough to take it.

  It is not zero touch: three nodes means three consoles. `api.operatorCA`
  gives you unattended provisioning with nothing secret in the metadata, since
  the certificate is not a secret. `api.insecure` drops the pairing code for a
  bench or a controlled provisioning network, and the node then records that
  its ownership was established without anybody proving anything — which
  `cctl status` reports from then on, and which rotating the CA does not clear.

- **Four things you can do to a node.**

  *State* — `cctl status`: role, cluster, the booted and staged image with
  their digests, kernel, k0s version and service, greenboot's verdict, uptime.
  A field the node could not determine is left out rather than shown as a dash:
  this is read just before something irreversible.

  *Services and journals* — `cctl services`, `cctl logs` per unit or across all
  of them, with `--since`, `--follow` and `--unit kernel`. Units come from a
  fixed list; an API that hands a unit name to `systemctl` can start anything
  on the machine. Restarting is a shorter list still — `corium-bootstrap` is
  readable and deliberately not restartable.

  *Upgrades* — `cctl upgrade <nodes...> --image`, one node at a time, stopping
  at the first that does not come back **on the digest it was sent to**. A node
  refuses an image its own signing policy would accept unsigned, which is what
  stops a typo rebasing a Kubernetes node onto a desktop. `cctl rollback` marks
  the previous image as next to boot and does not reboot.

  *Lifecycle* — `cctl cordon`, `drain`, `reboot`, `shutdown`, `reset`. Cordon
  and drain work on controllers only: a node acts on itself, and evicting a pod
  needs credentials only a controller holds. `cctl reset` requires the node's
  own name, leaves the cluster, erases the bootstrap, *then* forgets its owner,
  then reboots — in that order, because the other way round could leave a
  cluster member nobody owns.

- **`cctl kubeconfig <node>`** hands over the administrator credentials k0s
  minted, pointed at the cluster's virtual IP where there is one — a kubeconfig
  aimed at one particular controller stops working the first time that
  controller does. `--server` overrides it. Standard output by default, and
  deliberately not `~/.kube/config`.

- **`cctl ca rotate`, and a way back when the key is gone.** Rotation hands a
  set of nodes to a different operator CA; the node refuses a CA the caller
  cannot show a signed certificate for, because rotating to one you cannot
  issue under leaves a machine that will only ever accept somebody else.
  `corium-agent api set-ca --file`, run as root on the node, is the console
  path when the key is lost — the node keeps its cluster membership, which is
  what makes it a recovery rather than a reset.

- **A guide for installing Cilium**, [docs/cilium.md](docs/cilium.md). Corium
  already supported it — `network.cni: custom` plus an `addons:` entry — but
  nothing said how the two fit together, or that the chart installs from the
  controller and therefore works before the cluster has a pod network. The
  guide covers the single-node case, the kube-proxy-free variant and what it
  costs, what a worker may and may not declare, and the failure modes. The
  example it is built on, `examples/custom-cni.yaml`, moves to Cilium 1.20.2
  and drops a `cni.binPath` override that only restated the chart's defaults.

- **A page for `cctl`**, [docs/cli.md](docs/cli.md): the three things it needs
  to work, every command grouped by what an operator is trying to do, the
  roles, the files it keeps in `~/.corium`, what it deliberately will not do,
  and a table for reading a refusal by status code.

- **`cctl apply` gives a node the configuration it will bootstrap with**, and
  `api.awaitConfig` makes it wait for one. A whole fleet can now be provisioned
  from a single identical cloud-config that carries no secrets and says nothing
  machine-specific — three lines turning the API on and asking the node to wait
  — with the role, cluster and join token arriving afterwards over the API.
  `cctl enroll --config` does both in one step, and that ordering matters:
  claiming a node is what releases its bootstrap, so a document sent a moment
  later would be racing a machine that has already started becoming something.

  It works **only before a node has bootstrapped**. A machine already running
  Kubernetes answers `409` and points at `cctl reset`, whoever asks and
  whatever role they hold: rewriting the role or cluster of a node in service
  would leave its configuration and its behaviour saying two different things.
  [ADR 4](docs/adr/0004-management-api.md) is amended with the reasoning, since
  it previously ruled this out altogether.

- **A recipe for an appliance image**, [deploy/appliance](deploy/appliance/).
  Three lines of Containerfile bake a `corium:` document into
  `/usr/share/corium/config.yaml`, so a machine installed from the resulting
  ISO boots into the management API and waits to be claimed and told what it
  is — no cloud-init, no console visit, no pairing code. `mise run
  appliance-image` builds it.

  It is a recipe and not a published artefact on purpose: the configuration it
  ships accepts an unauthenticated claim, so whoever reaches the node first
  owns it for life. Its README says so first and says what to use instead —
  baking in `api.operatorCA`, which is zero touch too and has no
  unauthenticated port. It also documents the trap: the source chain stops at
  the first source that yields a *document*, not the first that contains a
  `corium:` block, so cloud-init carrying nothing but an SSH key is enough to
  mask a baked-in configuration. The ISO is the artefact this works for.

- **`cctl` is published with each release**, for linux and macOS on amd64 and
  arm64, and installable with
  `mise use -g 'github:Corium-OS/Corium[exe=cctl]@0.2.0'`.
  Until now it was built from a checkout and the documentation said plainly
  that this was a gap rather than a decision; it is closed.

  The archives are attached to the release rather than pushed to the registry
  the ISO and the qcow2 live in, because the reasoning that keeps those out
  points the other way for a three-megabyte binary fetched by a person setting
  up a workstation: the installers people already use read release assets. A
  single signed `SHA256SUMS` covers every archive, under the same key as the OS
  image. There is no Windows build, because nobody has run `cctl` there once.

  Pin the version if you want a stable one: mise resolves an unpinned
  `github:Corium-OS/Corium` to the newest tag, release candidates included.

### Changed

- **Building from source uses [mise](https://mise.jdx.dev) instead of make.**
  `make image` is now `mise run image`, and variable overrides move into the
  environment: `REGISTRY=ghcr.io/you IMAGE_TAG=v0.1.0 mise run push`.
  `mise install` fetches the whole toolchain at the versions the project
  expects, which `make` never did — `make fmt` simply failed if you had no
  goimports. `mise tasks` lists what you can run. Nothing about the published
  images or artefacts changes, and you still need a Linux host with podman to
  build a disk.

- **`mise run k0s-lock vX.Y.Z+k0s.N` repins the Kubernetes version.**
  `build/k0s.lock` has always documented a command to refresh it; that command
  now exists.

- **The VM console is quieter at boot.** `quiet loglevel=3`, shipped as a bootc
  kernel argument under `/usr/lib/bootc/kargs.d` and so reapplied on every
  upgrade, drops routine kernel chatter — device probes, netfilter, the bridge
  module — while warnings, errors, and the enrolment code still print. The code
  is written straight to `/dev/console` by `corium-apid`, not through the kernel
  log, so lowering the printk level cannot hide it. cloud-init's output is left
  on the console on purpose, so a first boot that goes wrong still says so.

### Fixed

- **The pairing code and the attempt limit are now per boot, as documented.**
  Both lived in the daemon's memory, so restarting `corium-apid` — which
  systemd does after a crash — minted a second code while the first was still
  printed on the screen above it, leaving an operator with two codes and no way
  to tell which one worked. Typing the wrong one costs an attempt, and there
  are five. The count reset too, so the limit that makes a forty-bit code
  sufficient promised five guesses per boot and delivered five per process.
  Both now live in `/run`, which survives a restart, is emptied by the reboot,
  and never reaches a disk.

- **A node bootstrapped before 0.2.0 reported itself as never bootstrapped.**
  The role and cluster are read from `/var/lib/corium/node.json`, which only
  0.2.0 writes — so a node upgraded from 0.1.0 said it ran no Kubernetes,
  refused to hand over a kubeconfig, and would have been **skipped by
  `cctl upgrade`**, whose health gate asks exactly that. That is every machine
  in service on the day this ships. Such a node is now recognised by the
  bootstrap marker it has always written, with its role derived from the k0s
  unit that was installed — the same signal the greenboot check uses.

- **A bad `ha.authPassFrom` now says `ha.authPassFrom`.** Every problem with a
  secret source was reported as `join.tokenFrom` whichever key it was reached
  through, which sent you to a line that was not the one at fault.

## [0.1.0] - 2026-09-17

The first release. Corium boots a machine straight into a Kubernetes node: the
operating system is a container image, k0s lives in the read-only `/usr`, and
the node is described in cloud-init.

### Added

- **A declarative `corium:` block over cloud-init.** A single-node cluster is
  two lines of YAML, and every other field has a default. Roles are `single`,
  `controller`, `controller+worker` and `worker`.
- **Four places a node can read its configuration from**, tried most specific
  first: `/etc/corium/config.yaml`, cloud-init (NoCloud, ConfigDrive, EC2,
  Azure, GCE, OpenStack, Hetzner, VMware), `corium.config=` on the kernel
  command line, and `/usr/share/corium/config.yaml` baked into a derived
  image. A source that fails for any reason other than being absent stops the
  search, so an unreachable config URL cannot fall through to a default and
  join the wrong cluster.
- **Networking**: pod and service CIDRs, and a choice of kube-router (the
  default), Calico, or no CNI at all when you install your own.
- **Storage** picked from the role — SQLite for a single node, etcd for
  anything that can grow a second controller — and overridable either way.
- **A highly available control plane.** `ha.enabled` brings up keepalived with
  a virtual IP, a virtual router ID, unicast peers, and a VRRP password that
  can be read from a file instead of written into the configuration.
- **Joining without a pre-shared secret.** `join.tokenFrom` reads the token
  from a file or an HTTPS endpoint, and `waitFor` lets a node boot before the
  token exists and wait for it to appear. Three controllers can be started
  together rather than one after another.
- **Helm charts at bootstrap** through `addons[]`, rendered into k0s's own
  extensions — no Helm binary on the node and no in-cluster operator.
- **Upgrades that replace the whole OS, Kubernetes included.** `bootc upgrade`
  stages a new image, a reboot applies it, and `bootc rollback` undoes it
  without downloading anything. Unattended behaviour is opt-in: `download`
  stages an image and never reboots, `apply` drains the node, reboots into the
  image, and uncordons once k0s is answering. A drain that a pod disruption
  budget refuses cancels the upgrade instead of forcing it.
- **A node that boots a broken image goes back to the one before it**, after
  four failed boots, gated on a health check that k0s is actually serving.
- **A ladder of image tags per release**, so a node chooses how much movement
  it accepts. Prereleases publish only their exact tag, so a release candidate
  never reaches a node following a stable one.
- **Images signed twice, and enforced on the node.** Keyless signing records
  the workflow run in a public transparency log, which is what a human checks.
  A key signature is what a node can require, because a container policy can
  name a public key with no identity matching involved. Enforcement is scoped
  to this repository, so pulls from anywhere else are unaffected.
- **Software RAID on a node's spare disks** — levels 0, 1, 5, 6 and 10, hot
  spares, ext4, xfs or a raw device, mounted by UUID and assembled before k0s
  starts. A disk that already holds data stops the bootstrap rather than being
  overwritten; destroying it is an explicit opt-in.
- **Installable artefacts** from `bootc-image-builder`: `qcow2` for Proxmox,
  KVM and libvirt, `raw` for bare metal and cloud imports, and an
  `anaconda-iso` that installs unattended.
- **The installer ISO and a qcow2 disk image are published with every
  release**, so installing a node no longer requires a Linux host, `sudo`, and
  a privileged container. The qcow2 is what the Proxmox scripts in
  `deploy/proxmox/` take as `DISK_IMAGE`, which until now had to be built
  before they could be used at all. It is too
  large to attach to a GitHub release, so it ships as a signed OCI artifact in
  the same registry: `oras pull`, or `curl` against the registry API for
  anyone without it, and a CDN link for anyone who would rather click than run
  either. Every route gives the same bytes, and the hash to check them against
  is the one cosign signed rather than a checksum file alongside.
- **Proxmox scripts** that create a single node from a qcow2, a node that
  installs itself from the ISO, and a three-controller HA cluster, with a
  [walkthrough](docs/install/proxmox.md) written from a real run.
- **An escape hatch at every level**: raw `write_files` and `runcmd`, and a
  verbatim k0s configuration patch that Corium neither validates nor alters.

### Known issues

- **Nothing here has run on bare metal.** Every claim in this release was
  verified on Proxmox virtual machines. The ISO path is the one bare metal
  would take and it installs unattended, but no physical machine has booted
  it.
- **A node whose root filesystem is on RAID reports `degraded`.**
  `bootc-generic-growpart.service` fails permanently on an md root and there
  is nothing to grow, so the failure is cosmetic — but it is permanent. Root
  on RAID is an install-time layout outside the `corium:` surface; see
  [software RAID](docs/raid.md).
- **Air-gapped installs are untested.** k0s supports them and an image bundle
  can be baked in with a `COPY`, but there is no `corium:` field for it and
  nobody has run one.
- **Disk artefacts are verifiable, not reproducible.** The image is signed and
  addressed by digest, so you can check what you build from. The builder that
  turns it into a disk image is pinned to a floating tag, so two runs against
  the same digest may not produce identical bytes.

[Unreleased]: https://github.com/Corium-OS/Corium/compare/v0.6.0...HEAD
[0.6.0]: https://github.com/Corium-OS/Corium/compare/v0.5.0...v0.6.0
[0.5.0]: https://github.com/Corium-OS/Corium/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/Corium-OS/Corium/compare/v0.3.6...v0.4.0
[0.3.6]: https://github.com/Corium-OS/Corium/compare/v0.3.5...v0.3.6
[0.3.5]: https://github.com/Corium-OS/Corium/compare/v0.3.4...v0.3.5
[0.3.4]: https://github.com/Corium-OS/Corium/compare/v0.3.3...v0.3.4
[0.3.3]: https://github.com/Corium-OS/Corium/compare/v0.3.2...v0.3.3
[0.3.2]: https://github.com/Corium-OS/Corium/compare/v0.3.1...v0.3.2
[0.3.1]: https://github.com/Corium-OS/Corium/compare/v0.3.0...v0.3.1
[0.3.0]: https://github.com/Corium-OS/Corium/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/Corium-OS/Corium/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/Corium-OS/Corium/releases/tag/v0.1.0

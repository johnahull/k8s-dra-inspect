# dra-inspect

`dra-inspect` is a read-only command-line tool for inspecting and diagnosing
Kubernetes Dynamic Resource Allocation (DRA) environments.

The project is intended for cluster administrators, driver developers, and CI
systems that need to answer questions such as:

- What did the DRA drivers publish in their `ResourceSlice` objects?
- Which `DeviceClass` objects and claims are available or allocated?
- Are allocated devices aligned on the requested NUMA or PCIe topology?
- Are optional host integrations such as VFIO and CDI configured correctly?

The tool does not replace DRA drivers, the scheduler, or admission webhooks. It
does not create or mutate Kubernetes resources.

## Status

The v1 command surface is implemented (inspect, check, report, snapshot,
completion). Live verification ran at the API-server level only (a real kube-apiserver 1.34.11 and
etcd, no kubelet; `hack/live-apiserver.sh`); a full kind cluster with a real DRA driver
and a Job run by the Job controller is **not yet run**. Exactly what was and was not
exercised: [docs/harness-test-plan.md](docs/harness-test-plan.md). Coming from the lab
`dra-verify.sh`? See [docs/migration-from-dra-verify.md](docs/migration-from-dra-verify.md).

## Demonstration

See the [live diagnosis demo](demos/live-diagnosis/) for a recording of
`dra-inspect` inspecting a live DRA cluster and validating an allocated
workload.

## Commands

`dra-inspect inspect imex` shows published IMEX channel and daemon devices,
published IDs, optional clique IDs, sharing flags, and claim references. It
supports text, `-o table`, `-o json`, and `--from SNAPSHOT`. Counts describe DRA
devices, not physical channel capacity or runtime readiness. Shared channel
devices without published IDs show an unknown ID. When claim access is denied,
inventory stays visible and allocation counts are unknown (`--strict` exits 3).

Driver-specific DRA interpretation lives in `internal/driverext`: add a pure
`IMEXDecoder` and register it under the exact `ResourceSlice.spec.driver` in
the private registry. The first supported driver is `compute-domain.nvidia.com`.
Decoders receive only standard DRA device objects; core inspectors own generation
selection, node scope, and allocation accounting. New capabilities should get
their own typed decoder when a concrete inspector needs them. Extensions do not
collect host data or vendor CRDs or parse opaque claim parameters/status data.

`check capacity` reports allocated whole devices alongside consumable-capacity
allocations. Whole-device rows carry `allocationType: whole-device` and empty
`capacities`; published memory is not fabricated as consumed memory. Empty
consumption on a shareable device with published capacities warns and sets
`accountingComplete: false`. Existing numeric `remaining` values always remain
published minus recorded consumption; when accounting is incomplete they do not
establish actual available capacity. Results cover collected allocations; with
`-n`, masked outside-namespace allocations still contribute to accounting.
Unallocated synthetic devices are omitted. Administrative
empty-consumption references do not imply ownership. Duplicate whole-device
ownership is not validated.

```text
dra-inspect inspect slices | topology [--compact] | drivers [--attributes]
dra-inspect inspect attributes [--topology] [--include-capacity]
dra-inspect inspect deviceclasses [--selector LABEL_SELECTOR]
dra-inspect inspect claims
dra-inspect inspect imex
dra-inspect inspect partitions
dra-inspect inspect map | devices | pools | nodes

dra-inspect check alignment [POD|CLAIM]
dra-inspect check counters | capacity | topology | why [CLAIM|pod/POD]
dra-inspect check cpupinning POD [--host-root PATH] [--node-name NAME]
dra-inspect check vfio [--host-root PATH] [--node-name NAME]
dra-inspect check partition POD|CLAIM [--host-root PATH] [--node-name NAME]
dra-inspect check kubevirt [VMI]

dra-inspect report cluster
dra-inspect report support [--host-root PATH] [--node-name NAME]
dra-inspect snapshot capture [--file FILE] [--force] [--no-redact] [--with-adapters] [--with-events] [--with-node-plugins]
dra-inspect completion bash|zsh|fish
dra-inspect version
```

Global flags: `-n/--namespace`, `-o/--output text|table|json`, `--from FILE`,
`--kubeconfig`, `--context`, `--timeout`, `--strict`, `--no-color`.

`inspect attributes` shows every raw device attribute by default. Use
`--topology` for the NUMA, PCIe, and device-identity attribute subset; add
`--include-capacity` to either mode to show consumable device capacity.

`--timeout` (default 30s; 0 means no deadline; negative values are a usage error) is one overall deadline for collecting from the
cluster, all resource kinds together, so a hung API server costs about that
long in total. Kinds not collected by then are reported as unavailable
(`timed out after <timeout>`). It applies to `inspect`, `check`, `snapshot
capture` and `report` alike.

- Three output modes (`-o`):
  - `text` (default) is the readable layout: sectioned, one idea per line, long
    names and device lists never truncated. A device list that does not fit
    wraps at the terminal width (100 columns when piped); every line starts with
    what it is about, so `grep` still finds it.
    `inspect slices`, `topology`, `drivers` and `attributes` are organised by
    node (`Node: <name>`, then driver, then device). In `inspect topology`,
    devices with a published PCIe root appear under that root; devices without
    one appear directly under their NUMA group. Named nodes come first in
    plain string order (`node-10` before `node-2`, no natural sorting); devices
    not bound to one node follow under `Node: (no node)`, `Node: (all nodes)`
    or `Node: (selector)`, in all four views alike. The claim-centred
    checks (`alignment`, `kubevirt`, `cpupinning`,
    `vfio`, `partition`) and `report` are not grouped by node.
  - `table` prints flat rows, for scripts and wide terminals. Long cells are
    truncated with `…` to fit the terminal width.
  - `json` prints a versioned envelope (`schemaVersion`, `results[]` with
    `check`, `status`, `subject`, `details`). It never changes with the text
    layout.
- Every result is `pass`, `warn`, `fail`, `unavailable` or `error`. Exit codes:
  0 pass or warn, 1 fail, 2 error, 3 unavailable (only with `--strict`).
  Missing permissions or data are `unavailable`, never a guess.
- `check cpupinning`, `check vfio`, `check partition` and the host adapter read
  files of the node they run on (`--host-root`, default `/`); elsewhere they
  are `unavailable`.
  `check kubevirt` and the KubeVirt adapter work from the VMIs in the snapshot.
- `report support` is `report cluster` plus `check vfio`, `check kubevirt` and
  one `adapter.<name>` result per optional adapter (host, kubevirt).

### Visualize GPU partitions and claims

`dra-inspect inspect partitions` groups published AMD and NVIDIA GPU resources
by node scope, driver/pool and GPU, with allocated profiles or instances,
claims and consuming Pods. Default text output includes logical occupancy
diagrams; `-o table` summarizes GPU groups and `-o json` preserves structured
inventory, capacity dimensions and coverage. Slot labels identify allocations,
not physical hardware partition IDs. Diagrams are bounded; large capacities
use numeric summaries.

Each `GPU` block groups one published GPU identity within its node scope,
driver and pool. Profile entries beneath it are offered configurations of that
GPU, not additional GPUs. Child connectors attach claims, Pods and taints to
their owning entry. A taint applies only to that device/profile, not subsequent
siblings or everything printed below it:

```text
├─ gpu-1-cpx-nps4: amd-synthetic CPX/NPS4 [offered] [✗ tainted]
│  └─ ✗ taint: gpu.amd.com/memory-partition-conflict=nps1:NoExecute
└─ gpu-1-dpx-nps1: amd-synthetic DPX/NPS1 [allocated]
   └─ 1 → claim team-a/gpu-claim
      └─ Pod team-a/gpu-pod
```

In `[1][2][·][·]`, numbers refer to allocation legend entries and `·` denotes
free logical capacity. They are not hardware partition IDs.

On terminals, allocated slots and badges are blue; confirmed free accounting
is green. Blocking taints use a red `✗`, warnings and unknown data use yellow,
and offered alternatives use dim text. Device headers show allocation/offer
and taint badges separately: an allocated device can also be tainted. Taints
with effect `None` use a dim dot; unrecognized effects use a yellow question
mark. Tainted dynamic MIG offers remain visible even when unallocated.

The same palette highlights existing device/pool states, claim allocation
states, and check verdicts. `Free` is the existing device classification;
it does not evaluate alternative-profile compatibility or counter fit.
`[offered]` means advertised, with no availability promise. Taints may be
tolerated and apply only to their owning entry. Identifiers and numeric
utilization values remain neutral. Labels and symbols remain with
`--no-color`, `NO_COLOR`, or piped output; JSON contains no display styling.


```bash
dra-inspect inspect partitions
dra-inspect inspect partitions -n team-a -o json
dra-inspect inspect partitions --from cluster.json
```

For AMD AutoPartition, the selected allocated profile's published `partitions`
capacity and recorded consumption determine occupied and free logical slots.
Alternative offered profiles are mutually exclusive and are never added
together. An unallocated GPU with multiple offers has no selected active
profile. Legacy AMD partitions and preconfigured NVIDIA MIG devices appear as
individual published instances; whole-device allocations occupy their resource
without invented consumable quantities.

Dynamic NVIDIA MIG shows allocated profiles and remaining shared-counter
resources, not a count of unused advertised candidate devices. Mixed profiles
do not form equal slots. Consumable shares within a MIG instance remain distinct
from physical instance counts. Profile-fit prediction is not performed.

Free means unallocated according to the captured DRA records, not guaranteed
schedulability or unused hardware. Missing consumption, invalid/incomplete pools
or incomplete allocation coverage make remaining capacity unknown. Taints are
annotations, not a toleration/scheduling decision. Administrative references do
not consume ordinary capacity. With `-n`, masked outside-namespace allocations
still consume resources without exposing their claim, request or Pod names.

This is a Kubernetes API allocation view: modes are published or allocated,
never hardware-verified. It neither collects nor uses host evidence, including
when replaying a snapshot that contains it. Use `check partition` separately
for supported hardware verification. No new permissions, vendor CRDs, NVML or
external utilities are required.

### Verify active GPU partition modes

`check partition POD|CLAIM` compares an allocated AMD GPU profile with the
node's observed modes. AutoPartition ResourceSlices advertise offered virtual
profiles: `computePartition: dpx` and `memoryPartition: nps2` alone do not prove
the GPU currently runs DPX/NPS2. The check resolves the allocation's
driver/pool/device to its published PCI BDF, then compares the expected profile
with `current_compute_partition` and `current_memory_partition` sysfs values.
It needs no `amd-smi`, vendor CRD, or `pods/exec` permission.

```bash
# Run on the GPU node; use its Kubernetes node name.
dra-inspect check partition demo/gpu-claim --node-name worker-a
dra-inspect check partition gpu-pod -n demo --node-name worker-a -o json
# A mounted node filesystem works with --host-root /host.
dra-inspect snapshot capture --with-adapters --node-name worker-a -f gpu.json
dra-inspect check partition demo/gpu-claim --from gpu.json
```

A target is a name or `namespace/name`. A name matching both a Pod and a claim
in one namespace checks their union; results identify each claim, request and
allocated device, and the selected consuming Pods. A bare name matching across
namespaces is ambiguous: qualify it or use `-n`. Unresolved template claims and
unallocated claims are reported as unavailable. This targeted check does not
require outside-namespace allocation accounting.

The resolved node must satisfy both the device's placement and any allocation
node selector. Missing node data or conflicting placement is unavailable.

Compute mode is checked on the allocated BDF. Memory observations are also
stored **per GPU**; the current AMD rule compares memory mode across every
member of that GPU's actual XGMI hive, including unallocated peers. It does not
assume every GPU on a node shares a hive or verify node-wide reload convergence.
Missing hive information never implies a singleton. Incomplete or contradictory
mirrored membership prevents full hive verification. Missing, unreadable,
unknown, off-node or unsupported evidence is unavailable; a proven mismatch
still fails if another comparison is unavailable. Administrative-access
allocations are unavailable because they do not require the advertised profile
to be applied. Non-hive GPUs and NVIDIA MIG readback are not supported yet.

Text and table output include the allocated profile, BDF, observed modes and
status; unavailable messages retain known values. JSON includes independent
`compute`, `memory` and `hive` comparisons, expected attribute provenance,
per-peer memory readings and coverage. An overall pass requires both local
comparisons and complete hive verification. The check follows the normal exit
codes, including exit 3 for unavailable results with `--strict`.

A mismatch describes observations at collection time, not a driver failure:
allocation may precede hardware preparation, and sequential API/sysfs readings
are not atomic. Re-run after preparation when diagnosing a transition.
Snapshots captured with `--with-adapters` preserve the evidence; `--from` never
reads the replay host. Older bundles without partition evidence are unavailable
for this check. Optional evidence fields preserve the existing host version and
do not prevent older binaries from replaying their existing host checks.

```bash
dra-inspect inspect topology --compact
dra-inspect inspect deviceclasses --selector tier=gold
dra-inspect check alignment my-pod -n team-a
dra-inspect report cluster -o json

# Capture once, analyze anywhere. Snapshots are redacted by default (opaque
# driver parameters, cloud-init data, managedFields, most Node and VMI fields)
# inspect deviceclasses shows CEL selector text and safe config driver names;
# opaque driver parameters remain hidden. CEL selector text is kept for replay:
# review a snapshot before sharing it.
# --from needs no cluster.
dra-inspect snapshot capture --file snap.json
dra-inspect check alignment --from snap.json

# On a node: also store host and KubeVirt adapter evidence for support.
dra-inspect snapshot capture --with-adapters --file bundle.json
dra-inspect report support --from bundle.json

source <(dra-inspect completion bash)
```

Snapshots keep DeviceClass and ResourceClaim CEL selector text, `reservedFor`
pod names, Node labels and VMI names, namespaces, UIDs and node names; see
[SECURITY.md](SECURITY.md) for exactly what is removed and kept.

### Sample text output

Real output of `dra-inspect inspect slices --from testdata/snapshots/xe9785l.json`
(first lines; a device shows its NUMA nodes, hardware and, after the arrow, who
uses it):

<!-- sample: inspect slices -->
```text
$ dra-inspect inspect slices --from testdata/snapshots/xe9785l.json
═══ ResourceSlice Hardware Summary ═══

Node: node-a.example.com
  dra.cpu (8 devices, 3 in use, 5 free)
    NUMA 0,1,2,3  cpudevnuma000
    NUMA 0,1,2,3  cpudevnuma001  →default/pod-1
    NUMA 0,1,2,3  cpudevnuma002  →default/pod-1
    NUMA 0,1,2,3  cpudevnuma003  →default/pod-1
    NUMA 4,5,6,7  cpudevnuma004
    NUMA 4,5,6,7  cpudevnuma005
    NUMA 4,5,6,7  cpudevnuma006
    NUMA 4,5,6,7  cpudevnuma007
```

The PCIe topology as a tree (`inspect topology`, first lines; NUMA sets and
PCIe roots sort numerically):

<!-- sample: inspect topology -->
```text
$ dra-inspect inspect topology --from testdata/snapshots/xe9785l.json
═══ DRA Topology ═══

Node: node-a.example.com
├─ NUMA 0,1,2,3
│  ├─ pcieRoot pci0000:00
│  │  └─ gpu  gpu-vfio-5 (0000:0c:02.0)
│  ├─ pcieRoot pci0000:32
│  │  └─ gpu  gpu-vfio-4 (0000:3d:02.0)
│  ├─ pcieRoot pci0000:a0
│  │  └─ gpu  gpu-vfio-6 (0000:a8:02.0)
│  ├─ pcieRoot pci0000:d0
│  │  ├─ gpu  gpu-vfio-7 (0000:dc:02.0)
│  │  ├─ nic  0000-d5-00-2 (0000:d5:00.2)
│  │  ├─ nic  0000-d5-00-3 (0000:d5:00.3)
```

A report lists only what needs attention; a sentence that names many devices
puts them on indented lines below it:

<!-- sample: report cluster -->
```text
$ dra-inspect report cluster --from testdata/snapshots/xe9785l.json
═══ Cluster Report ═══

Summary: 9 checks: 8 ok, 1 warning, 0 failures, 0 unavailable, 0 errors

check.alignment
  ! default/vm-final-all: devices span NUMA nodes (no common NUMA node)

Details: run the individual check or inspect commands, or use -o json.
```

The same checks print flat rows with `-o table`, and JSON with `-o json`.
These samples are checked against the real output by a test.

`inspect map` maps pods to claims, `inspect devices` shows allocation and
taint state, `inspect pools` summarizes the newest pool generations, and
`inspect nodes` compares node plugin pods with published devices. `check why`
explains one claim or a pod's claims; `check why --no-redact` includes full
Event and PodScheduled messages when the source has them. It cannot restore
messages already removed from a redacted snapshot file. These commands use the same pure analysis
code as kubectl-dra, adapted to dra-inspect snapshots. Namespace-filtered
device and capacity checks include allocations from other namespaces while
masking their claim names; clusterwide pod evidence for `inspect nodes` is
collected only for that command or with `snapshot capture --with-node-plugins`.
`check why` collects Events only for that command. Event messages are omitted
unless `--no-redact` is supplied; `snapshot capture --with-events` follows the
same snapshot redaction rule.

Every command judges a pool's newest generation the same way: it is
incomplete when fewer slices than declared are visible, and invalid when its
slices disagree on `resourceSliceCount`, more slices than declared are
visible, or two slices publish the same device name. `inspect claims`,
`inspect map`, `inspect slices`, `check why`, `check alignment` and
`check cpupinning` map pods to claims by the scheduler's rules: a generated
claim must be owned by the pod, and a `reservedFor` entry must match a
collected pod's UID.
`inspect claims` marks an entry that matches no collected pod as a stale
reservation and warns.

The parent groups `inspect`, `check`, `report` and `snapshot` without a
subcommand print help and exit 0.

A sample redacted bundle and its report (in the default text form) are in
[docs/examples/](docs/examples/support-bundle.json)
([report](docs/examples/support-report.txt)); both are regenerated and checked
by a test.

## Install

Release binaries need no local Go toolchain; building from source needs
Go >= 1.26.11 (older toolchains auto-download it unless `GOTOOLCHAIN=local`).

Once a release is published (publishing is a manual maintainer step for now),
download the archive for your platform from the GitHub releases page, verify it
against `checksums.txt`, and put `dra-inspect` on your `PATH`. Or run the OCI
image (distroless, non-root, no shell):

```bash
docker run --rm --user "$(id -u):$(id -g)" --read-only \
  -e KUBECONFIG=/kube/config -v "$HOME/.kube/config:/kube/config:ro" \
  -v "$PWD:/out" \
  ghcr.io/johnahull/k8s-dra-inspect:<version> \
  snapshot capture --file /out/snapshot.json
```

Run as your own UID, not the image's default 65532: a kubeconfig is usually
mode 0600, so only its owner can read the mounted file. With rootless Podman
also add `--userns=keep-id`, or the container UID does not map to the file
owner. The kubeconfig is mounted read-only; snapshots go to the mounted
current directory, so the container filesystem can stay read-only.

## Run as a Kubernetes Job

The Helm chart in `deploy/helm/dra-inspect` installs read-only RBAC (`get` and
`list` only, see [docs/rbac.md](docs/rbac.md); the chart's RBAC, Pod Security `restricted` admission and the
in-cluster auth path were checked against a real API server, but no Job was run by a
kubelet, see [docs/harness-test-plan.md](docs/harness-test-plan.md)) and, optionally, a one-shot Job.
The chart is not published to a registry yet; install from the repository path.

```bash
# RBAC + ServiceAccount only (default): run the CLI yourself with this identity.
helm install dra-inspect deploy/helm/dra-inspect -n dra-inspect --create-namespace

# Cluster profile plus a one-shot report Job. job.strict=true makes the Job
# fail (exit 3) when any result is unavailable, for example on total API
# failure; without it such a Job still exits 0.
helm install dra-inspect deploy/helm/dra-inspect -n dra-inspect --create-namespace \
  --set job.enabled=true --set job.strict=true

# Namespace profile: Role+RoleBinding in one namespace (default: the release
# namespace). The Job then runs with -n <namespace>; slices, DeviceClasses and
# nodes are reported unavailable. A Job covers one namespace, so install one
# release per namespace; without the Job, rbac.namespaces={a,b} is accepted.
# Do not set job.strict here: slices, DeviceClasses and nodes are forbidden by
# design in this profile, so --strict would always fail the Job.
helm install dra-inspect deploy/helm/dra-inspect -n team-a \
  --set rbac.profile=namespace --set job.enabled=true

kubectl -n dra-inspect wait --for=condition=complete job/dra-inspect --timeout=120s
kubectl -n dra-inspect logs job/dra-inspect | sed -n '/^{$/,/^}$/p' > report.json
helm uninstall dra-inspect -n dra-inspect
```

The Job name is `<release>-dra-inspect` (just the release name when it already
contains `dra-inspect`). The report is JSON on the pod log. The Job is deleted
`job.ttlSecondsAfterFinished` (default 3600) seconds after it finishes; use
`helm uninstall` to remove the RBAC. After `helm upgrade` with changed Job
settings, delete the finished Job first, because Job specs are immutable.

`kubectl logs` merges stderr into stdout, so a klog line can come before or
after the JSON. The report is indented JSON whose first and last lines are `{`
and `}`; the `sed` range above extracts it (a per-line `jq -R fromjson?` does
not work on indented output). The exit code is the Job result: 0 pass or warn,
1 fail, 2 error, and 3 unavailable only with `job.strict=true`. A non-zero exit
shows as a failed Job; read the reason with
`kubectl -n dra-inspect get job/dra-inspect -o jsonpath='{.status.conditions}'`
and the exit code in the pod's `containerStatuses` (`kubectl get pod`).

The Job pod meets Pod Security `restricted`: non-root execution (the image
defaults to UID 65532, while admission may assign another UID), RuntimeDefault
seccomp, no privilege escalation, all capabilities dropped, read-only root
filesystem, no host mounts or host namespaces. Only that pod mounts a service
account token. The host adapter and host checks (`check cpupinning`,
`check vfio`, `check partition`, `report support`) are not part of the Job; run them explicitly
on the node with the workstation binary or the container image. Set
`rbac.kubevirt=true` to also allow reading VirtualMachineInstances.

### OpenShift

No OpenShift-specific controller or SCC is required. The chart's default Job
leaves `runAsUser` and `runAsGroup` unset so the project's restricted SCC can
assign its UID range; do not grant `anyuid` or `privileged` just to run this
read-only report. `job.runAsUser` remains available when a cluster explicitly
requires a fixed non-root UID.

Before installing, confirm that the cluster serves the DRA API used by this
release:

```bash
oc get --raw /apis/resource.k8s.io/v1 >/dev/null
```

Install with Helm as usual. If the GHCR package is private in your
environment, create a pull secret and pass it to the chart:

```bash
oc new-project dra-inspect
oc create secret generic ghcr-pull \
  --from-file=.dockerconfigjson="$HOME/.docker/config.json" \
  --type=kubernetes.io/dockerconfigjson
helm install dra-inspect deploy/helm/dra-inspect -n dra-inspect \
  --set imagePullSecrets[0].name=ghcr-pull \
  --set rbac.kubevirt=true --set job.enabled=true
oc wait --for=condition=complete job/dra-inspect --timeout=120s
oc logs job/dra-inspect
```

The default cluster profile needs permission to create the read-only
ClusterRole and ClusterRoleBinding and to list cluster-scoped DRA objects. Use
`--set rbac.profile=namespace` when only namespaced claims and pods are
permitted; slices, DeviceClasses, and nodes will then be reported unavailable.

## Development

Requirements:

- Go 1.26.11 or newer

Publishing a GitHub release triggers the Krew update workflow. It renders
[`deploy/krew/dra.template.yaml`](deploy/krew/dra.template.yaml) using the
published archives and opens an update PR in
[krew-index](https://github.com/kubernetes-sigs/krew-index). The first Krew
submission must be accepted before automatic updates can run. Krew users
receive a new version after its index update merges.

Run the checks with:

```bash
go test -race ./...
go vet ./...
hack/check-fixtures.sh   # no real identifiers in testdata/ or docs/examples/
```

Legacy parity facts (`testdata/parity/`) come from the manual tool
`hack/capture-legacy-facts.sh`; it is not run in CI.

## License

Apache License 2.0. See [LICENSE](LICENSE).

### Current capacity policy diagnostics

`dra-inspect check capacity` compares recorded consumption with the current
ResourceSlice policy and matching claim request when available. Omitted
capacities use the current default, or full capacity without a default;
explicit requests follow valid-values and range-step rounding. Conflicts warn
and identify the claim, device, capacity, current slice and available timestamps.
Default text groups repeated policy warnings per device; table output summarizes
them. Use `-o json` for full claim-level policy and timestamp details.
Historical policy is unknown: an allocation preceding the current slice may
reflect policy drift rather than an invalid original allocation.

Only recorded dimensions are compared. Masked allocations lack request specs,
so only independent policy constraints can be checked. Fractional-range gate
ambiguity is handled conservatively; unsafe comparisons are reported as
unavailable comparisons. Policy warnings leave totals and recorded remainders
unchanged, and do not prove schedulability. Published-total and aggregate
violations still fail. Empty non-shareable allocations remain normal.

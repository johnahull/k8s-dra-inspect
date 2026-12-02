# RBAC

dra-inspect is read-only: every rule below grants only `get` and `list`. No
profile grants a mutating verb or `pods/exec`.

`inspect partitions` uses the existing ResourceSlice, ResourceClaim, Pod and
device-taint data. It requires complete allocation coverage to report free
capacity; with `-n`, masked cluster-wide allocation summaries still contribute
to occupancy. Missing cluster-wide visibility makes availability unknown, not
free. Pod names are unavailable when Pods cannot be collected. No host access,
vendor CRDs or additional RBAC rules are needed.

`check partition` uses these existing get/list permissions for ResourceClaims,
ResourceSlices and Pods (to resolve a Pod target). Nodes are needed when a
device uses a node selector rather than a named node, or the allocation has a
node selector to validate against the resolved node. It reads observed AMD
modes and hive membership from the local node filesystem through the host
adapter, not the Kubernetes API. No extra RBAC is needed. With the namespace
profile's ResourceSlice access unavailable, it cannot verify an allocated
profile and reports unavailable. The command does not depend on masked
outside-namespace allocations or list vendor CRDs.

The Helm chart in `deploy/helm/dra-inspect` renders exactly the rules in the
YAML blocks below (the KubeVirt rule only with `rbac.kubevirt=true`), and CI
(`hack/check-chart.sh`) fails if they drift.

## Resources

| API group | Resource | Verbs | Cluster profile | Namespace profile |
|---|---|---|---|---|
| `resource.k8s.io` | resourceslices | get, list | yes | no (`forbidden` in snapshot; analyzers report `unavailable`) |
| `resource.k8s.io` | deviceclasses | get, list | yes | no (`forbidden` in snapshot; analyzers report `unavailable`) |
| `resource.k8s.io` | resourceclaims | get, list | yes | yes |
| `resource.k8s.io` | devicetaintrules | get, list | yes | no (`inspect devices` and `check why` report `unavailable`) |
| core | pods | get, list | yes | yes |
| core | events | get, list | yes | yes (only when requested) |
| core | nodes | get, list | yes | no (`forbidden` in snapshot; analyzers report `unavailable`) |
| `kubevirt.io` | virtualmachineinstances | get, list | optional | optional |

In the namespace profile, slices, DeviceClasses, and nodes are recorded in the
snapshot with collection state `forbidden`, and every analyzer that needs them
reports `unavailable`. dra-inspect never reports cluster-wide coverage from a
namespaced grant: checks that need ResourceSlices say so instead of guessing.

## Cluster profile

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: dra-inspect
rules:
- apiGroups: ["resource.k8s.io"]
  resources: ["resourceslices", "deviceclasses", "resourceclaims", "devicetaintrules"]
  verbs: ["get", "list"]
- apiGroups: [""]
  resources: ["pods", "nodes", "events"]
  verbs: ["get", "list"]
- apiGroups: ["kubevirt.io"]   # optional
  resources: ["virtualmachineinstances"]
  verbs: ["get", "list"]
```

## Namespace profile

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: dra-inspect
  namespace: <namespace>
rules:
- apiGroups: ["resource.k8s.io"]
  resources: ["resourceclaims"]
  verbs: ["get", "list"]
- apiGroups: [""]
  resources: ["pods", "events"]
  verbs: ["get", "list"]
- apiGroups: ["kubevirt.io"]   # optional
  resources: ["virtualmachineinstances"]
  verbs: ["get", "list"]
```

Run with `-n <namespace>` so claims and pods are listed in that namespace only.

## Version skew

The client libraries are client-go v0.37. They read the `resource.k8s.io/v1`
API, so the target cluster must serve it (Kubernetes 1.34 or newer). Fields a
server does not know about, such as newer attribute list types or consumable
capacity, simply come back empty when reading. Writing is stricter: objects that
use list-valued attributes can only exist on servers that support them (a 1.34
apiserver rejects them), so the synthetic fixtures with such attributes are used
by the parity and golden tests, not loaded into a 1.34 cluster.

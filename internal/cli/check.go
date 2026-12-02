package cli

import (
	"context"
	"fmt"
	"slices"

	"github.com/spf13/cobra"

	"github.com/johnahull/k8s-dra-inspect/internal/check"
	"github.com/johnahull/k8s-dra-inspect/internal/inspect"
	"github.com/johnahull/k8s-dra-inspect/internal/model"
	"github.com/johnahull/k8s-dra-inspect/internal/render"
	"github.com/johnahull/k8s-dra-inspect/internal/view"
)

// checkSpec lays out any check result: subject, status, then the reason for
// a non-pass result or a short summary otherwise.
var checkSpec = inspect.Spec{
	Columns: []render.Column{
		{Header: "SUBJECT", Min: 12, Truncate: render.TruncateMiddle},
		{Header: "STATUS", Min: 6, Tone: render.StatusTone},
		{Header: "DETAIL", Min: 10, Truncate: render.TruncateTail},
	},
	Row: func(r model.Result) []string { return []string{r.Subject, string(r.Status), detail(r)} },
}

func detail(r model.Result) string {
	if r.Check == check.NameCapacity && len(r.Findings) > 0 {
		onlyPolicy := true
		for _, f := range r.Findings {
			if f.Kind != model.KindCapacityPolicy {
				onlyPolicy = false
			}
		}
		if onlyPolicy {
			return fmt.Sprintf("%s; %d current-policy comparisons need attention (-o json for details)", r.Details["summary"], len(r.Findings))
		}
	}
	for _, k := range []string{"reason", "summary"} {
		if s, ok := r.Details[k].(string); ok && s != "" {
			return s
		}
	}
	return "-"
}

const alignmentHelp = `Check allocated devices against claim constraints and NUMA/PCIe placement.

Only matchAttribute constraints are evaluated. distinctAttribute constraints
and derived attributes (alpha, declared on a request) are not evaluated; they
are reported as unavailable.

A claim's status is the worst of its findings, in this order:
error > fail > unavailable > warn > pass.`

const capacityHelp = `Report allocated whole devices and check recorded consumable capacity.

Only allocated devices are listed. Whole-device allocations have no invented
consumable quantities. Missing consumption on a shareable device with capacities
warns; numeric remaining values then describe recorded consumption only.
Results cover collected allocations, not proof of global exclusivity. With -n,
masked outside-namespace allocations still contribute to accounting.
Empty administrative-access allocations are excluded. Duplicate whole-device
owners are not validated.

Recorded dimensions are compared with current defaults, validValues and
validRange (including step), and matching claim requests when captured.
Policy-only conflicts warn: historical policy and the scheduler's fractional
range feature gate are unknown. Slice creation time is chronology, not proof
of policy history. Published-total and aggregate over-capacity checks still fail.`

const kubevirtHelp = `Map each VMI host device to its ResourceClaim allocation. VMI is a name or
ns/name; -n scopes it. Fails when the claim or its allocation result is
missing or a device is on another node than the VMI; warns when devices span
NUMA nodes without guestMappingPassthrough, or when guestMappingPassthrough is
set without dedicatedCpuPlacement. Claims generated from
resourceClaimTemplateName are resolved through activePods and the virt-launcher
Pod's resourceClaimStatuses; they stay unavailable when that Pod status is not
available. Works from the VMIs already in the
snapshot and calls no extra API. Only host-device, claim, NUMA and CPU fields
of a VMI are read; cloud-init data, credentials and interfaces never are.`

func addCheckCommands(parent *cobra.Command, opts *Options, d Deps) {
	add := func(use, short, long string, text textView, args cobra.PositionalArgs, build func(args []string) check.Check) *cobra.Command {
		c := &cobra.Command{
			Use: use, Short: short, Long: long, Args: args,
			RunE: func(cmd *cobra.Command, args []string) error {
				c := build(args)
				return runResults(cmd, opts, d,
					func(ctx context.Context, snap model.Snapshot) (model.Snapshot, []model.Result) {
						return snap, c(ctx, snap)
					},
					func(rs []model.Result) error { return renderTable(cmd, opts, d, checkSpec, rs) }, text)
			},
		}
		parent.AddCommand(c)
		return c
	}
	add("alignment [POD|CLAIM]", "Check allocated devices against claim constraints and NUMA/PCIe placement", alignmentHelp, view.Alignment, cobra.MaximumNArgs(1),
		func(args []string) check.Check {
			target := ""
			if len(args) == 1 {
				target = args[0]
			}
			return check.Alignment(target, opts.Namespace)
		})
	add("counters", "Check shared-counter capacity against allocated claims", "", view.Counters, cobra.NoArgs, func([]string) check.Check { return check.Counters() })
	add("capacity", "Report allocated whole devices and check recorded consumable capacity", capacityHelp, view.Capacity, cobra.NoArgs, func([]string) check.Check { return check.Capacity() })
	add("topology", "Validate published NUMA and PCIe-root attributes", "", view.CheckTopology, cobra.NoArgs, func([]string) check.Check { return check.Topology() })
	var noRedactEvents bool
	why := add("why [CLAIM|pod/POD]", "Explain why a ResourceClaim is pending or a pod is stuck", "", view.Why, cobra.ExactArgs(1), func(args []string) check.Check {
		opts.CollectEvents = true
		target := args[0]
		return func(ctx context.Context, snap model.Snapshot) []model.Result {
			if !noRedactEvents {
				snap.Events = slices.Clone(snap.Events)
				for i := range snap.Events {
					snap.Events[i].Message = ""
				}
				snap.Pods = slices.Clone(snap.Pods)
				for i := range snap.Pods {
					snap.Pods[i].Conditions = slices.Clone(snap.Pods[i].Conditions)
					for j := range snap.Pods[i].Conditions {
						snap.Pods[i].Conditions[j].Message = ""
					}
				}
			}
			return check.Why(ctx, snap, target)
		}
	})
	why.Flags().BoolVar(&noRedactEvents, "no-redact", false, "include full Event and PodScheduled messages when the source has them (cannot restore messages removed from a redacted snapshot)")
	add("kubevirt [VMI]", "Check KubeVirt VMI host devices against their DRA claims (derived from the snapshot's VMIs)", kubevirtHelp, view.KubeVirt, cobra.MaximumNArgs(1),
		func(args []string) check.Check {
			target := ""
			if len(args) == 1 {
				target = args[0]
			}
			return check.KubeVirt(target, opts.Namespace)
		})
	addHostChecks(parent, opts, d)
}

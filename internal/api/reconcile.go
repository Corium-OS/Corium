package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/Corium-OS/Corium/internal/config"
	"github.com/Corium-OS/Corium/internal/k0s"
)

// refusedApplyError reports a day-two apply the node will not carry out: a
// change to a field only a reset may change, or the removal of an add-on k0s
// would not actually uninstall. It names the offending pieces so the operator
// sees which part of their document is the problem, not just that there was one.
type refusedApplyError struct {
	fields        []string // immutable fields that changed
	removedAddons []string // charts dropped, which k0s leaves running
}

func (e *refusedApplyError) Error() string {
	switch {
	case len(e.fields) > 0 && len(e.removedAddons) > 0:
		return fmt.Sprintf(
			"cannot apply to a node in service: these fields need a reset to change (%s), "+
				"and removing an add-on (%s) is not reconciled because k0s leaves the release "+
				"running; use cctl reset, and delete a chart with "+
				"`kubectl delete chart <name> -n kube-system`",
			strings.Join(e.fields, ", "), strings.Join(e.removedAddons, ", "))
	case len(e.removedAddons) > 0:
		return fmt.Sprintf(
			"removing an add-on is not reconciled on a node in service, because k0s leaves "+
				"the release running when a chart is dropped from its configuration (%s); "+
				"delete it with `kubectl delete chart <name> -n kube-system`, and it stays out "+
				"at the next bootstrap",
			strings.Join(e.removedAddons, ", "))
	default:
		return fmt.Sprintf(
			"these fields cannot change on a node that has already bootstrapped: %s; "+
				"use cctl reset to return it to maintenance mode and re-bootstrap",
			strings.Join(e.fields, ", "))
	}
}

// errNoBaseline reports a bootstrapped node with no recorded configuration to
// diff a proposal against -- one that predates day-two apply, or whose state
// was cleared. Reconciling blind would risk mistaking an unapplied edit in
// /etc for the running configuration, so the node refuses and asks for a reset
// rather than guessing.
var errNoBaseline = errors.New(
	"this node has no recorded configuration to reconcile against; " +
		"use cctl reset to return it to maintenance mode and re-bootstrap")

// reconcileResult is what a successful day-two apply reports back.
type reconcileResult struct {
	// changed names the safe fields that were re-applied, e.g. "addons".
	changed []string

	// restarted is the unit bounced to pick the change up, if any.
	restarted string

	// kubernetes is the k0s version now running, when the apply changed it.
	kubernetes string

	// backup is the snapshot taken before that change, if any.
	backup string
}

// reconcile re-applies the safe subset of a document to a node that has already
// bootstrapped, and refuses anything outside it.
//
// It is what turns `cctl apply` on a running node from a flat refusal into the
// gated re-application ADR 8 describes: the add-on set and the k0s escape hatch
// are handed back to k0s to reconcile, and every field that defines what the
// node is refuses to move.
func (s *Server) reconcile(ctx context.Context, next *config.Config, document []byte) (reconcileResult, error) {
	baseline, err := s.baselineConfig()
	if err != nil {
		return reconcileResult{}, err
	}

	plan := config.PlanReconcile(baseline, next)

	if !plan.Reconcilable() {
		return reconcileResult{}, &refusedApplyError{
			fields:        plan.Immutable,
			removedAddons: plan.RemovedAddons,
		}
	}

	// A document that matches what the node is already running is a no-op, not
	// an action: nothing is written and nothing is restarted, so a second
	// identical apply cannot bounce the control plane.
	if plan.Empty() {
		return reconcileResult{}, nil
	}

	var result reconcileResult

	// Both the add-on set and the k0s escape hatch render into k0s.yaml, so a
	// change to either is re-applied the same way: regenerate the file and let
	// k0s reconcile against it. Named separately so the response says which one
	// moved.
	renderNeeded := false

	if plan.Addons {
		result.changed = append(result.changed, "addons")
		renderNeeded = true
	}

	if plan.K0s {
		result.changed = append(result.changed, "k0s")
		renderNeeded = true
	}

	// Written before the version swap, not after. The swap stops and starts
	// k0s, so a k0s.yaml already in place is read by the version that comes up
	// -- one restart instead of two, and no window in which the new binary is
	// running against the old configuration.
	//
	// The rendered k0s.yaml is a control-plane concern: on a worker the charts
	// and the cluster configuration are owned by the controllers, so rewriting
	// this node's copy changes nothing it runs. Only a controller re-renders and
	// restarts.
	if renderNeeded && next.Role.IsController() {
		// The VRRP password the rendered file must carry never appears in the
		// document: it arrives as ha.authPassFrom, and bootstrap resolves it
		// into the first render. Re-resolving it here would depend on a
		// source that may be gone once provisioning is over, and would be the
		// wrong question besides -- ha is immutable under ADR 8, so the
		// password the running configuration holds is the one the node agreed
		// with its peers. Carry it forward from the file the node runs,
		// rather than rendering an empty one and restarting the controller on
		// it (#104).
		if next.HA.Enabled && next.HA.AuthPass == "" {
			authPass, err := k0s.LoadAuthPass(s.k0sConfigPath)
			if err != nil {
				return reconcileResult{}, fmt.Errorf(
					"reading the VRRP password the node runs with: %w", err)
			}

			// No healthy bootstrap leaves an HA controller with no password in
			// its rendered configuration. Refusing to guess beats wiping what
			// the peers still agree on, and an empty re-render is exactly
			// that.
			if authPass == "" {
				return reconcileResult{}, fmt.Errorf(
					"the k0s configuration at %s carries no VRRP password while ha is enabled; "+
						"refusing to re-render an empty one, which would break the agreement the "+
						"controllers hold the virtual IP by -- restore the password in that file "+
						"and apply again", s.k0sConfigPath)
			}

			next.HA.AuthPass = authPass
		}

		rendered, err := k0s.Render(next)
		if err != nil {
			return reconcileResult{}, fmt.Errorf("rendering k0s configuration: %w", err)
		}

		// Reusing writeConfigDocument for its atomic 0600 write: a k0s.yaml is
		// not a login banner, and a half-written one is worse than none.
		if err := writeConfigDocument(s.k0sConfigPath, rendered); err != nil {
			return reconcileResult{}, err
		}

		// k0s reads its configuration at startup and reconciles to match, so a
		// restart is how a changed add-on set or k0s patch is picked up. On a
		// single node this is a brief control-plane pause; the kubelet and its
		// pods keep running. See ADR 8.
		//
		// Skipped when the version is changing, because that sequence stops and
		// starts the same service a few lines below: restarting here as well
		// would take the control plane down twice for one apply.
		if !plan.Kubernetes {
			service := k0s.ServiceName(next.Role)
			if _, err := s.systemd.Restart(ctx, service); err != nil {
				return reconcileResult{}, fmt.Errorf("restarting %s: %w", service, err)
			}

			result.restarted = service
		}
	}

	// Last of the three, and the only one that takes the node out of service.
	// It applies to every role: a worker has a k0s binary underneath it too,
	// even though it renders no k0s.yaml of its own.
	if plan.Kubernetes {
		swap, err := s.swapKubernetesVersion(ctx, next)
		if err != nil {
			return reconcileResult{}, err
		}

		result.changed = append(result.changed, "kubernetes")
		result.kubernetes = swap.running
		result.backup = swap.backup
		result.restarted = k0s.ServiceName(next.Role)
	}

	// Persisted last, once the change is live: the document the node acted on
	// becomes both the file in /etc and the baseline the next apply diffs
	// against, so the two never drift from what is actually running.
	if err := writeConfigDocument(s.configPath, document); err != nil {
		return reconcileResult{}, err
	}

	if err := writeConfigDocument(s.appliedPath, document); err != nil {
		return reconcileResult{}, err
	}

	slog.Warn("configuration reconciled",
		"changed", result.changed,
		"restarted", result.restarted,
		"kubernetes", result.kubernetes)

	return result, nil
}

// baselineConfig is the configuration a day-two apply is measured against: what
// the node recorded applying, falling back to the document in /etc for a node
// that bootstrapped before the baseline was recorded. A node with neither has
// nothing safe to reason from, and says so.
func (s *Server) baselineConfig() (*config.Config, error) {
	for _, path := range []string{s.appliedPath, s.configPath} {
		data, err := os.ReadFile(path) //nolint:gosec // G304: server-owned paths, not caller input
		if err != nil {
			continue
		}

		cfg, err := config.Parse(data)
		if err != nil {
			return nil, fmt.Errorf("reading the recorded configuration at %s: %w", path, err)
		}

		return cfg, nil
	}

	return nil, errNoBaseline
}

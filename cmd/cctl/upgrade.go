// The upgrade, k8s upgrade and rollback commands: moving nodes between
// OS images and Kubernetes versions.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"

	"github.com/Corium-OS/Corium/internal/cctl"
)

func upgradeCommand(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("cctl upgrade", flag.ExitOnError)

	var (
		dir    = flags.String("dir", "", "operator directory (default ~/.corium)")
		image  = flags.String("image", "", "the image to move to; required")
		settle = flags.Duration("settle", cctl.DefaultSettle,
			"how long to wait for a node to come back")
		dryRun = flags.Bool("dry-run", false,
			"check every node accepts the image, and change nothing")
	)

	rest, err := parseFlags(flags, args)
	if err != nil {
		return err
	}

	if len(rest) == 0 {
		return errors.New("usage: cctl upgrade <address>... --image <image> [--dry-run]")
	}

	if *image == "" {
		return errors.New("--image is required")
	}

	store, err := openStore(*dir)
	if err != nil {
		return err
	}

	addresses := make([]string, 0, len(rest))
	for _, argument := range rest {
		addresses = append(addresses, withDefaultPort(argument))
	}

	// One at a time, stopping at the first node that does not come back. A
	// rollout that carries on past a broken machine turns one outage into a
	// cluster-wide one.
	rollout := &cctl.Rollout{
		Image:   *image,
		Nodes:   addresses,
		Settle:  *settle,
		Out:     os.Stdout,
		DryRun:  *dryRun,
		Connect: func(address string) (*cctl.Client, error) { return connectWith(store, address, "") },
	}

	return rollout.Run(ctx)
}

// kubernetesCommand moves a cluster to another k0s version.
//
// Controllers and workers are named separately rather than worked out from the
// nodes themselves, and that is deliberate. k0s requires controllers to go
// first and forbids a worker being newer than its controllers, so the order is
// load-bearing -- and asking each node its role before starting would mean the
// rollout discovers a mistake in the address list half way through, with a
// cluster part-upgraded. Naming them is the operator stating the shape of the
// cluster up front, where it can be read back before anything moves.
func kubernetesCommand(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("cctl k8s upgrade", flag.ExitOnError)

	var (
		dir         = flags.String("dir", "", "operator directory (default ~/.corium)")
		version     = flags.String("version", "", "the k0s version to move to; required")
		mirror      = flags.String("mirror", "", "override where the extension is pulled from")
		controllers = flags.String("controllers", "",
			"comma-separated controller addresses, upgraded first")
		workers = flags.String("workers", "",
			"comma-separated worker addresses, upgraded after the controllers")
		timeout = flags.Duration("timeout", cctl.DefaultKubernetesTimeout,
			"how long one node is allowed to take")
		dryRun = flags.Bool("dry-run", false,
			"check every node accepts the version, and change nothing")
		asJSON = flags.Bool("json", false,
			"print a per-node report as JSON; progress goes to standard error")
	)

	rest, err := parseFlags(flags, args)
	if err != nil {
		return err
	}

	if len(rest) == 0 || rest[0] != "upgrade" {
		return errors.New(
			"usage: cctl k8s upgrade --version <version> " +
				"--controllers <address>[,...] [--workers <address>[,...]] [--dry-run] [--json]")
	}

	if *version == "" {
		return errors.New("--version is required")
	}

	if *controllers == "" {
		return errors.New(
			"--controllers is required: k0s upgrades controllers before workers, " +
				"and a worker may never be newer than the control plane it talks to")
	}

	store, err := openStore(*dir)
	if err != nil {
		return err
	}

	rollout := &cctl.KubernetesRollout{
		Version:     *version,
		Mirror:      *mirror,
		Controllers: addressList(*controllers),
		Workers:     addressList(*workers),
		Timeout:     *timeout,
		Out:         os.Stdout,
		DryRun:      *dryRun,
		Connect: func(address string) (*cctl.Client, error) {
			return connectWith(store, address, "")
		},
	}

	if !*asJSON {
		return rollout.Run(ctx)
	}

	// Stdout carries only the report, so it can be piped as is.
	rollout.Out = os.Stderr
	runErr := rollout.Run(ctx)

	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")

	if err := encoder.Encode(rollout.Report()); err != nil {
		return errors.Join(runErr, fmt.Errorf("writing the report: %w", err))
	}

	return runErr
}

func rollbackCommand(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("cctl rollback", flag.ExitOnError)
	dir := flags.String("dir", "", "operator directory (default ~/.corium)")
	fingerprint := flags.String("fingerprint", "", "override the remembered fingerprint")

	client, address, err := target(flags, args, "cctl rollback <address>", dir, fingerprint)
	if err != nil {
		return err
	}

	if err := client.Rollback(ctx); err != nil {
		return err
	}

	// Deliberately not a reboot. Rollback exists because somebody is already
	// having a bad day; taking the node down at a moment they did not choose
	// would not help.
	fmt.Printf("%s will boot its previous image next. Reboot it when you are ready:\n", address)
	fmt.Printf("  cctl restart %s --unit k0sworker   # or reboot the machine\n", address)

	return nil
}

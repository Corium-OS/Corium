// The commands that report on, or act on, one node.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"

	"github.com/Corium-OS/Corium/internal/cctl"
	"github.com/Corium-OS/Corium/internal/systemd"
)

func statusCommand(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("cctl status", flag.ExitOnError)

	var (
		dir         = flags.String("dir", "", "operator directory (default ~/.corium)")
		fingerprint = flags.String("fingerprint", "", "override the remembered fingerprint")
		asJSON      = flags.Bool("json", false, "print the node's reply verbatim")
	)

	rest, err := parseFlags(flags, args)
	if err != nil {
		return err
	}

	if len(rest) != 1 {
		return errors.New("usage: cctl status <address>")
	}

	address := withDefaultPort(rest[0])

	client, err := connect(*dir, address, *fingerprint)
	if err != nil {
		return err
	}

	node, err := client.Node(ctx)
	if err != nil {
		return err
	}

	if *asJSON {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")

		return encoder.Encode(node)
	}

	cctl.FormatNode(os.Stdout, address, node)

	return nil
}

func servicesCommand(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("cctl services", flag.ExitOnError)
	dir := flags.String("dir", "", "operator directory (default ~/.corium)")
	fingerprint := flags.String("fingerprint", "", "override the remembered fingerprint")

	client, _, err := target(flags, args, "cctl services <address>", dir, fingerprint)
	if err != nil {
		return err
	}

	services, err := client.Services(ctx)
	if err != nil {
		return err
	}

	for _, service := range services {
		state := service.Active
		if service.Sub != "" {
			state += "/" + service.Sub
		}

		fmt.Printf("  %-32s %-18s %s\n", service.Name, state, service.Purpose)
	}

	return nil
}

func restartCommand(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("cctl restart", flag.ExitOnError)

	var (
		dir         = flags.String("dir", "", "operator directory (default ~/.corium)")
		fingerprint = flags.String("fingerprint", "", "override the remembered fingerprint")
		unit        = flags.String("unit", "", "the unit to restart; required")
	)

	client, _, err := target(flags, args, "cctl restart <address> --unit <unit>", dir, fingerprint)
	if err != nil {
		return err
	}

	if *unit == "" {
		return errors.New("--unit is required; `cctl services <address>` lists what can be restarted")
	}

	status, err := client.Restart(ctx, *unit)
	if err != nil {
		return err
	}

	// systemd accepting the job is not the service being up, and the node
	// reports the state it actually landed in.
	fmt.Printf("%s is now %s/%s\n", status.Name, status.Active, status.Sub)

	return nil
}

func logsCommand(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("cctl logs", flag.ExitOnError)

	var (
		dir         = flags.String("dir", "", "operator directory (default ~/.corium)")
		fingerprint = flags.String("fingerprint", "", "override the remembered fingerprint")
		unit        = flags.String("unit", "", "a unit name, or `kernel`; default every unit")
		lines       = flags.Int("lines", 0, "how many records to start from")
		since       = flags.String("since", "", "only records newer than this, such as 15m")
		follow      = flags.Bool("follow", false, "keep the stream open as records arrive")
	)

	client, _, err := target(flags, args, "cctl logs <address> [--unit <unit>]", dir, fingerprint)
	if err != nil {
		return err
	}

	query := cctl.LogQuery{Unit: *unit, Lines: *lines, Since: *since, Follow: *follow}

	// Written straight out as each record arrives rather than collected: the
	// point of following a log is seeing a line before the request ends.
	return client.Logs(ctx, query, func(record systemd.Record) {
		cctl.FormatRecord(os.Stdout, record)
	})
}

func cordonCommand(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("cctl cordon", flag.ExitOnError)

	var (
		dir         = flags.String("dir", "", "operator directory (default ~/.corium)")
		fingerprint = flags.String("fingerprint", "", "override the remembered fingerprint")
		undo        = flags.Bool("undo", false, "put the node back into service")
	)

	client, address, err := target(flags, args, "cctl cordon <address> [--undo]", dir, fingerprint)
	if err != nil {
		return err
	}

	if err := client.Cordon(ctx, *undo); err != nil {
		return err
	}

	if *undo {
		fmt.Printf("%s is back in service\n", address)
	} else {
		fmt.Printf("%s takes no new pods. Its existing ones stay: `cctl drain` moves those.\n",
			address)
	}

	return nil
}

func drainCommand(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("cctl drain", flag.ExitOnError)
	dir := flags.String("dir", "", "operator directory (default ~/.corium)")
	fingerprint := flags.String("fingerprint", "", "override the remembered fingerprint")

	client, address, err := target(flags, args, "cctl drain <address>", dir, fingerprint)
	if err != nil {
		return err
	}

	fmt.Printf("draining %s...\n", address)

	if err := client.Drain(ctx); err != nil {
		return err
	}

	fmt.Printf("%s is drained and cordoned. `cctl cordon %s --undo` returns it.\n",
		address, address)

	return nil
}

func powerCommand(ctx context.Context, command string, args []string) error {
	flags := flag.NewFlagSet("cctl "+command, flag.ExitOnError)
	dir := flags.String("dir", "", "operator directory (default ~/.corium)")
	fingerprint := flags.String("fingerprint", "", "override the remembered fingerprint")

	client, address, err := target(flags, args, "cctl "+command+" <address>", dir, fingerprint)
	if err != nil {
		return err
	}

	if command == "shutdown" {
		// Worth saying out loud, because this is the one call in the API that
		// nothing in the API can undo.
		fmt.Printf("Powering %s off. Nothing here can turn it back on.\n", address)
	}

	if command == "reboot" {
		err = client.Reboot(ctx)
	} else {
		err = client.Shutdown(ctx)
	}

	if err != nil {
		return err
	}

	fmt.Printf("%s accepted; the connection will drop as it goes.\n", address)

	return nil
}

func resetCommand(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("cctl reset", flag.ExitOnError)

	var (
		dir         = flags.String("dir", "", "operator directory (default ~/.corium)")
		fingerprint = flags.String("fingerprint", "", "override the remembered fingerprint")
		confirm     = flags.String("confirm", "",
			"the node's own name, which it requires before erasing itself")
	)

	client, address, err := target(flags, args, "cctl reset <address> --confirm <node name>",
		dir, fingerprint)
	if err != nil {
		return err
	}

	// Asked of the node rather than assumed from the address, so that what is
	// typed is checked against the machine that would actually be erased.
	node, err := client.Node(ctx)
	if err != nil {
		return err
	}

	// Checked here as well as on the node, so that a mistyped name is a
	// refusal rather than a round trip that prints "erasing" first and then
	// takes it back.
	if *confirm != node.Hostname {
		if *confirm == "" {
			return fmt.Errorf("this erases %s (%s): it leaves its cluster, forgets its "+
				"owner and reboots unclaimed. Re-run with --confirm %s to mean it",
				node.Hostname, address, node.Hostname)
		}

		return fmt.Errorf("%s calls itself %s, not %q -- check you have the right address",
			address, node.Hostname, *confirm)
	}

	fmt.Printf("Erasing %s...\n", node.Hostname)

	if err := client.Reset(ctx, *confirm); err != nil {
		return err
	}

	fmt.Printf("%s has left its cluster and forgotten its owner. It is rebooting,\n"+
		"and will come back unclaimed -- with a new fingerprint, so the one\n"+
		"remembered here no longer matches.\n", node.Hostname)

	return nil
}

func healthCommand(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("cctl health", flag.ExitOnError)
	dir := flags.String("dir", "", "operator directory (default ~/.corium)")
	fingerprint := flags.String("fingerprint", "", "override the remembered fingerprint")

	rest, err := parseFlags(flags, args)
	if err != nil {
		return err
	}

	if len(rest) != 1 {
		return errors.New("usage: cctl health <address>")
	}

	address := withDefaultPort(rest[0])

	client, err := connect(*dir, address, *fingerprint)
	if err != nil {
		return err
	}

	health, err := client.Health(ctx)
	if err != nil {
		return err
	}

	fmt.Printf("%s  %s  (authenticated as %s)\n", address, health.Status, health.Role)

	return nil
}

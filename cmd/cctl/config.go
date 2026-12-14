// The commands that move a corium: configuration to and from a node.

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/Corium-OS/Corium/internal/api"
	"github.com/Corium-OS/Corium/internal/cctl"
	"github.com/Corium-OS/Corium/internal/config"
)

// applyCommand gives a node the document it will bootstrap with.
//
// It works only before the node has bootstrapped, and the node enforces that
// rather than this: a rule that decides whether a machine's configuration and
// its behaviour can diverge belongs on the machine. See ADR 4.
func applyCommand(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("cctl apply", flag.ExitOnError)

	var (
		dir         = flags.String("dir", "", "operator directory (default ~/.corium)")
		fingerprint = flags.String("fingerprint", "", "override the remembered fingerprint")
		configFile  = flags.String("file", "", "the corium: document to send; - for standard input")
	)

	client, address, err := target(flags, args,
		"cctl apply <address> --file <document.yaml>", dir, fingerprint)
	if err != nil {
		return err
	}

	if *configFile == "" {
		return errors.New("pass --file with the corium: document to send")
	}

	document, err := readConfigDocument(*configFile)
	if err != nil {
		return err
	}

	result, err := client.ApplyConfig(ctx, document)
	if err != nil {
		return err
	}

	switch result.Status {
	case "reconciled":
		// The node had already bootstrapped and re-applied the safe subset in
		// place. See ADR 8.
		fmt.Printf("Reconciled %s.\n\n", address)
		fmt.Printf("  written to  %s\n", result.Path)
		fmt.Printf("  role        %s\n", result.Role)

		if len(result.Reconciled) > 0 {
			fmt.Printf("  re-applied  %s\n", strings.Join(result.Reconciled, ", "))
		}

		if result.Kubernetes != "" {
			fmt.Printf("  kubernetes  %s\n", result.Kubernetes)
		}

		if result.Backup != "" {
			fmt.Printf("  snapshot    %s\n", result.Backup)
		}

		if result.Restarted != "" {
			fmt.Printf("  restarted   %s\n", result.Restarted)
		}

		fmt.Print("\nThe change is live now, not deferred to the next boot.\n")

	case "unchanged":
		// A second identical apply, or a document that matches what the node is
		// already running: a no-op, said plainly rather than dressed as an
		// action.
		fmt.Printf("No change on %s.\n\n", address)
		fmt.Printf("  role        %s\n\n", result.Role)
		fmt.Print("The document matches what this node is already running.\n")

	default:
		// "applied": the node has not bootstrapped yet, so the document is what
		// it will bootstrap with.
		fmt.Printf("Applied to %s.\n\n", address)
		fmt.Printf("  written to  %s\n", result.Path)
		fmt.Printf("  role        %s\n\n", result.Role)

		if !result.API {
			// Worth saying loudly. The document is the node's whole
			// configuration, not a patch, so leaving api: out of it is how an
			// operator takes away the only way they have of reaching the machine.
			fmt.Print("Warning: that document does not ask for the management API, so this\n" +
				"node will stop serving it once it has bootstrapped. You would then\n" +
				"need console or SSH access to reach it.\n\n")
		}

		fmt.Print("The node bootstraps with this the next time its bootstrap runs --\n" +
			"now, if it was holding for one.\n")
	}

	return nil
}

// showConfigCommand prints the document a node is reasoning from.
//
// The document goes to standard output and everything else to standard error,
// so `cctl config <node> > node.yaml` and `diff <(cctl config a) local.yaml`
// both do what they look like they do.
func showConfigCommand(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("cctl config", flag.ExitOnError)

	var (
		dir         = flags.String("dir", "", "operator directory (default ~/.corium)")
		fingerprint = flags.String("fingerprint", "", "override the remembered fingerprint")
	)

	client, address, err := target(flags, args, "cctl config <address>", dir, fingerprint)
	if err != nil {
		return err
	}

	recorded, err := client.ShowConfig(ctx)
	if err != nil {
		return err
	}

	if _, err := os.Stdout.WriteString(recorded.Document); err != nil {
		return err
	}

	// The provenance, not the document, is the part an operator has to read
	// rather than pipe -- so it goes where a pipe will not swallow it.
	switch {
	case recorded.Source == "etc":
		fmt.Fprintf(os.Stderr,
			"\n%s has no recorded baseline, so this is %s -- what somebody wrote,\n"+
				"which is not necessarily what the node bootstrapped with.\n",
			address, recorded.Path)

	case recorded.LocalEdit:
		// The one case worth interrupting for: two documents on the node
		// disagree, and the operator is looking at the one that is running.
		fmt.Fprintf(os.Stderr,
			"\nThis is %s: what %s recorded applying.\n\n"+
				"Warning: %s has been edited since and does not match. That edit is not\n"+
				"running, and `cctl apply` diffs against this document, not that file.\n",
			recorded.Path, address, api.ConfigPath)

	default:
		fmt.Fprintf(os.Stderr, "\nThis is %s: what %s recorded applying.\n",
			recorded.Path, address)
	}

	return nil
}

// readConfigDocument reads a corium: document and checks it before it is sent.
//
// Checking here as well as on the node is not duplication for its own sake: a
// document rejected on the operator's machine costs a message, and one
// rejected on the node costs a round trip to a machine that may be waiting on
// a console somebody has to walk to.
func readConfigDocument(path string) ([]byte, error) {
	if path == "" {
		return nil, nil
	}

	var (
		document []byte
		err      error
	)

	if path == "-" {
		document, err = io.ReadAll(os.Stdin)
	} else {
		// The path is one the operator typed on their own machine.
		document, err = os.ReadFile(path) // #nosec G304
	}

	if err != nil {
		return nil, fmt.Errorf("reading the configuration: %w", err)
	}

	cfg, err := config.Parse(document)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}

	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}

	return document, nil
}

func kubeconfigCommand(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("cctl kubeconfig", flag.ExitOnError)

	var (
		dir         = flags.String("dir", "", "operator directory (default ~/.corium)")
		fingerprint = flags.String("fingerprint", "", "override the remembered fingerprint")
		server      = flags.String("server", "",
			"address clients should reach the control plane on; "+
				"default is the cluster's virtual IP, or this node")
		output = flags.String("output", "",
			"write to this file instead of standard output")
		force = flags.Bool("force", false, "overwrite the output file if it exists")
	)

	client, address, err := target(flags, args,
		"cctl kubeconfig <address> [--server <addr>] [--output <file>]", dir, fingerprint)
	if err != nil {
		return err
	}

	raw, err := client.Kubeconfig(ctx, *server)
	if err != nil {
		return err
	}

	if *output == "" {
		// To standard output by default, and deliberately not to
		// ~/.kube/config: merging into somebody's existing contexts is a
		// decision with no undo, and `> file` or `--output` says it plainly.
		_, err := os.Stdout.Write(raw)

		return err
	}

	if _, err := os.Stat(*output); err == nil && !*force {
		return fmt.Errorf("%s exists; pass --force to replace it", *output)
	}

	// 0600: this is cluster-admin. Anything wider hands the cluster to every
	// account on the machine.
	//
	// The path comes from a flag the operator typed on their own machine,
	// which is the whole point of --output; there is no privilege boundary
	// here for a traversal to cross.
	if err := os.WriteFile(*output, raw, 0o600); err != nil { //nolint:gosec // G703: the operator's own path
		return err
	}

	fmt.Fprintf(os.Stderr, "Wrote %s -- these are cluster administrator credentials for %s.\n",
		*output, address)

	return nil
}

// labelFlag collects repeated --label key=value pairs into a map, so a worker
// can be given more than one label without a comma-quoting convention.
type labelFlag map[string]string

func (l labelFlag) String() string {
	pairs := make([]string, 0, len(l))
	for key, value := range l {
		pairs = append(pairs, key+"="+value)
	}

	return strings.Join(pairs, ",")
}

func (l labelFlag) Set(value string) error {
	key, val, ok := strings.Cut(value, "=")
	if !ok || key == "" {
		return fmt.Errorf("label %q must be key=value", value)
	}

	l[key] = val

	return nil
}

// workerConfigCommand mints a worker join token on a controller and prints the
// corium: block a new worker needs to join, ready to paste into a cloud-config.
//
// The token is minted fresh on every run and embedded inline in the clear:
// that is the point. It is a secret, so the block goes to standard output alone
// -- `cctl worker-config ctl > worker.yaml` writes only YAML -- and the note
// about it goes to standard error.
func workerConfigCommand(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("cctl worker-config", flag.ExitOnError)

	var (
		dir         = flags.String("dir", "", "operator directory (default ~/.corium)")
		fingerprint = flags.String("fingerprint", "", "override the remembered fingerprint")
		expiry      = flags.String("expiry", "1h", "how long the minted join token stays valid")
		name        = flags.String("name", "", "node.name for the generated worker")
	)

	labels := labelFlag{}
	flags.Var(labels, "label", "a node label, key=value; repeat the flag for more than one")

	client, address, err := target(flags, args,
		"cctl worker-config <controller-address> [--name <name>] [--label k=v] [--expiry 1h]",
		dir, fingerprint)
	if err != nil {
		return err
	}

	// Fail on a bad expiry before the round trip, with the same message the node
	// would return, so the mistake is caught where it was made.
	if d, err := time.ParseDuration(*expiry); err != nil || d <= 0 {
		return fmt.Errorf("expiry: %q is not a positive duration; use a form like 1h", *expiry)
	}

	joinToken, err := client.JoinToken(ctx, "worker", *expiry)
	if err != nil {
		return err
	}

	document, err := cctl.RenderWorkerConfig(joinToken, *name, labels)
	if err != nil {
		return err
	}

	if _, err := os.Stdout.Write(document); err != nil {
		return err
	}

	fmt.Fprintf(os.Stderr,
		"Minted a worker join token on %s, valid %s. It is inline in the block "+
			"above -- treat the output as a secret, and mint a fresh one once it expires.\n",
		address, *expiry)

	return nil
}

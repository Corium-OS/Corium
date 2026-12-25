// Command cctl manages Corium nodes.
//
// It runs on an operator's machine, never on a node, and it keeps two things
// there: the operator CA that nodes are told to trust, and the client
// certificate signed by it that nodes check on every call. The CA's private
// key never leaves this machine — that is the property the whole scheme is
// built on, and the reason a CA certificate can sit in cloud-init in clear.
//
// See docs/adr/0004-management-api.md.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Corium-OS/Corium/internal/cctl"
)

// Build metadata, injected at link time.
var (
	version = "dev"
	commit  = "unknown"
)

const usage = `cctl %s (%s)

Manage Corium nodes.

Usage:
  cctl <command> [flags]

Commands:
  pki init      Create the operator CA this fleet will trust
  pki issue     Sign a client certificate for yourself
  enroll        Claim an unenrolled node, using the code on its console
  apply         Give a node the corium: configuration it will bootstrap with
  config        Print the corium: document a node is reasoning from
  status        Report what a node is: image, digest, role, k0s, health
  services      List the services this API knows about, and their state
  restart       Restart k0s on a node
  logs          Read a node's journal, optionally following it
  upgrade       Move nodes to another OS image, one at a time
  rollback      Mark a node's previous image as the next to boot
  k8s upgrade   Move a cluster to another Kubernetes version, controllers first
  cordon        Stop new pods being scheduled on a node (--undo to reverse)
  drain         Evict a node's workloads, cordoning it first
  reboot        Restart a node
  shutdown      Power a node off
  reset         Erase a node: leave its cluster, forget its owner, reboot
  access ssh    Add, list or revoke the SSH keys the API trusts for a user
  ca rotate     Hand nodes to a different operator CA
  kubeconfig    Fetch the cluster's administrator kubeconfig from a node
  worker-config Mint a join token on a controller and print a worker's corium: block
  health        Check a node answers, and what it authenticated you as
  ui            Serve a dashboard for your nodes in a browser, on this machine
  version       Print version information

Run 'cctl <command> -h' for command-specific flags.
`

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "cctl: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) < 2 {
		fmt.Fprintf(os.Stderr, usage, version, commit)

		return errors.New("no command given")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	command, args := os.Args[1], os.Args[2:]

	switch command {
	case "pki":
		return pkiCommand(args)
	case "enroll", "enrol":
		return enrolCommand(ctx, args)
	case "apply":
		return applyCommand(ctx, args)
	case "config":
		return showConfigCommand(ctx, args)
	case "status":
		return statusCommand(ctx, args)
	case "services":
		return servicesCommand(ctx, args)
	case "restart":
		return restartCommand(ctx, args)
	case "logs":
		return logsCommand(ctx, args)
	case "upgrade":
		return upgradeCommand(ctx, args)
	case "rollback":
		return rollbackCommand(ctx, args)
	case "k8s":
		return kubernetesCommand(ctx, args)
	case "cordon":
		return cordonCommand(ctx, args)
	case "drain":
		return drainCommand(ctx, args)
	case "reboot", "shutdown":
		return powerCommand(ctx, command, args)
	case "reset":
		return resetCommand(ctx, args)
	case "access":
		return accessCommand(ctx, args)
	case "ca":
		return caCommand(ctx, args)
	case "kubeconfig":
		return kubeconfigCommand(ctx, args)
	case "worker-config":
		return workerConfigCommand(ctx, args)
	case "health":
		return healthCommand(ctx, args)
	case "ui":
		return uiCommand(ctx, args)
	case "version":
		fmt.Printf("cctl %s (%s)\n", version, commit)

		return nil
	case "-h", "--help", "help":
		fmt.Printf(usage, version, commit)

		return nil
	default:
		fmt.Fprintf(os.Stderr, usage, version, commit)

		return fmt.Errorf("unknown command: %q", command)
	}
}

// parseFlags parses flags that may appear before or after positional arguments.
//
// Go's flag package stops at the first non-flag argument, so
// `cctl enroll 10.0.0.1 --code ABCD` parses no flags at all -- and that is
// precisely the form printed on a node's console and written in the
// documentation. Rather than telling people they typed it wrong, reorder it.
//
// Which flags take a value is asked of the FlagSet rather than assumed, by the
// same IsBoolFlag test the flag package itself uses, so a boolean added later
// does not silently swallow the argument after it.
func parseFlags(flags *flag.FlagSet, args []string) ([]string, error) {
	boolean := map[string]bool{}

	flags.VisitAll(func(f *flag.Flag) {
		if value, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && value.IsBoolFlag() {
			boolean[f.Name] = true
		}
	})

	var ordered, positional []string

	for i := 0; i < len(args); i++ {
		argument := args[i]

		// Everything after -- is positional by definition.
		if argument == "--" {
			positional = append(positional, args[i+1:]...)

			break
		}

		if !strings.HasPrefix(argument, "-") || argument == "-" {
			positional = append(positional, argument)

			continue
		}

		ordered = append(ordered, argument)

		name := strings.TrimLeft(argument, "-")
		if strings.Contains(name, "=") || boolean[name] {
			continue
		}

		// A flag expecting a value takes the next argument with it.
		if i+1 < len(args) {
			i++

			ordered = append(ordered, args[i])
		}
	}

	if err := flags.Parse(append(ordered, positional...)); err != nil {
		return nil, err
	}

	return flags.Args(), nil
}

// openStore resolves the operator's directory, which every command needs.
func openStore(dir string) (*cctl.Store, error) {
	if dir == "" {
		resolved, err := cctl.DefaultDir()
		if err != nil {
			return nil, err
		}

		dir = resolved
	}

	return cctl.NewStore(dir), nil
}

// addressList splits a comma-separated list, giving each entry the default
// port. An empty string is no addresses rather than one empty one.
func addressList(list string) []string {
	if strings.TrimSpace(list) == "" {
		return nil
	}

	parts := strings.Split(list, ",")

	addresses := make([]string, 0, len(parts))

	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			addresses = append(addresses, withDefaultPort(trimmed))
		}
	}

	return addresses
}

// target parses the flags every node-facing command shares and connects.
func target(
	flags *flag.FlagSet, args []string, usage string, dir, fingerprint *string,
) (*cctl.Client, string, error) {
	rest, err := parseFlags(flags, args)
	if err != nil {
		return nil, "", err
	}

	if len(rest) != 1 {
		return nil, "", errors.New("usage: " + usage)
	}

	address := withDefaultPort(rest[0])

	client, err := connect(*dir, address, *fingerprint)
	if err != nil {
		return nil, "", err
	}

	return client, address, nil
}

// connect builds a client for an address, using the remembered fingerprint and
// the operator's certificate. Every authenticated command needs both.
func connect(dir, address, fingerprint string) (*cctl.Client, error) {
	store, err := openStore(dir)
	if err != nil {
		return nil, err
	}

	return connectWith(store, address, fingerprint)
}

// connectWith is the same, for a store that is already open -- a rollout opens
// one connection per node and should not reread the directory each time.
func connectWith(store *cctl.Store, address, fingerprint string) (*cctl.Client, error) {
	var err error

	if fingerprint == "" {
		if fingerprint, err = store.Fingerprint(address); err != nil {
			return nil, err
		}
	} else if err := store.Remember(address, fingerprint); err != nil {
		// A fingerprint typed on the command line is an operator saying "this
		// is the machine", which is the same assertion `enroll` records. Two
		// things need it: a node claimed from cloud-init, which cctl has never
		// spoken to, and a node whose identity was reset. Without this they
		// would need --fingerprint on every call forever -- and `upgrade`
		// takes a list of nodes, where a single such flag means nothing.
		return nil, err
	}

	if fingerprint == "" {
		return nil, fmt.Errorf("%w for %s; enrol it, or pass --fingerprint once "+
			"with the value from its console and it will be remembered",
			cctl.ErrFingerprintUnknown, address)
	}

	certificates, err := cctl.ClientCertificate(store)
	if err != nil {
		return nil, err
	}

	if certificates == nil {
		return nil, errors.New("no client certificate; run `cctl pki issue --role admin`")
	}

	// Said here rather than above, so that a rollout reaching twenty nodes
	// hears it once and not twenty times.
	warnExpiries(store)

	return cctl.Dial(address, fingerprint, certificates...), nil
}

// expiryWarned keeps the credential expiry warnings to one print per
// invocation. Every connection goes through connectWith -- a rollout once per
// node, `cctl ui` as long as it runs -- and a warning per connection would
// bury the command under its own credentials.
var expiryWarned sync.Once

// warnExpiries says on standard error what the operator's certificates are
// about to do, never on standard output: `cctl config node > node.yaml` and
// `cctl k8s upgrade --json` stay clean, and their callers keep parsing.
func warnExpiries(store *cctl.Store) {
	expiryWarned.Do(func() {
		for _, warning := range cctl.ExpiryWarnings(store, time.Now()) {
			fmt.Fprintf(os.Stderr, "cctl: warning: %s\n", warning)
		}
	})
}

// withDefaultPort lets an operator type an address without remembering 7443.
func withDefaultPort(address string) string {
	if strings.Contains(address, ":") && !strings.HasSuffix(address, "]") {
		return address
	}

	return fmt.Sprintf("%s:%d", address, apiDefaultPort)
}

// apiDefaultPort mirrors api.DefaultPort. It is duplicated rather than
// imported so that this command does not pull the node-side package, and its
// value is in the ADR and the documentation besides.
const apiDefaultPort = 7443

func indent(text, prefix string) string {
	var out strings.Builder

	for line := range strings.SplitSeq(strings.TrimRight(text, "\n"), "\n") {
		out.WriteString(prefix + line + "\n")
	}

	return out.String()
}

// isTerminal reports whether there is plausibly a person on the other end.
//
// Regular files and pipes are certainly not; character devices usually are.
// The test is deliberately this crude so that a command-line tool need not add
// a dependency to ask one question, and it is wrong in one direction only:
// /dev/null is a character device too, so stdin redirected from it looks
// interactive. That case is caught where the answer is read, by treating EOF
// as nobody rather than as a failure.
func isTerminal(file *os.File) bool {
	info, err := file.Stat()
	if err != nil {
		return false
	}

	return info.Mode()&os.ModeCharDevice != 0
}

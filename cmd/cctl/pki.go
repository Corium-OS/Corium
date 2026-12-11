// The pki and ca commands: the operator CA cctl keeps on the operator's
// machine, and the client certificate nodes check on every call.

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/Corium-OS/Corium/internal/cctl"
)

func pkiCommand(args []string) error {
	if len(args) == 0 {
		return errors.New("pki needs a subcommand: init or issue")
	}

	switch args[0] {
	case "init":
		return pkiInit(args[1:])
	case "issue":
		return pkiIssue(args[1:])
	default:
		return fmt.Errorf("unknown pki subcommand %q; use init or issue", args[0])
	}
}

func pkiInit(args []string) error {
	flags := flag.NewFlagSet("cctl pki init", flag.ExitOnError)
	dir := flags.String("dir", "", "operator directory (default ~/.corium)")
	name := flags.String("name", "corium operators", "common name for the CA")

	if _, err := parseFlags(flags, args); err != nil {
		return err
	}

	store, err := openStore(*dir)
	if err != nil {
		return err
	}

	if err := cctl.InitCA(store, *name); err != nil {
		return err
	}

	certificate, err := cctl.OperatorCA(store)
	if err != nil {
		return err
	}

	fmt.Printf("Created an operator CA in %s\n\n", store.Dir())
	fmt.Printf("  certificate  %s\n", store.Path(cctl.CACertFile))
	fmt.Printf("  private key  %s\n\n", store.Path(cctl.CAKeyFile))
	fmt.Print("The key owns every node that trusts this CA. It never leaves this\n" +
		"machine, and losing it means re-enrolling every node from its console.\n\n" +
		"The certificate is public. Put it in cloud-init to have nodes trust you\n" +
		"without any console visit at all:\n\n")

	fmt.Printf("corium:\n  api:\n    operatorCA: |\n%s\n", indent(string(certificate), "      "))
	fmt.Print("Next: cctl pki issue --role admin\n")

	return nil
}

func pkiIssue(args []string) error {
	flags := flag.NewFlagSet("cctl pki issue", flag.ExitOnError)

	var (
		dir      = flags.String("dir", "", "operator directory (default ~/.corium)")
		roleName = flags.String("role", "admin", "readonly, operator or admin")
		name     = flags.String("name", "", "common name (default: your username)")
		lifetime = flags.Duration("lifetime", cctl.DefaultClientLifetime,
			"how long the certificate is valid")
	)

	if _, err := parseFlags(flags, args); err != nil {
		return err
	}

	role, err := cctl.ParseRole(*roleName)
	if err != nil {
		return err
	}

	if *name == "" {
		if *name = os.Getenv("USER"); *name == "" {
			*name = "corium operator"
		}
	}

	store, err := openStore(*dir)
	if err != nil {
		return err
	}

	if err := cctl.Issue(store, *name, role, *lifetime); err != nil {
		return err
	}

	fmt.Printf("Signed a client certificate for %q as %s, valid for %s.\n\n", *name, role, *lifetime)
	fmt.Printf("  certificate  %s\n", store.Path(cctl.ClientCertFile))
	fmt.Printf("  private key  %s\n", store.Path(cctl.ClientKeyFile))

	return nil
}

func caCommand(ctx context.Context, args []string) error {
	if len(args) == 0 || args[0] != "rotate" {
		return errors.New("ca needs a subcommand: rotate")
	}

	flags := flag.NewFlagSet("cctl ca rotate", flag.ExitOnError)

	var (
		dir    = flags.String("dir", "", "operator directory (default ~/.corium)")
		newDir = flags.String("to", "",
			"a second operator directory holding the CA to move to; required")
		roleName = flags.String("role", "admin",
			"the role of the certificate minted under the new CA")
		lifetime = flags.Duration("lifetime", cctl.DefaultClientLifetime,
			"how long that certificate is valid")
	)

	rest, err := parseFlags(flags, args[1:])
	if err != nil {
		return err
	}

	if len(rest) == 0 {
		return errors.New("usage: cctl ca rotate <address>... --to <directory>")
	}

	if *newDir == "" {
		return errors.New("--to is required: the directory holding the CA to move to, " +
			"as made by `cctl pki init --dir <directory>`")
	}

	return rotate(ctx, *dir, *newDir, *roleName, *lifetime, rest)
}

// rotate moves a set of nodes to a new operator CA.
//
// The new credentials are minted first and sent to each node as proof, because
// the mistake this is guarding against -- rotating to a CA you cannot issue
// certificates under -- produces a node that only ever accepts somebody else,
// and the way back is a trip to its console.
func rotate(
	ctx context.Context, dir, newDir, roleName string, lifetime time.Duration, addresses []string,
) error {
	role, err := cctl.ParseRole(roleName)
	if err != nil {
		return err
	}

	current, err := openStore(dir)
	if err != nil {
		return err
	}

	next, err := openStore(newDir)
	if err != nil {
		return err
	}

	operatorCA, err := cctl.OperatorCA(next)
	if err != nil {
		return err
	}

	name := os.Getenv("USER")
	if name == "" {
		name = "corium operator"
	}

	// Minted into the new directory, beside the CA that signed it, so the two
	// sets of credentials never share a filename while both are in use.
	if err := cctl.IssueTo(next, cctl.ClientCertFile, cctl.ClientKeyFile,
		name, role, lifetime); err != nil {
		return err
	}

	proof, err := os.ReadFile(next.Path(cctl.ClientCertFile))
	if err != nil {
		return fmt.Errorf("reading the certificate just minted: %w", err)
	}

	for _, argument := range addresses {
		address := withDefaultPort(argument)

		client, err := connectWith(current, address, "")
		if err != nil {
			return fmt.Errorf("%s: %w", address, err)
		}

		if err := client.RotateCA(ctx, operatorCA, proof); err != nil {
			return fmt.Errorf("%s: %w", address, err)
		}

		fmt.Printf("%s now obeys the CA in %s\n", address, next.Dir())

		// Carried over so the new directory can reach the node on its own: the
		// node's fingerprint has not changed, only who may talk to it.
		fingerprint, err := current.Fingerprint(address)
		if err != nil {
			return err
		}

		if err := next.Remember(address, fingerprint); err != nil {
			return err
		}
	}

	fmt.Printf("\nEach node is restarting to pick the new CA up. From now on use\n"+
		"  cctl <command> --dir %s\n"+
		"and check one before you put the old directory away:\n"+
		"  cctl health %s --dir %s\n",
		next.Dir(), withDefaultPort(addresses[0]), next.Dir())

	return nil
}

// The enroll command: claiming an unenrolled node from the code on its
// console.

package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/Corium-OS/Corium/internal/api"
	"github.com/Corium-OS/Corium/internal/cctl"
)

func enrolCommand(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("cctl enroll", flag.ExitOnError)

	var (
		dir  = flags.String("dir", "", "operator directory (default ~/.corium)")
		code = flags.String("code", "",
			"the pairing code printed on the node's console; a node with "+
				"api.insecure set asks for none")
		fingerprint = flags.String("fingerprint", "",
			"the fingerprint printed beside it; without this you are asked to confirm")
		configFile = flags.String("config", "",
			"a corium: document to give the node as part of claiming it; it "+
				"bootstraps with this instead of what it booted with")
		yes = flags.Bool("yes", false,
			"claim a node that will bootstrap the moment it is claimed, without "+
				"being asked to confirm it")
	)

	rest, err := parseFlags(flags, args)
	if err != nil {
		return err
	}

	if len(rest) != 1 {
		return errors.New("usage: cctl enroll <address> --code <code>")
	}

	address := withDefaultPort(rest[0])

	store, err := openStore(*dir)
	if err != nil {
		return err
	}

	operatorCA, err := cctl.OperatorCA(store)
	if err != nil {
		return err
	}

	// Enrolment is the one call made before any trust exists, so the node's
	// identity is established here or never: either against the fingerprint
	// from the console, or by a person confirming the one it presented.
	if *fingerprint == "" {
		if *fingerprint, err = confirmFingerprint(ctx, address); err != nil {
			return err
		}
	}

	// Read and checked before the node is touched. A document that cctl itself
	// would refuse should never become the reason an enrolment half-happened.
	document, err := readConfigDocument(*configFile)
	if err != nil {
		return err
	}

	client := cctl.Dial(address, *fingerprint)

	result, err := client.Enrol(ctx, *code, operatorCA, document, *yes)

	// One refusal is a question rather than a verdict: the node holds a
	// document that names a role, so claiming it builds that node now. Nothing
	// was claimed and no attempt was spent, so asking and coming back costs
	// the operator nothing but the reading.
	var refusal *cctl.Refusal
	if errors.As(err, &refusal) && refusal.Reason == api.ReasonWouldBootstrap {
		if err = confirmClaim(address, refusal.Message); err != nil {
			return err
		}

		result, err = client.Enrol(ctx, *code, operatorCA, document, true)
	}

	if err != nil {
		return err
	}

	if err := store.Remember(address, *fingerprint); err != nil {
		return err
	}

	fmt.Printf("Claimed %s.\n\n", address)
	fmt.Printf("  node fingerprint  %s\n", *fingerprint)
	fmt.Printf("  operator CA       %s\n\n", result.OperatorCA)
	describes := "the cluster its cloud-init configuration describes"
	if len(document) > 0 {
		describes = "the cluster the configuration you just sent describes"
	}

	fmt.Print("The node is restarting to require your client certificate, and its\n" +
		"bootstrap is released: it will now join " + describes + ".\n\n" +
		"Check with: cctl health " + address + "\n")

	return nil
}

// confirmClaim asks whether a node should be released into building what its
// own configuration describes.
//
// Unlike the fingerprint question this one is not a security boundary -- the
// caller already holds the pairing code and the CA, and is entitled to do it.
// It is asked because the consequence is asymmetric: claiming without meaning
// to costs a reset, a drain and a reboot, while being asked costs one line.
func confirmClaim(address, message string) error {
	if !isTerminal(os.Stdin) {
		return fmt.Errorf("%s: %s -- pass --yes to mean it, or --config to say "+
			"what the node should build instead", address, message)
	}

	fmt.Printf("\n%s.\n\nClaim it anyway? [y/N] ", message)

	answer, err := bufio.NewReader(os.Stdin).ReadString('\n')

	switch {
	case errors.Is(err, io.EOF):
		return fmt.Errorf("%s: %s -- and there is nobody here to confirm it; "+
			"pass --yes, or --config to say what it should build instead",
			address, message)
	case err != nil:
		return fmt.Errorf("reading your answer: %w", err)
	}

	if strings.ToLower(strings.TrimSpace(answer)) != "y" {
		return errors.New("not confirmed, so the node was not claimed")
	}

	return nil
}

// confirmFingerprint connects once, without sending anything, to show a human
// what is answering.
//
// A `yes` here is the same statement `--fingerprint` makes, just typed later.
// It is refused when nobody is watching, because a script that confirms
// whatever answers has verified nothing while looking as though it has.
func confirmFingerprint(ctx context.Context, address string) (string, error) {
	probe := cctl.Dial(address, "")
	if _, err := probe.Health(ctx); err == nil {
		// An unenrolled node refuses /v1/health, so a node that answers it is
		// already claimed. The handshake is what mattered regardless.
		_ = err
	}

	seen := probe.Fingerprint()
	if seen == "" {
		return "", fmt.Errorf("could not reach %s to read its certificate", address)
	}

	if !isTerminal(os.Stdin) {
		return "", fmt.Errorf("%s presented %s; pass --fingerprint to confirm it, "+
			"since there is nobody here to ask", address, seen)
	}

	fmt.Printf("%s presents the certificate\n\n  %s\n\n"+
		"It should match the fingerprint printed on the node's console, beside\n"+
		"the pairing code.\n\nDoes it match? [y/N] ", address, seen)

	answer, err := bufio.NewReader(os.Stdin).ReadString('\n')

	switch {
	case errors.Is(err, io.EOF):
		// Nobody was there after all: stdin is closed, or redirected from
		// /dev/null, which is a character device and so passes for a terminal.
		// Say the useful thing rather than reporting EOF at somebody.
		return "", fmt.Errorf("%s presented %s, and there is nobody here to confirm it; "+
			"pass --fingerprint with the value from the node's console", address, seen)
	case err != nil:
		return "", fmt.Errorf("reading your answer: %w", err)
	}

	if strings.ToLower(strings.TrimSpace(answer)) != "y" {
		return "", errors.New("not confirmed, so nothing was sent")
	}

	return seen, nil
}

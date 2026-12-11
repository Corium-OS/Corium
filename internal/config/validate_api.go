// Validation of the api: block.

package config

import (
	"errors"
	"fmt"
)

func (c *Config) validateAPI() []error {
	var problems []error

	hasInline := c.API.OperatorCA != ""
	hasSource := c.API.OperatorCAFrom != nil

	if hasInline && hasSource {
		problems = append(problems, errors.New(
			"api: set either operatorCA or operatorCAFrom, not both"))
	}

	// Naming the CA that owns a node and refusing to run the daemon are
	// contradictory statements. Picking a winner would mean one of them
	// silently does nothing, which is exactly the class of mistake that costs
	// an operator a reboot cycle to find.
	if c.API.Enabled != nil && !*c.API.Enabled && (hasInline || hasSource) {
		problems = append(problems, errors.New(
			"api: enabled is false but an operator CA is set; remove one of them, "+
				"since a node cannot both refuse the API and name its owner"))
	}

	// Insecure only has meaning while a node is waiting to be claimed. With a
	// CA configured the node was never unclaimed, and with the API off there
	// is nothing to open -- in both cases the key would silently do nothing,
	// which is the mistake that costs an operator a reboot cycle to find.
	if c.API.Insecure && c.API.Mode() != APIModeMaintenance {
		problems = append(problems, errors.New(
			"api.insecure: only applies to maintenance mode, and this node is not "+
				"waiting to be claimed; remove it, or remove the operator CA"))
	}

	// Holding a node until somebody sends it a document is not something the
	// default should do to an operator who never asked. An absent api: block
	// runs the daemon but states no intent, and api.enabled: false means the
	// document could never arrive at all -- in both cases the node would wait
	// with nothing to tell anyone why.
	if c.API.AwaitConfig && !c.API.Declared() {
		problems = append(problems, errors.New(
			"api.awaitConfig: holding the bootstrap is something a document has "+
				"to ask for; set api.enabled or an operator CA, since on its own "+
				"this would leave the node waiting for a configuration nobody "+
				"promised to send"))
	}

	if hasSource {
		problems = append(problems, c.API.OperatorCAFrom.validate("api.operatorCAFrom")...)
	}

	if hasInline {
		problems = append(problems, validateOperatorCA(c.API.OperatorCA)...)
	}

	return problems
}

// validateOperatorCA checks an inline operator CA, reporting against the key
// it was written under.
//
// This is worth doing early. The value is pasted by hand or templated by a
// provisioning tool, and the failure mode of getting it wrong is a node that
// boots, serves TLS, and rejects every operator that talks to it -- which
// looks like a networking problem for as long as it takes somebody to check
// the certificate.
func validateOperatorCA(pemData string) []error {
	_, err := ParseOperatorCA([]byte(pemData))
	if err == nil {
		return nil
	}

	// The one problem worth more than a restatement: a key here has been
	// written into a document that ends up in instance metadata, and saying
	// only "wrong type" would let somebody fix the line and move on.
	if errors.Is(err, ErrPrivateKey) {
		return []error{fmt.Errorf(
			"api.operatorCA: %w -- a node is given the CA certificate and never its "+
				"key. Treat the key you just put in a configuration as compromised", err)}
	}

	return []error{fmt.Errorf("api.operatorCA: %w", err)}
}

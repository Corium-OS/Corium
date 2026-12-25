package cctl

import (
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
	"strings"
	"time"
)

// clientWarnWindow is how long before its expiry a client certificate starts
// telling the operator it is going. Fourteen days, which on the default
// ninety-day certificate (DefaultClientLifetime) is the last sixth of its
// life: far enough out to reissue at leisure, close enough in that a fresh
// certificate is not nagged about the day it was signed.
const clientWarnWindow = 14 * 24 * time.Hour

// caWarnWindow is the same question on the CA's own timescale. A rotation
// must reach every node that pinned the CA (see CALifetime for why that is an
// errand, not a command), so the operator hears about it a year out rather than
// a fortnight: close enough to plan, far enough not to cry wolf.
const caWarnWindow = 365 * 24 * time.Hour

// warnWindow is when one certificate starts warning: the fixed fortnight, or
// a sixth of the certificate's own life when that is shorter. The fraction is
// what keeps a deliberately short certificate from spending its whole life
// warning -- a two-hour certificate heard about fourteen days would be a
// certificate that never said anything else.
func warnWindow(leaf *x509.Certificate) time.Duration {
	if own := leaf.NotAfter.Sub(leaf.NotBefore) / 6; own < clientWarnWindow {
		return own
	}

	return clientWarnWindow
}

// ExpiryWarnings describes what an operator should hear about the credentials
// in a directory: a client certificate nearing the end of its life, and an
// operator CA nearing the end of its ten. It returns sentences rather than
// printing them, because the printing is the caller's and must happen once
// per invocation, not once per connection: a rollout loads the pair for every
// node it reaches, and a dashboard redials as long as it runs.
//
// A certificate that has already expired is deliberately absent. Loading one
// is refused with a louder message, and a warning beside a refusal is noise.
func ExpiryWarnings(store *Store, now time.Time) []string {
	var warnings []string

	if leaf, err := readStoredCertificate(store, ClientCertFile); err == nil && leaf != nil {
		if left := leaf.NotAfter.Sub(now); left > 0 && left <= warnWindow(leaf) {
			warnings = append(warnings, fmt.Sprintf(
				"your client certificate expires on %s; reissue it with `cctl pki issue --role %s`",
				leaf.NotAfter.Format(time.DateOnly), cliRole(leaf)))
		}
	}

	if ca, err := readStoredCertificate(store, CACertFile); err == nil && ca != nil {
		if left := ca.NotAfter.Sub(now); left > 0 && left <= caWarnWindow {
			warnings = append(warnings, fmt.Sprintf(
				"the operator CA expires on %s; rotating it means reaching every node, "+
					"so plan it rather than meet it (`cctl ca rotate`)",
				ca.NotAfter.Format(time.DateOnly)))
		}
	}

	return warnings
}

// cliRole is the role as the command line takes it. The certificate carries it
// in its organisation the way api.Role spells it (`corium:admin`), while
// `cctl pki issue --role` takes the short form -- and the short form is what a
// message telling somebody to reissue must name. Anything unrecognised falls
// back to the command's own default rather than inventing a role.
func cliRole(leaf *x509.Certificate) string {
	for _, organisation := range leaf.Subject.Organization {
		if name := strings.TrimPrefix(organisation, "corium:"); name != organisation {
			if _, err := ParseRole(name); err == nil {
				return name
			}
		}
	}

	return "admin"
}

// readStoredCertificate parses one certificate file, or nil when it is absent.
//
// Plain x509 rather than the node-side ParseOperatorCA: this reads a date, and
// a certificate the node would refuse -- one already expired -- is exactly the
// one whose date is worth reading.
func readStoredCertificate(store *Store, name string) (*x509.Certificate, error) {
	if !store.Exists(name) {
		return nil, nil
	}

	data, err := os.ReadFile(store.Path(name))
	if err != nil {
		return nil, err
	}

	block, _ := pem.Decode(data)
	if block == nil {
		return nil, fmt.Errorf("%s is not PEM data", name)
	}

	leaf, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, err
	}

	return leaf, nil
}

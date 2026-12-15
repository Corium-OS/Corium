package k0s

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// LoadAuthPass returns the VRRP password the rendered configuration at path
// carries in its keepalived instance, or "" when the file carries no password.
//
// The only reader is the day-two apply. It cannot resolve ha.authPassFrom
// again -- the source may no longer be reachable once provisioning is over,
// and re-resolving would be the wrong question besides: ha is immutable
// under ADR 8, so the password the running configuration already holds is
// the one the node agreed with its peers, and reading it back is carrying
// it forward, not re-deciding it. See internal/api/reconcile.go.
func LoadAuthPass(path string) (string, error) {
	data, err := os.ReadFile(path) //nolint:gosec // G304: a server-owned path, not caller input
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", path, err)
	}

	var doc struct {
		Spec struct {
			Network struct {
				ControlPlaneLoadBalancing struct {
					Keepalived struct {
						VRRPInstances []struct {
							AuthPass string `yaml:"authPass"`
						} `yaml:"vrrpInstances"`
					} `yaml:"keepalived"`
				} `yaml:"controlPlaneLoadBalancing"`
			} `yaml:"network"`
		} `yaml:"spec"`
	}

	if err := yaml.Unmarshal(data, &doc); err != nil {
		return "", fmt.Errorf("parsing %s: %w", path, err)
	}

	// Corium renders exactly one instance, and it always carries authPass.
	// A file with none -- or an operator's k0s.patch reshaping the section --
	// is read as it stands rather than guessed at; the caller decides what
	// an absent password means.
	for _, instance := range doc.Spec.Network.ControlPlaneLoadBalancing.Keepalived.VRRPInstances {
		return instance.AuthPass, nil
	}

	return "", nil
}

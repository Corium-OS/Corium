package config

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Validate checks the configuration and returns every problem it finds, joined
// into a single error.
//
// All problems are reported at once rather than one per run: an operator
// iterating on a node's configuration through a reboot cycle should not have to
// discover their mistakes one boot at a time.
//
// Validation performs no network access and no filesystem access, so it is safe
// to run in CI against a configuration for a node that does not exist yet.
func (c *Config) Validate() error {
	var problems []error

	problems = append(problems, c.validateRole()...)
	problems = append(problems, c.validateKubernetes()...)
	problems = append(problems, c.validateNetwork()...)
	problems = append(problems, c.validateStorage()...)
	problems = append(problems, c.validateJoin()...)
	problems = append(problems, c.validateNode()...)
	problems = append(problems, c.validateAddons()...)
	problems = append(problems, c.validateManifests()...)
	problems = append(problems, c.validateHA()...)
	problems = append(problems, c.validateUpgrades()...)
	problems = append(problems, c.validateBackup()...)
	problems = append(problems, c.validateRAID()...)
	problems = append(problems, c.validateZFS()...)
	problems = append(problems, c.validateWireGuard()...)
	problems = append(problems, c.validateAPI()...)

	return errors.Join(problems...)
}

// validEnum reports whether value is one of the constants the type defines,
// listed by its Values() method. The empty string is deliberately not part of
// any Values(): for most enum fields an absent value is a statement in itself
// ("use the default"), so each validation site decides whether to accept it.
func validEnum[T ~string](value T, values func(T) []T) bool {
	for _, v := range values(value) {
		if value == v {
			return true
		}
	}

	return false
}

// enumValues joins an enum's values the way the validation messages and the
// reference documentation spell them: "a, b or c". Quoting is left to the
// caller, since an error naming the field says more than a list of strings
// in quotes does.
func enumValues[T ~string](values func(T) []T) string {
	var zero T

	list := values(zero)

	names := make([]string, len(list))
	for i, v := range list {
		names[i] = string(v)
	}

	switch len(names) {
	case 0:
		return "nothing"
	case 1:
		return names[0]
	default:
		return strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
	}
}

func (c *Config) validateRole() []error {
	switch {
	case validEnum(c.Role, Role.Values):
		return nil
	case c.Role == "":
		// A document that names no role is not an incomplete document: it is a
		// node saying "I will be told what I am". Demanding a placeholder role
		// would mean writing down something untrue, which takes effect the day
		// somebody turns the API off.
		//
		// The one thing that has to be true is that somebody asked for this.
		// Since ADR 11 the API runs without being named, so "the API is on" no
		// longer distinguishes a node that means to wait from a document with a
		// typo in role:. An explicit api: block does, and it is what a node
		// waiting to be told what it is writes anyway.
		if c.API.Declared() {
			return nil
		}

		return []error{fmt.Errorf(
			"role: required (%s); "+
				"a document may omit it only when it also names an api: block, "+
				"which is how a node says it is waiting to be told what it is",
			enumValues(Role.Values))}
	default:
		return []error{fmt.Errorf(
			"role: unknown value %q; use %s", c.Role, enumValues(Role.Values))}
	}
}

// k0sVersionPattern is a k0s release tag as upstream writes it. It is checked
// here for shape only: whether a well-formed version is one this image can
// actually run is a question for the window in /usr, and validation reads
// nothing from disk so that it works in CI against a node that does not exist.
var k0sVersionPattern = regexp.MustCompile(`^v\d+\.\d+\.\d+\+k0s\.\d+$`)

// mirrorPattern is a registry reference without a tag or digest: a host, an
// optional port, and a path. Deliberately stricter than the grammar allows,
// for the same reason internal/upgrade refuses a loose image reference -- the
// set of mirrors somebody legitimately needs is much smaller than the set that
// parses, and this value ends up in a pull.
var mirrorPattern = regexp.MustCompile(
	`^[a-z0-9]+([._-][a-z0-9]+)*(:[0-9]+)?(/[a-z0-9]+([._-][a-z0-9]+)*)+$`)

func (c *Config) validateKubernetes() []error {
	var problems []error

	if version := c.Kubernetes.Version; version != "" &&
		!k0sVersionPattern.MatchString(version) {
		problems = append(problems, fmt.Errorf(
			"kubernetes.version: %q is not a k0s release tag "+
				"(expected something like v1.36.4+k0s.1)", version))
	}

	if mirror := c.Kubernetes.Mirror; mirror != "" {
		switch {
		case strings.ContainsAny(mirror, "@:") && !mirrorPattern.MatchString(mirror):
			// Caught separately because it is the mistake worth naming: a
			// mirror is where extensions are found, and the version picks one
			// out of it. A tag here would silently pin every version to one
			// artefact.
			problems = append(problems, fmt.Errorf(
				"kubernetes.mirror: %q carries a tag or digest; "+
					"a mirror is a repository, and kubernetes.version selects "+
					"which artefact is pulled from it", mirror))
		case !mirrorPattern.MatchString(mirror):
			problems = append(problems, fmt.Errorf(
				"kubernetes.mirror: %q is not a registry reference", mirror))
		}
	}

	// A mirror with nothing to pull from it is a setting that will never be
	// read. It is more likely to be half-finished configuration than intent,
	// and a node that says so beats one that ignores it.
	if c.Kubernetes.Mirror != "" && c.Kubernetes.Version == "" {
		problems = append(problems, errors.New(
			"kubernetes.mirror: set without kubernetes.version, so nothing "+
				"would be pulled from it; a node with no version runs the "+
				"floor version its image ships"))
	}

	return problems
}

func (c *Config) validateNetwork() []error {
	var problems []error

	for _, cidr := range []struct{ field, value string }{
		{"network.podCIDR", c.Network.PodCIDR},
		{"network.serviceCIDR", c.Network.ServiceCIDR},
	} {
		if cidr.value == "" {
			continue
		}

		if _, err := netip.ParsePrefix(cidr.value); err != nil {
			problems = append(problems,
				fmt.Errorf("%s: %q is not a valid CIDR", cidr.field, cidr.value))
		}
	}

	// Overlapping pod and service ranges produce a cluster that comes up and
	// then misroutes traffic in ways that are miserable to diagnose. Catching
	// it here costs nothing.
	pod, podErr := netip.ParsePrefix(c.Network.PodCIDR)
	svc, svcErr := netip.ParsePrefix(c.Network.ServiceCIDR)

	if podErr == nil && svcErr == nil {
		if pod.Overlaps(svc) {
			problems = append(problems, fmt.Errorf(
				"network: podCIDR %s overlaps serviceCIDR %s", pod, svc))
		}
	}

	switch {
	case c.Network.CNI == "" || validEnum(c.Network.CNI, CNI.Values):
	default:
		problems = append(problems,
			fmt.Errorf("network.cni: unknown value %q; use %s",
				c.Network.CNI, enumValues(CNI.Values)))
	}

	return problems
}

func (c *Config) validateStorage() []error {
	var problems []error

	switch {
	case c.Storage.Type == "" || validEnum(c.Storage.Type, StorageType.Values):
	default:
		problems = append(problems,
			fmt.Errorf("storage.type: unknown value %q; use %s",
				c.Storage.Type, enumValues(StorageType.Values)))
	}

	// SQLite cannot be shared between controllers. Accepting this combination
	// would produce a cluster that works until the second controller joins and
	// then fails in a way that looks like a networking problem.
	if c.Storage.Type == StorageSQLite && c.Role == RoleController {
		problems = append(problems, errors.New(
			"storage.type: sqlite cannot back a multi-controller cluster; use etcd, or role: single"))
	}

	return problems
}

func (c *Config) validateJoin() []error {
	var problems []error

	hasToken := c.Join.Token != ""
	hasSource := c.Join.TokenFrom != nil

	if hasToken && hasSource {
		problems = append(problems, errors.New(
			"join: set either token or tokenFrom, not both"))
	}

	// A worker with no way to authenticate cannot join anything. Failing here
	// is far kinder than a node that boots, looks healthy, and never appears in
	// the cluster.
	if c.Role == RoleWorker && !hasToken && !hasSource {
		problems = append(problems, errors.New(
			"join: required for role worker (set join.token or join.tokenFrom)"))
	}

	if c.Role == RoleSingle && (hasToken || hasSource) {
		problems = append(problems, errors.New(
			"join: meaningless for role single, which bootstraps its own cluster"))
	}

	if hasSource {
		problems = append(problems, c.Join.TokenFrom.validate("join.tokenFrom")...)
	}

	return problems
}

// validate checks a secret source, reporting problems against the field it was
// reached through. The field is passed in rather than assumed: the same type
// now backs join.tokenFrom, ha.authPassFrom and api.operatorCAFrom, and an
// error that names the wrong key sends an operator to the wrong line.
func (t *SecretSource) validate(field string) []error {
	var problems []error

	hasURL := t.URL != ""
	hasFile := t.File != ""

	switch {
	case hasURL && hasFile:
		problems = append(problems, fmt.Errorf(
			"%s: set either url or file, not both", field))
	case !hasURL && !hasFile:
		problems = append(problems, fmt.Errorf(
			"%s: set either url or file", field))
	}

	if hasURL {
		parsed, err := url.Parse(t.URL)
		switch {
		case err != nil:
			problems = append(problems,
				fmt.Errorf("%s.url: %q is not a valid URL", field, t.URL))
		case parsed.Scheme != "https":
			// A secret fetched over plain HTTP is a secret handed to anyone on
			// the path. There is no opt-out for this.
			problems = append(problems, fmt.Errorf(
				"%s.url: scheme must be https, got %q", field, parsed.Scheme))
		}
	}

	if hasFile && !strings.HasPrefix(t.File, "/") {
		problems = append(problems, fmt.Errorf(
			"%s.file: must be an absolute path, got %q", field, t.File))
	}

	if t.WaitFor != "" {
		switch d, err := time.ParseDuration(t.WaitFor); {
		case err != nil:
			problems = append(problems, fmt.Errorf(
				"%s.waitFor: %q is not a duration; use a form like 15m or 1h",
				field, t.WaitFor))
		case d < 0:
			problems = append(problems, fmt.Errorf(
				"%s.waitFor: %q is negative", field, t.WaitFor))
		case d > maxWaitFor:
			// A node stuck waiting is a node nobody is looking at. An hour is
			// already generous for "the first controller is still coming up".
			problems = append(problems, fmt.Errorf(
				"%s.waitFor: %q is longer than the %s maximum", field, t.WaitFor, maxWaitFor))
		}
	}

	return problems
}

// hostnamePattern is the RFC 1123 subset Kubernetes accepts for a node name.
var hostnamePattern = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

func (c *Config) validateNode() []error {
	var problems []error

	if name := c.Node.Name; name != "" {
		// Kubernetes lowercases node names, so an uppercase one here would
		// register as something other than what was written.
		switch {
		case len(name) > 63:
			problems = append(problems, fmt.Errorf(
				"node.name: %q is %d characters, the limit is 63", name, len(name)))
		case !hostnamePattern.MatchString(name):
			problems = append(problems, fmt.Errorf(
				"node.name: %q must be lowercase letters, digits and hyphens, "+
					"starting and ending with a letter or digit", name))
		}
	}

	for i, taint := range c.Node.Taints {
		if taint.Key == "" {
			problems = append(problems,
				fmt.Errorf("node.taints[%d].key: required", i))
		}

		switch {
		case validEnum(taint.Effect, TaintEffect.Values):
		case taint.Effect == "":
			problems = append(problems,
				fmt.Errorf("node.taints[%d].effect: required", i))
		default:
			problems = append(problems, fmt.Errorf(
				"node.taints[%d].effect: must be %s, got %q",
				i, enumValues(TaintEffect.Values), taint.Effect))
		}
	}

	return problems
}

// keepalivedAuthPassLimit is how many characters of a VRRP password keepalived
// actually uses. Longer values are silently truncated, which is how two
// controllers end up disagreeing about a password they both believe they set.
const keepalivedAuthPassLimit = 8

// maxWaitFor bounds how long a node will wait for a secret to appear.
const maxWaitFor = time.Hour

func (c *Config) validateHA() []error {
	if !c.HA.Enabled {
		// Configuring HA without enabling it is almost always a mistake worth
		// reporting: the operator wrote settings that do nothing.
		if c.HA.VirtualIP != "" || c.HA.AuthPass != "" || c.HA.AuthPassFrom != nil {
			return []error{errors.New(
				"ha: settings given but ha.enabled is false, so none of them take effect")}
		}

		return nil
	}

	var problems []error

	// Control plane load balancing elects a leader among controllers. With one
	// controller there is no election, and with a worker there is no control
	// plane to balance.
	switch c.Role {
	case RoleController, RoleControllerWorker:
	case RoleSingle:
		problems = append(problems, errors.New(
			"ha: role single cannot be highly available; it is one node by definition"))
	default:
		problems = append(problems, fmt.Errorf(
			"ha: only a controller can run control plane load balancing, but role is %q", c.Role))
	}

	if c.HA.VirtualIP == "" {
		problems = append(problems, errors.New("ha.virtualIP: required when ha is enabled"))
	} else if _, err := netip.ParsePrefix(c.HA.VirtualIP); err != nil {
		// The prefix length is not decoration: keepalived needs it to add the
		// address to the interface.
		problems = append(problems, fmt.Errorf(
			"ha.virtualIP: %q must be an address with a prefix length, such as 192.168.0.200/24",
			c.HA.VirtualIP))
	}

	// Zero means "unset": Corium omits the field and k0s assigns an ID starting
	// at 51. Saying "must be 1-255" would be wrong, since leaving it out is
	// both valid and the common case.
	if c.HA.VirtualRouterID < 0 || c.HA.VirtualRouterID > 255 {
		problems = append(problems, fmt.Errorf(
			"ha.virtualRouterID: %d is out of range; use 1-255, or omit it and "+
				"k0s assigns one starting at 51", c.HA.VirtualRouterID))
	}

	problems = append(problems, c.validateAuthPass()...)

	for i, peer := range c.HA.UnicastPeers {
		if _, err := netip.ParseAddr(peer); err != nil {
			problems = append(problems, fmt.Errorf(
				"ha.unicastPeers[%d]: %q is not an IP address", i, peer))
		}
	}

	// The virtual IP only helps if clients are told to use it and the API
	// server certificate covers it.
	if c.Cluster.Endpoint == "" {
		problems = append(problems, errors.New(
			"cluster.endpoint: required when ha is enabled; set it to the virtual IP so "+
				"clients and joining nodes use the address that survives a controller failing"))
	}

	return problems
}

func (c *Config) validateAuthPass() []error {
	hasInline := c.HA.AuthPass != ""
	hasSource := c.HA.AuthPassFrom != nil

	switch {
	case hasInline && hasSource:
		return []error{errors.New("ha: set either authPass or authPassFrom, not both")}
	case !hasInline && !hasSource:
		return []error{errors.New(
			"ha.authPass: required when ha is enabled; it must be identical on every controller")}
	}

	if hasSource {
		return c.HA.AuthPassFrom.validate("ha.authPassFrom")
	}

	if len(c.HA.AuthPass) > keepalivedAuthPassLimit {
		return []error{fmt.Errorf(
			"ha.authPass: keepalived uses only the first %d characters, and yours is %d long; "+
				"shorten it so every controller agrees on the same value",
			keepalivedAuthPassLimit, len(c.HA.AuthPass))}
	}

	return nil
}

// Validation of the blocks that claim disks: software RAID arrays and ZFS
// pools.

package config

import (
	"fmt"
	"regexp"
	"strings"
)

// raidNamePattern keeps an array name usable as a device node under /dev/md/.
var raidNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

// raidMinimumDevices is the smallest number of members each RAID level can be
// built from. mdadm will refuse anything below these, but it refuses at first
// boot on a machine nobody is watching, so catch it here instead.
var raidMinimumDevices = map[int]int{
	0:  2,
	1:  2,
	5:  3,
	6:  4,
	10: 4,
}

func (c *Config) validateRAID() []error {
	var problems []error

	// Two arrays sharing a name would collide on /dev/md/<name>, and a device
	// claimed twice would be pulled into whichever array is built first and
	// silently corrupt the other.
	seenNames := make(map[string]bool, len(c.RAID))
	seenDevices := make(map[string]string, len(c.RAID))

	for i, array := range c.RAID {
		field := fmt.Sprintf("raid[%d]", i)

		if array.Name == "" {
			problems = append(problems, fmt.Errorf("%s.name: required", field))
		} else {
			if !raidNamePattern.MatchString(array.Name) {
				problems = append(problems, fmt.Errorf(
					"%s.name: %q must be letters, digits, dashes or underscores",
					field, array.Name))
			}

			if seenNames[array.Name] {
				problems = append(problems, fmt.Errorf(
					"%s.name: %q is used by more than one array", field, array.Name))
			}

			seenNames[array.Name] = true
		}

		problems = append(problems, validateRAIDLevel(field, array)...)
		problems = append(problems, validateRAIDDevices(field, array, seenDevices)...)
		problems = append(problems, validateRAIDFilesystem(field, array)...)
	}

	return problems
}

func validateRAIDLevel(field string, array RAIDArray) []error {
	minimum, ok := raidMinimumDevices[array.Level]
	if !ok {
		return []error{fmt.Errorf(
			"%s.level: unsupported level %d; use 0, 1, 5, 6 or 10", field, array.Level)}
	}

	if len(array.Devices) < minimum {
		return []error{fmt.Errorf(
			"%s.devices: RAID %d needs at least %d devices, got %d",
			field, array.Level, minimum, len(array.Devices))}
	}

	// A spare cannot be rebuilt into a stripe, so mdadm takes it but it never
	// does anything. Say so rather than letting someone believe they have a
	// safety margin they do not have.
	if array.Level == 0 && len(array.Spares) > 0 {
		return []error{fmt.Errorf(
			"%s.spares: RAID 0 has no redundancy, so a spare can never be rebuilt into it", field)}
	}

	return nil
}

func validateRAIDDevices(field string, array RAIDArray, seen map[string]string) []error {
	var problems []error

	for _, device := range append(append([]string{}, array.Devices...), array.Spares...) {
		if !strings.HasPrefix(device, "/dev/") {
			problems = append(problems, fmt.Errorf(
				"%s.devices: %q must be an absolute device path under /dev", field, device))

			continue
		}

		if owner, taken := seen[device]; taken {
			problems = append(problems, fmt.Errorf(
				"%s.devices: %q is already claimed by %s", field, device, owner))

			continue
		}

		seen[device] = field
	}

	return problems
}

func validateRAIDFilesystem(field string, array RAIDArray) []error {
	var problems []error

	switch {
	case array.Filesystem == RAIDFilesystemNone:
		// An unformatted array cannot be mounted, and quietly ignoring the
		// mount point would leave someone waiting for a filesystem that is
		// never going to appear there.
		if array.MountPoint != "" {
			problems = append(problems, fmt.Errorf(
				"%s.mountPoint: set but filesystem is none, so there is nothing to mount", field))
		}
	case array.Filesystem == "" || validEnum(array.Filesystem, RAIDFilesystem.Values):
	default:
		problems = append(problems, fmt.Errorf(
			"%s.filesystem: unknown value %q; use %s",
			field, array.Filesystem, enumValues(RAIDFilesystem.Values)))
	}

	if array.MountPoint != "" && !strings.HasPrefix(array.MountPoint, "/") {
		problems = append(problems, fmt.Errorf(
			"%s.mountPoint: %q must be an absolute path", field, array.MountPoint))
	}

	return problems
}

// zfsPoolNamePattern keeps a pool name usable: zpool wants a name that starts
// with a letter, and Corium additionally keeps it to characters that will not
// need quoting on a command line.
var zfsPoolNamePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.:-]*$`)

// zfsDatasetNamePattern is the same idea for a dataset name relative to its
// pool, where a slash is allowed because it builds the dataset hierarchy.
var zfsDatasetNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:/-]*$`)

// zfsVdevMinimumDevices is the smallest number of devices each vdev type can be
// built from. zpool refuses fewer, but it refuses at first boot on a machine
// nobody is watching, so catch it here instead.
var zfsVdevMinimumDevices = map[ZFSVdevType]int{
	ZFSVdevStripe: 1,
	ZFSVdevMirror: 2,
	ZFSVdevRAIDZ1: 2,
	ZFSVdevRAIDZ2: 3,
	ZFSVdevRAIDZ3: 4,
}

func (c *Config) validateZFS() []error {
	var problems []error

	seenNames := make(map[string]bool, len(c.ZFS))

	// A device may belong to exactly one thing. Seed the map with everything
	// RAID already claimed, so a disk listed in both a pool and an array is
	// caught here rather than fought over at first boot, where whichever runs
	// first wins and corrupts the other.
	seenDevices := make(map[string]string)

	for i, array := range c.RAID {
		for _, device := range append(append([]string{}, array.Devices...), array.Spares...) {
			seenDevices[device] = fmt.Sprintf("raid[%d]", i)
		}
	}

	for i, pool := range c.ZFS {
		field := fmt.Sprintf("zfs[%d]", i)

		if pool.Name == "" {
			problems = append(problems, fmt.Errorf("%s.name: required", field))
		} else {
			if !zfsPoolNamePattern.MatchString(pool.Name) {
				problems = append(problems, fmt.Errorf(
					"%s.name: %q must start with a letter and use only letters, digits, or _.:-",
					field, pool.Name))
			}

			if seenNames[pool.Name] {
				problems = append(problems, fmt.Errorf(
					"%s.name: %q is used by more than one pool", field, pool.Name))
			}

			seenNames[pool.Name] = true
		}

		problems = append(problems, validateZFSVdevs(field, pool, seenDevices)...)
		problems = append(problems, validateZFSMountPoint(field+".mountPoint", pool.MountPoint)...)
		problems = append(problems, validateZFSDatasets(field, pool)...)
	}

	return problems
}

func validateZFSVdevs(field string, pool ZFSPool, seen map[string]string) []error {
	var problems []error

	if len(pool.Vdevs) == 0 {
		problems = append(problems, fmt.Errorf("%s.vdevs: at least one vdev is required", field))
	}

	for j, vdev := range pool.Vdevs {
		vfield := fmt.Sprintf("%s.vdevs[%d]", field, j)

		vdevType := vdev.Type
		if vdevType == "" {
			vdevType = ZFSVdevStripe
		}

		if minimum, ok := zfsVdevMinimumDevices[vdevType]; !ok {
			problems = append(problems, fmt.Errorf(
				"%s.type: unknown value %q; use %s",
				vfield, vdev.Type, enumValues(ZFSVdevType.Values)))
		} else if len(vdev.Devices) < minimum {
			problems = append(problems, fmt.Errorf(
				"%s.devices: a %s vdev needs at least %d devices, got %d",
				vfield, vdevType, minimum, len(vdev.Devices)))
		}

		for _, device := range vdev.Devices {
			if !strings.HasPrefix(device, "/dev/") {
				problems = append(problems, fmt.Errorf(
					"%s.devices: %q must be an absolute device path under /dev", vfield, device))

				continue
			}

			if owner, taken := seen[device]; taken {
				problems = append(problems, fmt.Errorf(
					"%s.devices: %q is already claimed by %s", vfield, device, owner))

				continue
			}

			seen[device] = vfield
		}
	}

	return problems
}

func validateZFSDatasets(field string, pool ZFSPool) []error {
	var problems []error

	seen := make(map[string]bool, len(pool.Datasets))

	for k, dataset := range pool.Datasets {
		dfield := fmt.Sprintf("%s.datasets[%d]", field, k)

		if dataset.Name == "" {
			problems = append(problems, fmt.Errorf("%s.name: required", dfield))
		} else {
			if !zfsDatasetNamePattern.MatchString(dataset.Name) {
				problems = append(problems, fmt.Errorf(
					"%s.name: %q must be a dataset name relative to the pool", dfield, dataset.Name))
			}

			if seen[dataset.Name] {
				problems = append(problems, fmt.Errorf(
					"%s.name: %q is declared more than once", dfield, dataset.Name))
			}

			seen[dataset.Name] = true
		}

		problems = append(problems, validateZFSMountPoint(dfield+".mountPoint", dataset.MountPoint)...)
	}

	return problems
}

// validateZFSMountPoint accepts an absolute path or ZFS's own special values,
// which is what distinguishes it from the RAID mount point: "none" and "legacy"
// are meaningful to ZFS and must not be rejected as non-absolute paths.
func validateZFSMountPoint(field, mountPoint string) []error {
	switch mountPoint {
	case "", "none", "legacy":
		return nil
	}

	if !strings.HasPrefix(mountPoint, "/") {
		return []error{fmt.Errorf(
			"%s: %q must be an absolute path, or \"none\" or \"legacy\"", field, mountPoint)}
	}

	return nil
}

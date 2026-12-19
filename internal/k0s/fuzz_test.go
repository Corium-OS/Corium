package k0s

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Corium-OS/Corium/internal/config"
)

// seedDocuments loads the corpus the rendering target starts from: what the
// repository already ships and CI already parses (#122). It mirrors the
// helper of the same name in internal/config; test files do not cross
// packages.
func seedDocuments(f *testing.F) {
	f.Add([]byte("role: single"))
	f.Add([]byte("role: worker\njoin:\n  token: join-token\n"))
	f.Add([]byte("corium:\n  role: single\n"))
	f.Add([]byte("role: single\nk0s:\n  patch:\n    spec:\n      api:\n        extraArgs:\n          audit-log-path: /var/log/a.log\n"))

	for _, dir := range []string{"../../docs/examples", "../../deploy/proxmox"} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			f.Fatalf("reading the seed corpus at %s: %v", dir, err)
		}

		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".yaml") {
				continue
			}

			data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
			if err != nil {
				f.Fatalf("reading a seed document: %v", err)
			}

			f.Add(data)
		}
	}
}

// FuzzRenderDeterministic holds the §7 property an HA cluster depends on:
// the same configuration renders the same bytes, every time. Two controllers
// of one cluster render the same document independently, and the VRRP
// password, router ID and virtual IP in the result are a shared agreement --
// a render that varies makes two nodes disagree about who owns the address.
func FuzzRenderDeterministic(f *testing.F) {
	seedDocuments(f)

	f.Fuzz(func(t *testing.T, data []byte) {
		cfg, err := config.Parse(data)
		if err != nil {
			return
		}

		// Rendering is for documents that got past validation; an invalid one
		// reaching Render is a caller's bug, not a rendering one.
		if cfg.Validate() != nil {
			return
		}

		first, err := Render(cfg)
		if err != nil {
			// A refusal is a deterministic outcome too: the same document
			// must get it every time, which the second render checks.
			_, secondErr := Render(cfg)

			if secondErr == nil || secondErr.Error() != err.Error() {
				t.Errorf("Render() is not deterministic: first = %v, second = %v", err, secondErr)
			}

			return
		}

		second, err := Render(cfg)
		if err != nil {
			t.Fatalf("the second Render() failed where the first succeeded: %v", err)
		}

		if !bytes.Equal(first, second) {
			t.Errorf("the same configuration rendered two different documents:\n--- first ---\n%s\n--- second ---\n%s", first, second)
		}
	})
}

// k0sLockTag finds the k0s release tags build/k0s.lock pins, so the version
// parser's seed corpus starts from the tags the repository actually runs.
var k0sLockTag = regexp.MustCompile(`v\d+\.\d+\.\d+\+k0s\.\d+`)

// FuzzParseVersion covers the strings that gate the ADR 10 and ADR 12 skew
// rules. A version that parses must keep its identity: the tag as written,
// a minor line that is a function of the parsed fields, and a SameMinor that
// answers the same in both directions.
func FuzzParseVersion(f *testing.F) {
	f.Add("v1.36.4+k0s.1")
	f.Add("v1.36.4+k0s.0")
	f.Add("1.36.4")
	f.Add("v1.36+k0s.1")
	f.Add("vv1.36.4+k0s.1")
	f.Add("v1.36.4+k0s.1 ")
	f.Add("")

	lock, err := os.ReadFile("../../build/k0s.lock")
	if err != nil {
		f.Fatalf("reading the pinned versions: %v", err)
	}

	for _, tag := range k0sLockTag.FindAllString(string(lock), -1) {
		f.Add(tag)
	}

	f.Fuzz(func(t *testing.T, s string) {
		version, err := ParseVersion(s)
		if err != nil {
			return
		}

		// The tag as written is the identity; reassembling it from the fields
		// is what String is explicitly there not to do.
		if version.String() != s {
			t.Errorf("String() = %q, want the tag as written: %q", version.String(), s)
		}

		// Parsing is stable, or two nodes reading one tag disagree.
		again, err := ParseVersion(s)
		if err != nil {
			t.Fatalf("the second ParseVersion(%q) failed where the first succeeded: %v", s, err)
		}

		if again != version {
			t.Errorf("ParseVersion(%q) is not stable: %+v, then %+v", s, version, again)
		}

		// The minor line follows from the fields, and SameMinor agrees in
		// both directions.
		if version.MinorLine() != again.MinorLine() {
			t.Errorf("MinorLine() is not stable for %q", s)
		}

		if version.SameMinor(again) != again.SameMinor(version) {
			t.Errorf("SameMinor is not symmetric for %q", s)
		}
	})
}

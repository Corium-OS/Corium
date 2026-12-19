package config

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// seedDocuments loads the corpus every fuzz target that reads a document
// starts from: what the repository already ships and CI already parses, plus
// the smallest documents in each shape Parse accepts. What operators actually
// write is the input worth exploring first (#122).
func seedDocuments(f *testing.F) {
	f.Add([]byte("role: single"))
	f.Add([]byte("role: worker\njoin:\n  token: join-token\n"))
	f.Add([]byte("corium:\n  role: single\n"))
	f.Add([]byte("#cloud-config\ncorium:\n  role: controller\n"))
	f.Add([]byte("corium:\n"))
	f.Add([]byte("not a mapping"))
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

// FuzzParse holds the contract the whole agent rests on: whatever a document
// says, parsing it either refuses or yields a configuration that validates
// without panicking and records back to the same configuration.
//
// A panic here is a node that never boots with a Go stack trace in its
// journal, which is the opposite of failing loudly and early; and a document
// that does not survive the round trip is one the node cannot diff its next
// apply against, because the baseline and the proposal stop being written in
// the same language.
func FuzzParse(f *testing.F) {
	seedDocuments(f)

	f.Fuzz(func(t *testing.T, data []byte) {
		cfg, err := Parse(data)
		if err != nil {
			return
		}

		// Validation reports problems; it must not become one.
		_ = cfg.Validate()

		document, err := cfg.Document()
		if err != nil {
			// A document carrying what YAML cannot re-render -- a NaN in a
			// passthrough value -- is refused here, and every caller of
			// Document handles the refusal. Not a crasher.
			return
		}

		roundTripped, err := Parse(document)
		if err != nil {
			t.Fatalf("Document() produced something Parse refuses: %v\n--- document ---\n%s", err, document)
		}

		// Defaults are idempotent, so the recorded form and a fresh parse
		// agree on equal terms. If they do not, the node's recorded baseline
		// and the document it diffs against have quietly diverged.
		if !reflect.DeepEqual(cfg, roundTripped) {
			t.Errorf("the round trip changed the configuration:\n--- parsed ---\n%+v\n--- re-parsed ---\n%+v\n--- document ---\n%s",
				cfg, roundTripped, document)
		}
	})
}

// FuzzParseOperatorCA covers the trust anchor arriving over the wire: the
// enrolment body is the one input a stranger can put a certificate into
// before proving anything. The property is the bare one -- no panic on
// arbitrary PEM or DER -- because the semantics (exactly one CA block, no
// private keys, not expired) are ParseOperatorCA's own tests.
func FuzzParseOperatorCA(f *testing.F) {
	// A real, generated CA in the seeds: the success path must be explored,
	// not just the refusals.
	f.Add(testCA(f))
	f.Add([]byte("-----BEGIN CERTIFICATE-----\nAAAAAAAA\n-----END CERTIFICATE-----\n"))
	f.Add([]byte("-----BEGIN PRIVATE KEY-----\nAAAAAAAA\n-----END PRIVATE KEY-----\n"))
	f.Add([]byte("-----BEGIN CERTIFICATE-----\nAAAAAAAA\n-----END CERTIFICATE-----\n-----BEGIN CERTIFICATE-----\nAAAAAAAA\n-----END CERTIFICATE-----\n"))
	f.Add([]byte("not pem at all"))
	f.Add([]byte{})

	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = ParseOperatorCA(data)
	})
}

// testCA mints a minimal CA certificate as fuzz seed material. Fuzz seeds
// run on every `go test`, so it is ECDSA: minting one costs microseconds
// rather than the tens of milliseconds an RSA key does.
func testCA(t testing.TB) []byte {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generating a key: %v", err)
	}

	template := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "fuzz"},
		IsCA:         true,
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageCertSign,
	}

	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("creating the certificate: %v", err)
	}

	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

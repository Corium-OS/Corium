package cctl

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/Corium-OS/Corium/internal/api"
)

// mintTestPair writes an operator CA and one client certificate into a store
// with exactly the validity asked for -- dates no real command would issue,
// which is the point -- and returns what a handshake or a warning needs.
func mintTestPair(
	t *testing.T, store *Store, role api.Role,
	caNotAfter, clientNotBefore, clientNotAfter time.Time,
) (*x509.Certificate, *x509.Certificate, *ecdsa.PrivateKey) {
	t.Helper()

	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generating the CA key: %v", err)
	}

	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test operator CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              caNotAfter,
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
	}

	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("creating the CA certificate: %v", err)
	}

	if err := store.Write(CACertFile,
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}), 0o644); err != nil {
		t.Fatalf("writing the CA certificate: %v", err)
	}

	ca, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatalf("parsing the CA certificate: %v", err)
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generating the client key: %v", err)
	}

	clientTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject: pkix.Name{
			CommonName:   "test operator",
			Organization: []string{string(role)},
		},
		NotBefore:   clientNotBefore,
		NotAfter:    clientNotAfter,
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}

	clientDER, err := x509.CreateCertificate(rand.Reader, clientTemplate, ca, &key.PublicKey, caKey)
	if err != nil {
		t.Fatalf("signing the client certificate: %v", err)
	}

	if err := store.Write(ClientCertFile,
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: clientDER}), 0o644); err != nil {
		t.Fatalf("writing the client certificate: %v", err)
	}

	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatalf("marshalling the client key: %v", err)
	}

	if err := store.Write(ClientKeyFile,
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatalf("writing the client key: %v", err)
	}

	leaf, err := x509.ParseCertificate(clientDER)
	if err != nil {
		t.Fatalf("parsing the client certificate: %v", err)
	}

	return ca, leaf, key
}

// TestClientCertificateRefusesAnExpiredPair holds the refusal to the shape
// the issue asks for: the expiry date and the command that replaces the
// certificate, before anything is dialled.
func TestClientCertificateRefusesAnExpiredPair(t *testing.T) {
	t.Parallel()

	now := time.Now()
	store := NewStore(t.TempDir())
	mintTestPair(t, store, api.RoleAdmin,
		now.Add(10*365*24*time.Hour), now.Add(-48*time.Hour), now.Add(-24*time.Hour))

	_, err := ClientCertificate(store)
	if err == nil {
		t.Fatal("ClientCertificate() accepted an expired pair")
	}

	if !strings.Contains(err.Error(), "expired on") {
		t.Errorf("the error does not name the expiry: %v", err)
	}

	if !strings.Contains(err.Error(), "`cctl pki issue --role admin`") {
		t.Errorf("the error does not name the command with the certificate's own role: %v", err)
	}
}

// TestClientCertificateAcceptsAValidPair pins that the new check does not
// start refusing the certificates it was added to protect.
func TestClientCertificateAcceptsAValidPair(t *testing.T) {
	t.Parallel()

	now := time.Now()
	store := NewStore(t.TempDir())
	mintTestPair(t, store, api.RoleAdmin,
		now.Add(10*365*24*time.Hour), now.Add(-time.Hour), now.Add(90*24*time.Hour))

	certificates, err := ClientCertificate(store)
	if err != nil {
		t.Fatalf("ClientCertificate() error = %v", err)
	}

	if len(certificates) != 1 {
		t.Errorf("certificates = %d, want 1", len(certificates))
	}
}

// TestExpiryWarnings walks the states a directory can be in: fresh, within the
// window, deliberately short, run by a CA that is itself getting old, expired,
// and empty.
func TestExpiryWarnings(t *testing.T) {
	t.Parallel()

	year := 365 * 24 * time.Hour

	tests := []struct {
		name     string
		role     api.Role
		ca       time.Duration // until the CA expires
		notAfter time.Duration // until the client certificate expires
		life     time.Duration // the client certificate's whole life
		want     []string      // substrings, in order
	}{
		{
			name:     "fresh",
			role:     api.RoleAdmin,
			ca:       10 * year,
			notAfter: 90 * 24 * time.Hour,
			life:     90 * 24 * time.Hour,
		},
		{
			name:     "within the fortnight",
			role:     api.RoleOperator,
			ca:       10 * year,
			notAfter: 5 * 24 * time.Hour,
			life:     90 * 24 * time.Hour,
			want:     []string{"expires on", "--role operator"},
		},
		{
			name:     "a short certificate does not warn at half its life",
			role:     api.RoleAdmin,
			ca:       10 * year,
			notAfter: time.Hour,
			life:     2 * time.Hour,
		},
		{
			name:     "a short certificate warns in its last sixth",
			role:     api.RoleAdmin,
			ca:       10 * year,
			notAfter: 10 * time.Minute,
			life:     2 * time.Hour,
			want:     []string{"expires on"},
		},
		{
			name:     "the CA within a year",
			role:     api.RoleAdmin,
			ca:       6 * 30 * 24 * time.Hour,
			notAfter: 90 * 24 * time.Hour,
			life:     90 * 24 * time.Hour,
			want:     []string{"operator CA expires on"},
		},
		{
			name:     "expired is refused, not warned",
			role:     api.RoleAdmin,
			ca:       10 * year,
			notAfter: -24 * time.Hour,
			life:     90 * 24 * time.Hour,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			now := time.Now()
			store := NewStore(t.TempDir())
			mintTestPair(t, store, test.role,
				now.Add(test.ca), now.Add(test.notAfter-test.life), now.Add(test.notAfter))

			warnings := ExpiryWarnings(store, now)
			if want := len(test.want); want == 0 {
				if len(warnings) != 0 {
					t.Fatalf("ExpiryWarnings() = %q, want none", warnings)
				}

				return
			}

			if len(warnings) != 1 {
				t.Fatalf("ExpiryWarnings() = %q, want one warning", warnings)
			}

			for _, want := range test.want {
				if !strings.Contains(warnings[0], want) {
					t.Errorf("warning = %q, want it to contain %q", warnings[0], want)
				}
			}
		})
	}
}

// TestExpiryWarningsIsSilentOnAnEmptyDirectory pins the state before any
// credential exists: enrolment happens with none, and it must not look like a
// failure.
func TestExpiryWarningsIsSilentOnAnEmptyDirectory(t *testing.T) {
	t.Parallel()

	if warnings := ExpiryWarnings(NewStore(t.TempDir()), time.Now()); len(warnings) != 0 {
		t.Errorf("ExpiryWarnings() = %q, want none", warnings)
	}
}

// TestReachExplainsAnExpiredCertificate drives a real TLS 1.3 handshake with
// an expired client certificate, the way a node would refuse one -- which
// answers, rather than assumes, what the alert on the wire says (#119). The
// certificate is refused before dialling these days, but a client built while
// its certificate was valid, like the dashboard, dials across the moment of
// expiry.
func TestReachExplainsAnExpiredCertificate(t *testing.T) {
	t.Parallel()

	now := time.Now()
	store := NewStore(t.TempDir())
	ca, leaf, key := mintTestPair(t, store, api.RoleAdmin,
		now.Add(10*365*24*time.Hour), now.Add(-48*time.Hour), now.Add(-24*time.Hour))

	// The node's side: a self-signed serving certificate, and the operator's
	// CA as the only one a client certificate will be accepted under.
	serverKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generating the server key: %v", err)
	}

	serverTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(3),
		Subject:      pkix.Name{CommonName: "node"},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(10 * 365 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}

	serverDER, err := x509.CreateCertificate(
		rand.Reader, serverTemplate, serverTemplate, &serverKey.PublicKey, serverKey)
	if err != nil {
		t.Fatalf("creating the server certificate: %v", err)
	}

	authorities := x509.NewCertPool()
	authorities.AddCert(ca)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listening: %v", err)
	}

	defer func() { _ = listener.Close() }()

	// The server's judgement of the expired certificate is what the client
	// reads next; the channel keeps the goroutine from outliving the test.
	served := make(chan error, 1)

	go func() {
		connection, err := listener.Accept()
		if err != nil {
			served <- err

			return
		}

		defer func() { _ = connection.Close() }()

		served <- tls.Server(connection, &tls.Config{
			MinVersion:   tls.VersionTLS13,
			Certificates: []tls.Certificate{{Certificate: [][]byte{serverDER}, PrivateKey: serverKey}},
			ClientAuth:   tls.RequireAndVerifyClientCert,
			ClientCAs:    authorities,
		}).Handshake()
	}()

	connection, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatalf("dialling the listener: %v", err)
	}

	defer func() { _ = connection.Close() }()

	if err := connection.SetDeadline(now.Add(30 * time.Second)); err != nil {
		t.Fatalf("setting a deadline: %v", err)
	}

	client := tls.Client(connection, &tls.Config{
		MinVersion:         tls.VersionTLS13,
		InsecureSkipVerify: true, //nolint:gosec // pinned like the real client, and the node is not under test
		Certificates:       []tls.Certificate{{Certificate: [][]byte{leaf.Raw}, PrivateKey: key}},
	})

	// A TLS 1.3 client finishes its handshake before the server has judged
	// the certificate, so the refusal surfaces on the next exchange.
	err = client.Handshake()
	if err == nil {
		_, err = client.Write([]byte("x"))

		if err == nil {
			_, err = client.Read(make([]byte, 1))
		}
	}

	if err == nil {
		t.Fatal("the handshake with an expired certificate succeeded")
	}

	if !strings.Contains(err.Error(), "expired certificate") {
		t.Errorf("the alert on the wire = %q, want the specific `expired certificate`", err)
	}

	explained := (&Client{offered: true}).reach(err)
	if !strings.Contains(explained.Error(), "has expired") ||
		!strings.Contains(explained.Error(), "`cctl pki issue`") {
		t.Errorf("reach() = %q, want the expiry explained with its fix", explained)
	}

	if serveErr := <-served; serveErr == nil {
		t.Error("the server accepted an expired certificate")
	}
}

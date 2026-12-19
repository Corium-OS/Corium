package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Corium-OS/Corium/internal/nodeinfo"
)

// FuzzEnrolBody covers the one route a stranger reaches before proving
// anything: POST /v1/enroll, unauthenticated, size-capped but unexercised
// inside the cap. The harness serves the real handler against a real store
// and a real enroller -- a fake would fuzz the fake -- and asserts the two
// properties that make the route safe to expose (#122):
//
//   - every body gets an answer in the 2xx or 4xx range, never a panic and
//     never a 5xx, which on this route would mean the node tripped over
//     itself rather than over the claimant;
//   - the node ends enrolled exactly when it said so -- a claim that failed
//     must have claimed nothing.
func FuzzEnrolBody(f *testing.F) {
	// The shape cctl sends, and the shapes an operator's tooling mistypes.
	f.Add([]byte(`{"code":"fuzz-code","operatorCA":"-----BEGIN CERTIFICATE-----\nAAAAAAAA\n-----END CERTIFICATE-----\n"}`))
	f.Add([]byte(`{"code":"wrong","operatorCA":"x"}`))
	f.Add([]byte(`{"code":"","operatorCA":""}`))
	f.Add([]byte(`{"document":"role: single"}`))
	f.Add([]byte(`{"acknowledge":true}`))
	f.Add([]byte(`{}`))
	f.Add([]byte(`null`))
	f.Add([]byte(`not json`))
	f.Add([]byte{})

	f.Fuzz(func(t *testing.T, body []byte) {
		dir := t.TempDir()

		store := NewStore(filepath.Join(dir, "store"))

		enroller := &Enroller{
			store:   store,
			how:     RequirePairingCode,
			session: session{dir: SessionDir(filepath.Join(dir, "session"))},
			// The raw form codeMatches compares against: a typed "fuzz-code"
			// or "FUZZCODE" normalises to it.
			code:         "fuzzcode",
			attemptsLeft: maxAttempts,
		}

		server := &Server{
			store:       store,
			enroller:    enroller,
			restart:     make(chan struct{}),
			inspector:   &nodeinfo.Inspector{Root: dir},
			configPath:  filepath.Join(dir, "config.yaml"),
			appliedPath: filepath.Join(dir, "applied.yaml"),
		}

		request := httptest.NewRequest(http.MethodPost, "/v1/enroll", bytes.NewReader(body))
		recorder := httptest.NewRecorder()

		// Through the real handler, not the network stack: TLS is not what is
		// being fuzzed, and the mux's other routes are not this input's
		// business.
		server.handleEnrol(recorder, request)

		if code := recorder.Code; code/100 != 2 && code/100 != 4 {
			t.Errorf("status %d on a body the route should answer in the 2xx or 4xx range", code)
		}

		enrolled, err := store.Enrolled()
		if err != nil {
			t.Fatalf("Enrolled() error = %v", err)
		}

		// Claimed exactly when reported: a refusal that had claimed anyway
		// would hand the node to whoever tripped the refusal.
		if enrolled != (recorder.Code == http.StatusOK) {
			t.Errorf("the node is enrolled=%v after answering %d; a claim succeeds with the node or not at all",
				enrolled, recorder.Code)
		}

		// And a claim that succeeded must have left the session behind: the
		// pairing code's one job is over, and a code that outlives it is a
		// door that reopens on its own.
		if enrolled {
			if _, err := os.Stat(server.enroller.session.path()); err == nil {
				t.Error("the pairing code survived a successful enrolment")
			}
		}
	})
}

package signaling

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"connect.local/api/src/accounts"
	"github.com/google/uuid"
)

type alertFixture struct {
	s         *Service
	a, b      *peer
	id, proof string
	callee    accounts.Profile
}

// Optional local HTTP contract check. It uses synthetic in-memory participants;
// no account, Postman workspace or deployed service is accessed.
func TestPostmanAlertReceipt(t *testing.T) {
	binary := os.Getenv("CONNECT_TEST_POSTMAN_BINARY")
	if binary == "" {
		t.Skip("optional local Postman HTTP check")
	}
	f := newAlertFixture(t)
	mux := http.NewServeMux()
	f.s.RegisterRoutes(mux)
	server := httptest.NewServer(mux)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "request", "POST", server.URL+"/v1/calls/"+f.id+"/alerted", "-H", "Authorization: CallReceipt "+f.proof, "--timeout", "5000", "--redirects-ignore", "--script-post-request", "pm.test('presentation confirmed', () => pm.response.to.have.status(204));", "--response-only")
	// Discard client output: request-debug modes must never disclose a receipt.
	if cmd.Run() != nil {
		t.Fatal("local Postman receipt request failed; output withheld")
	}
	f.s.mu.Lock()
	confirmed := f.s.calls[f.id].alerted
	f.s.mu.Unlock()
	if !confirmed {
		t.Fatal("HTTP client did not confirm presentation")
	}
}

func newAlertFixture(t *testing.T) alertFixture {
	t.Helper()
	s := New(nil, true)
	t.Cleanup(s.Close)
	now := time.Now()
	callee := accounts.Profile{AccountID: uuid.NewString(), CIDN: "9876543210", Username: "bob"}
	a, _ := s.joinWithFeatures(accounts.Profile{AccountID: uuid.NewString(), CIDN: "0123456789", Username: "alice"}, tokenTag(accounts.RandomValue()), now, signalingFeatures{alertReceipts: true})
	b, _ := s.joinWithFeatures(callee, tokenTag(accounts.RandomValue()), now, signalingFeatures{alertReceipts: true})
	<-a.out
	<-b.out
	s.SetAlertSessionVerifier(func(_ context.Context, digest []byte) (accounts.Profile, error) {
		if !bytes.Equal(digest, b.sessionTag[:]) {
			t.Error("receipt checked the wrong session")
		}
		return callee, nil
	})
	s.command(a, Command{Type: "invite", RequestID: uuid.NewString(), ToCIDN: callee.CIDN}, now)
	out, in := <-a.out, <-b.out
	<-a.out
	if out.Call.Alerted == nil || *out.Call.Alerted || out.Call.AlertToken != "" || in.Call.AlertToken == "" {
		t.Fatal("invitation fabricated presentation or disclosed the callee receipt")
	}
	return alertFixture{s, a, b, in.Call.ID, in.Call.AlertToken, callee}
}
func (f alertFixture) request(t *testing.T, proof string) int {
	t.Helper()
	mux := http.NewServeMux()
	f.s.RegisterRoutes(mux)
	r := httptest.NewRequest(http.MethodPost, "http://localhost/v1/calls/"+f.id+"/alerted", nil)
	r.RemoteAddr = "127.0.0.1:1234"
	r.Header.Set("Authorization", "CallReceipt "+proof)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Error("receipt response may be cached")
	}
	return w.Code
}
func TestAlertReceiptRequiresPresentationProofAndIsIdempotent(t *testing.T) {
	f := newAlertFixture(t)
	deadline := f.s.calls[f.id].deadline
	if f.request(t, accounts.RandomValue()) != 404 {
		t.Fatal("wrong proof accepted")
	}
	legacy := *f.b
	legacy.alertReceipts = false
	if v := f.s.snapshot(f.s.calls[f.id], &legacy); v.Alerted != nil || v.AlertToken != "" {
		t.Fatal("legacy snapshot shape changed")
	}
	if f.request(t, f.proof) != 204 {
		t.Fatal("valid presentation not confirmed")
	}
	for _, p := range []*peer{f.a, f.b} {
		v := <-p.out
		if v.Call == nil || v.Call.Alerted == nil || !*v.Call.Alerted || v.Call.Version != 2 || v.Call.State != "ringing" || v.Call.AlertToken != "" || v.Call.DeadlineAt != deadline {
			t.Fatal("wrong confirmation transition")
		}
	}
	if f.request(t, f.proof) != 204 || len(f.a.out) != 0 || len(f.b.out) != 0 {
		t.Fatal("duplicate receipt repeated a transition")
	}
	if f.s.calls[f.id].state != "ringing" {
		t.Fatal("receipt accepted or connected the call")
	}
}
func TestAlertReceiptFailsClosedOnRevocationAndUnavailability(t *testing.T) {
	for _, revoked := range []bool{false, true} {
		t.Run(map[bool]string{false: "unavailable", true: "revoked"}[revoked], func(t *testing.T) {
			f := newAlertFixture(t)
			f.s.SetAlertSessionVerifier(func(context.Context, []byte) (accounts.Profile, error) {
				if revoked {
					return accounts.Profile{}, accounts.ErrUnauthorized
				}
				return accounts.Profile{}, accounts.ErrUnavailable
			})
			want := 503
			if revoked {
				want = 410
			}
			if f.request(t, f.proof) != want || f.s.calls[f.id].alerted {
				t.Fatal("unverified receipt changed alert state")
			}
			if revoked && f.s.calls[f.id].state != "ended" {
				t.Fatal("revoked session retained the call")
			}
		})
	}
}
func TestAlertReceiptCannotResurrectCancelledOrExpiredCall(t *testing.T) {
	for _, expired := range []bool{false, true} {
		t.Run(map[bool]string{false: "cancelled", true: "expired"}[expired], func(t *testing.T) {
			f := newAlertFixture(t)
			if expired {
				f.s.calls[f.id].alertDeadline = time.Now().Add(-time.Second)
			} else {
				f.s.command(f.a, Command{Type: "cancel", RequestID: uuid.NewString(), CallID: f.id}, time.Now())
			}
			if f.request(t, f.proof) != 410 || f.s.calls[f.id].alerted {
				t.Fatal("late receipt resurrected alerting")
			}
		})
	}
}
func TestAlertReceiptRechecksCallAfterSessionLookup(t *testing.T) {
	f := newAlertFixture(t)
	f.s.SetAlertSessionVerifier(func(context.Context, []byte) (accounts.Profile, error) {
		f.s.command(f.a, Command{Type: "cancel", RequestID: uuid.NewString(), CallID: f.id}, time.Now())
		return f.callee, nil
	})
	if f.request(t, f.proof) != 410 || f.s.calls[f.id].alerted {
		t.Fatal("receipt raced a cancellation")
	}
}
func TestAlertReceiptRejectsBodiesQueriesOriginsAndNonHTTPS(t *testing.T) {
	f := newAlertFixture(t)
	mux := http.NewServeMux()
	f.s.RegisterRoutes(mux)
	for _, kind := range []string{"body", "query", "origin", "insecure", "method", "account_bearer"} {
		t.Run(kind, func(t *testing.T) {
			url := "http://localhost/v1/calls/" + f.id + "/alerted"
			method := "POST"
			body := ""
			if kind == "query" {
				url += "?receipt=not-permitted"
			}
			if kind == "method" {
				method = "GET"
			}
			if kind == "body" {
				body = "{}"
			}
			r := httptest.NewRequest(method, url, strings.NewReader(body))
			r.RemoteAddr = "127.0.0.1:1234"
			r.Header.Set("Authorization", "CallReceipt "+f.proof)
			if kind == "origin" {
				r.Header.Set("Origin", "https://untrusted.invalid")
			}
			if kind == "insecure" {
				r.RemoteAddr = "198.51.100.1:1234"
			}
			if kind == "account_bearer" {
				r.Header.Set("Authorization", "Bearer "+f.proof)
			}
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)
			if w.Code < 400 || f.s.calls[f.id].alerted {
				t.Fatal("malformed receipt accepted")
			}
		})
	}
}

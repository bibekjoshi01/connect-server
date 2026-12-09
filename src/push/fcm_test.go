package push

import (
	"connect.local/api/src/accounts"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"golang.org/x/oauth2"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFCMRequestContainsOnlyBoundedWakeupMetadata(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Fatal("invalid push request")
		}
		message := body["message"].(map[string]any)
		data := message["data"].(map[string]any)
		if data["kind"] != "incoming_call" || len(data) != 4 || data["alert_token"] != "synthetic-presentation-proof" {
			t.Fatal("wrong push fields")
		}
		if _, exists := data["cidn"]; exists {
			t.Fatal("caller CIDN exposed to provider")
		}
		if _, exists := data["username"]; exists {
			t.Fatal("caller username exposed to provider")
		}
		android := message["android"].(map[string]any)
		if android["priority"] != "high" {
			t.Fatal("not time-sensitive")
		}
		if strings.Contains(r.URL.String(), "synthetic-address") {
			t.Fatal("push address in URL")
		}
		w.WriteHeader(200)
	}))
	defer server.Close()
	s := &Sender{client: server.Client(), endpoint: server.URL}
	if s.Send(context.Background(), accounts.PushTarget{Address: "synthetic-address"}, "test-call", accounts.Profile{CIDN: "0123456789", Username: "alice"}, time.Now().Add(time.Minute), false, "synthetic-presentation-proof") != nil {
		t.Fatal("push request failed")
	}
}

func TestCancellationUsesNormalPriorityAndNeverCarriesProof(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Message struct {
				Data    map[string]string `json:"data"`
				Android struct {
					Priority string `json:"priority"`
				} `json:"android"`
			} `json:"message"`
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || body.Message.Android.Priority != "normal" || body.Message.Data["kind"] != "call_ended" || body.Message.Data["alert_token"] != "" {
			t.Error("silent cancellation consumed high-priority delivery or exposed proof")
		}
		w.WriteHeader(200)
	}))
	defer server.Close()
	s := &Sender{client: server.Client(), endpoint: server.URL}
	if s.Send(context.Background(), accounts.PushTarget{}, "id", accounts.Profile{}, time.Now().Add(30*time.Second), true, "must-not-send") != nil {
		t.Fatal("send cancellation")
	}
}

func TestProviderOutcomesAreFixedAndPrivate(t *testing.T) {
	for _, tc := range []struct {
		status int
		code   string
		want   Result
	}{
		{200, "", Accepted}, {401, "", CredentialsFailure}, {403, "", PermissionDenied},
		{429, "", RateLimited}, {503, "", ProviderFailure}, {400, "", RequestRejected},
		{404, "UNREGISTERED", RegistrationExpired}, {403, "SENDER_ID_MISMATCH", SenderMismatch},
	} {
		t.Run(tc.want.String(), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": "private-token-secret", "details": []any{map[string]string{"@type": "type.googleapis.com/google.firebase.fcm.v1.FcmError", "errorCode": tc.code}}}})
			}))
			defer server.Close()
			result := Result(-1)
			s := &Sender{client: server.Client(), endpoint: server.URL, ObserveResult: func(r Result) { result = r }}
			err := s.Send(context.Background(), accounts.PushTarget{}, "id", accounts.Profile{}, time.Now().Add(30*time.Second), false, "")
			if result != tc.want || (err != nil && err != ErrUnavailable) {
				t.Fatal("unsafe or incorrect provider classification")
			}
		})
	}
}
func TestPushErrorNeverReturnsRemoteData(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "private-token-secret", 503) }))
	defer server.Close()
	s := &Sender{client: server.Client(), endpoint: server.URL}
	err := s.Send(context.Background(), accounts.PushTarget{Address: "synthetic-address"}, "id", accounts.Profile{}, time.Now().Add(3*time.Second), false, "")
	if err != ErrUnavailable {
		t.Fatal("unsanitized push error")
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCredentialRefreshHasItsOwnDeadline(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]string{"type": "service_account", "client_email": "synthetic@example.invalid", "private_key": string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})), "token_uri": "https://oauth2.googleapis.com/token"})
	file := filepath.Join(t.TempDir(), "synthetic-credentials.json")
	if os.WriteFile(file, raw, 0600) != nil {
		t.Fatal("write synthetic credentials")
	}
	calls := 0
	client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "oauth2.googleapis.com" {
			t.Fatal("unexpected OAuth destination")
		}
		deadline, ok := r.Context().Deadline()
		if !ok || time.Until(deadline) > 2500*time.Millisecond {
			t.Fatal("unbounded OAuth refresh")
		}
		return &http.Response{StatusCode: 503, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("synthetic-unavailable"))}, nil
	})}
	ctx := context.WithValue(context.Background(), oauth2.HTTPClient, client)
	sender, err := New(ctx, "synthetic-project", file)
	if err != nil {
		t.Fatal("initialize synthetic sender")
	}
	result := Result(-1)
	sender.ObserveResult = func(r Result) { result = r }
	if sender.Send(ctx, accounts.PushTarget{Address: "synthetic-device-token"}, "id", accounts.Profile{}, time.Now().Add(30*time.Second), false, "") != ErrUnavailable || calls != 1 {
		t.Fatal("OAuth failure did not fail safely")
	}
	if result != CredentialsFailure {
		t.Fatal("credential failure was not classified safely")
	}
}

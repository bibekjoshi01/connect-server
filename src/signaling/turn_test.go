package signaling

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestMediaReadyAddsExpiringTURNCredentialsOnlyForUpdatedPeers(t *testing.T) {
	service := New(nil, false)
	const secret = "fixture-only-32-bytes-or-more-long"
	service.SetTURN("turn.example:3478", secret)
	now := time.Unix(1700000000, 0)
	if got := string(service.mediaReady(false, now)); got != `{"type":"ready"}` {
		t.Fatal("changed the original ready")
	}
	var ready struct {
		Type string
		ICE  map[string]string
	}
	if err := json.Unmarshal(service.mediaReady(true, now), &ready); err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha1.New, []byte(secret))
	_, _ = mac.Write([]byte(ready.ICE["username"]))
	if ready.Type != "ready" || ready.ICE["turn"] != "turn:turn.example:3478?transport=udp" ||
		!strings.HasPrefix(ready.ICE["username"], "1700015000:") ||
		ready.ICE["credential"] != base64.StdEncoding.EncodeToString(mac.Sum(nil)) {
		t.Fatal("unexpected TURN credentials")
	}
}

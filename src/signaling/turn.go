package signaling

import (
	"crypto/hmac"
	"crypto/sha1" // TURN REST credentials use HMAC-SHA1 as defined by coturn.
	"encoding/base64"
	"encoding/json"
	"strconv"
	"time"

	"github.com/google/uuid"
)

// SetTURN configures the optional relay before starting the HTTP service.
func (s *Service) SetTURN(server, secret string) {
	s.turnServer, s.turnSecret = server, secret
}

func (s *Service) mediaReady(udp bool, now time.Time) []byte {
	if !udp || s.turnServer == "" || s.turnSecret == "" {
		return []byte(`{"type":"ready"}`)
	}
	// Coturn verifies this timestamp plus random username using its shared
	// secret. Allow a full call and refresh margin, with no account in the name.
	username := strconv.FormatInt(now.Add(4*time.Hour+10*time.Minute).Unix(), 10) + ":" + uuid.NewString()
	hash := hmac.New(sha1.New, []byte(s.turnSecret))
	_, _ = hash.Write([]byte(username))
	body, _ := json.Marshal(map[string]any{
		"type": "ready",
		"ice": map[string]string{
			"stun":       "stun:" + s.turnServer,
			"turn":       "turn:" + s.turnServer + "?transport=udp",
			"username":   username,
			"credential": base64.StdEncoding.EncodeToString(hash.Sum(nil)),
		},
	})
	return body
}

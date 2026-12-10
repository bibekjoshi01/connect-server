package signaling

import (
	"context"
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"connect.local/api/src/accounts"
	"connect.local/api/src/transport"
)

// A receipt proves presentation only. It never authorizes account/call control.
func (s *Service) SetAlertSessionVerifier(verify func(context.Context, []byte) (accounts.Profile, error)) {
	s.verifyAlertSession = verify
}

func (s *Service) serveAlertedHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if !transport.IsHTTPS(r) && !(s.development && net.ParseIP(host).IsLoopback()) {
		httpError(w, 400, "https_required")
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		httpError(w, 405, "invalid_request")
		return
	}
	if r.URL.RawQuery != "" || r.URL.ForceQuery || r.ContentLength != 0 || len(r.TransferEncoding) != 0 || len(r.Header.Values("Origin")) != 0 {
		httpError(w, 400, "invalid_request")
		return
	}
	values := r.Header.Values("Authorization")
	if len(values) != 1 {
		httpError(w, 404, "not_found")
		return
	}
	parts := strings.Split(values[0], " ")
	if len(parts) != 2 || !strings.EqualFold(parts[0], "CallReceipt") {
		httpError(w, 404, "not_found")
		return
	}
	digest, err := accounts.Digest(parts[1])
	id := r.PathValue("call_id")
	if err != nil || !validUUID(id) {
		httpError(w, 404, "not_found")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	status := s.confirmAlert(ctx, id, digest)
	if status == 204 {
		w.WriteHeader(status)
		return
	}
	code := "not_found"
	if status == 410 {
		code = "call_expired"
	}
	if status == 503 {
		code = "unavailable"
	}
	httpError(w, status, code)
}

func (s *Service) confirmAlert(ctx context.Context, id string, digest []byte) int {
	s.mu.Lock()
	c := s.calls[id]
	if c == nil || subtle.ConstantTimeCompare(c.alertDigest[:], digest) != 1 {
		s.mu.Unlock()
		s.observeWakeup(WakeReceiptRejected)
		return 404
	}
	if c.state == "ended" || !time.Now().Before(c.alertDeadline) || (c.state != "ringing" && !c.alerted) {
		s.mu.Unlock()
		s.observeWakeup(WakeReceiptRejected)
		return 410
	}
	if c.alertChecking || s.verifyAlertSession == nil {
		s.mu.Unlock()
		return 503
	}
	select {
	case s.alertSlots <- struct{}{}:
	default:
		s.mu.Unlock()
		return 503
	}
	c.alertChecking = true
	tag, accountID := c.callee.sessionTag, c.callee.profile.AccountID
	s.mu.Unlock()
	defer func() {
		<-s.alertSlots
		s.mu.Lock()
		c.alertChecking = false
		s.mu.Unlock()
	}()
	profile, err := s.verifyAlertSession(ctx, tag[:])
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.calls[id] != c || c.callee.sessionTag != tag || c.state == "ended" || !time.Now().Before(c.alertDeadline) {
		s.observeWakeup(WakeReceiptRejected)
		return 410
	}
	if err != nil {
		if errors.Is(err, accounts.ErrUnauthorized) {
			s.end(c, "disconnected", time.Now())
			s.observeWakeup(WakeReceiptRejected)
			return 410
		}
		return 503
	}
	if profile.AccountID != accountID {
		s.observeWakeup(WakeReceiptRejected)
		return 410
	}
	if c.alerted {
		return 204
	}
	if c.state != "ringing" {
		s.observeWakeup(WakeReceiptRejected)
		return 410
	}
	c.alerted = true
	c.wakeAt = time.Time{}
	c.version++
	s.notify(c)
	s.observeWakeup(WakeReceiptAccepted)
	return 204
}

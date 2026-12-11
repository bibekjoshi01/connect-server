package signaling

import (
	"context"
	"errors"
	"net/http"
	"time"

	"connect.local/api/src/accounts"
	"github.com/coder/websocket"
)

const MediaSubprotocol = "connect.media.e2ee.v2"
const mediaBytes = 18432 // Bounded TLS ciphertext chunks, never plaintext RTP.
const mediaQueue = 16

type mediaPeer struct {
	owner      *peer
	callID     string
	out        chan []byte
	done       chan struct{}
	stopped    bool
	terminal   bool
	lastPacket time.Time
	ready      chan struct{}
	signaled   bool
}

func stopMedia(m *mediaPeer) {
	if !m.stopped {
		m.stopped = true
		close(m.done)
	}
}
func (s *Service) mediaOwner(profile accounts.Profile, token, id string) *peer {
	p := s.peers[profile.CIDN]
	c := s.calls[id]
	if s.closed || p == nil || p.stopped || p.virtual || p.profile.AccountID != profile.AccountID ||
		p.sessionTag != tokenTag(token) || c == nil || p.callID != id ||
		(c.caller != p && c.callee != p) || (c.state != "accepted" && c.state != "connected") {
		return nil
	}
	return p
}
func (s *Service) serveMediaHTTP(w http.ResponseWriter, r *http.Request) {
	profile, token, ok := s.authorizeSocket(w, r, MediaSubprotocol)
	if !ok {
		return
	}
	id := r.PathValue("call_id")
	if !validUUID(id) {
		httpError(w, 404, "not_found")
		return
	}
	s.mu.Lock()
	p := s.mediaOwner(profile, token, id)
	allowed := p != nil && p.media == nil
	s.mu.Unlock()
	if !allowed {
		httpError(w, 404, "not_found")
		return
	}
	conn := acceptSocket(w, r, MediaSubprotocol)
	if conn == nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(mediaBytes)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	s.mu.Lock()
	p = s.mediaOwner(profile, token, id)
	var m *mediaPeer
	if p != nil && p.media == nil {
		m = &mediaPeer{owner: p, callID: id, out: make(chan []byte, mediaQueue), done: make(chan struct{}), ready: make(chan struct{}), lastPacket: time.Now()}
		p.media = m
		c := s.calls[id]
		if c.caller.media != nil && c.callee.media != nil {
			if c.state != "connected" {
				c.deadline = time.Now().Add(4 * time.Hour)
			}
			for _, media := range []*mediaPeer{c.caller.media, c.callee.media} {
				media.lastPacket = time.Now()
				if !media.signaled {
					media.signaled = true
					close(media.ready)
				}
			}
			c.state = "connected"
			c.resumeUntil = time.Time{}
			c.version++
			s.notify(c)
		}
	}
	s.mu.Unlock()
	if m == nil {
		return
	}
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if p.media == m {
			p.media = nil
			if c := s.calls[id]; c != nil && c.state != "ended" {
				if c.state == "connected" && !m.terminal {
					s.interruptMedia(c, time.Now())
				} else {
					s.end(c, "disconnected", time.Now())
				}
			}
		}
		stopMedia(m)
	}()
	maintained := make(chan struct{})
	written := make(chan struct{})
	ready := s.mediaReady(r.Header.Get("X-Connect-UDP") == "1", time.Now())
	go func() {
		defer close(maintained)
		defer cancel()
		s.maintainMedia(ctx, conn, m, token)
	}()
	go func() {
		defer close(written)
		defer cancel()
		defer conn.CloseNow()
		s.writeMedia(ctx, conn, m, ready)
	}()
	defer func() { cancel(); _ = conn.CloseNow(); <-written; <-maintained }()
	window, frames, byteCount := time.Now(), 0, 0
	for {
		kind, raw, err := conn.Read(ctx)
		if err != nil {
			if errors.Is(err, websocket.ErrMessageTooBig) {
				s.mu.Lock()
				m.terminal = true
				s.mu.Unlock()
			}
			return
		}
		if time.Since(window) >= time.Second {
			window, frames, byteCount = time.Now(), 0, 0
		}
		frames++
		byteCount += len(raw)
		if kind != websocket.MessageBinary || !validMediaPacket(raw) || frames > 100 || byteCount > 256*1024 {
			s.mu.Lock()
			m.terminal = true
			s.mu.Unlock()
			return
		}
		if !s.forwardMedia(m, raw, time.Now()) {
			return
		}
	}
}
func validMediaPacket(raw []byte) bool {
	return len(raw) > 0 && len(raw) <= mediaBytes
}
func (s *Service) forwardMedia(m *mediaPeer, raw []byte, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire(now)
	p := m.owner
	c := s.calls[m.callID]
	if m.stopped || p.stopped || p.media != m || s.peers[p.profile.CIDN] != p || c == nil || c.state == "ended" {
		return false
	}
	m.lastPacket = now
	if c.state != "connected" || !c.resumeUntil.IsZero() {
		m.terminal = true
		return false
	}
	other := c.caller
	if other == p {
		other = c.callee
	}
	if other.media == nil || other.media.stopped {
		return false
	}
	select {
	case other.media.out <- append([]byte(nil), raw...):
	default:
		// TLS is a reliable byte stream. Dropping ciphertext would corrupt it;
		// close both legs and require fresh endpoint TLS on bounded resumption.
		return false
	}
	return true
}
func (s *Service) writeMedia(ctx context.Context, conn *websocket.Conn, m *mediaPeer, ready []byte) {
	write := func(kind websocket.MessageType, raw []byte) bool {
		w, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		return conn.Write(w, kind, raw) == nil
	}
	// Neither endpoint starts its TLS handshake until both relay legs exist.
	select {
	case <-ctx.Done():
		return
	case <-m.done:
		return
	case <-m.ready:
	}
	if !write(websocket.MessageText, ready) {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.done:
			return
		case packet := <-m.out:
			if !write(websocket.MessageBinary, packet) {
				return
			}
		}
	}
}

// Keep database checks and ping replies off the ordered audio write loop.
func (s *Service) maintainMedia(ctx context.Context, conn *websocket.Conn, m *mediaPeer, token string) {
	validate := time.NewTicker(2 * time.Second)
	defer validate.Stop()
	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.done:
			return
		case <-validate.C:
			if _, err := s.authenticate(ctx, token); err != nil {
				if errors.Is(err, accounts.ErrUnauthorized) {
					s.invalidatePeer(m.owner)
				}
				return
			}
			if !m.signaledReady() {
				continue
			}
			s.mu.Lock()
			expired := time.Since(m.lastPacket) > 5*time.Second
			s.mu.Unlock()
			if expired {
				return
			}
		case <-ping.C:
			p, cancel := context.WithTimeout(ctx, 2*time.Second)
			err := conn.Ping(p)
			cancel()
			if err != nil {
				return
			}
		}
	}
}

func (m *mediaPeer) signaledReady() bool {
	select {
	case <-m.ready:
		return true
	default:
		return false
	}
}

package signaling

import (
	"context"
	"errors"
	"time"

	"connect.local/api/src/accounts"
)

type Wakeup interface {
	PushTarget(context.Context, string) (accounts.PushTarget, error)
	Send(context.Context, accounts.PushTarget, string, accounts.Profile, time.Time, bool, string) error
}
type wakeJob struct {
	target     accounts.PushTarget
	id         string
	caller     accounts.Profile
	deadline   time.Time
	ended      bool
	alertToken string
}

type WakeupEvent int

const (
	WakeLookupFound WakeupEvent = iota
	WakeLookupMissing
	WakeLookupFailed
	WakeIncomingQueued
	WakeEndQueued
	WakeQueueFull
	WakeExpired
	WakeDispatch
	WakeReceiptAccepted
	WakeReceiptRejected
	WakeupEventCount
)

func (e WakeupEvent) String() string {
	names := [...]string{"lookup_found", "lookup_missing", "lookup_failed", "incoming_queued", "end_queued", "queue_full", "expired", "dispatch", "receipt_accepted", "receipt_rejected"}
	if e < 0 || e >= WakeupEventCount {
		return "unknown"
	}
	return names[e]
}
func (s *Service) observeWakeup(event WakeupEvent) {
	if s.ObserveWakeup != nil {
		s.ObserveWakeup(event)
	}
}

func (s *Service) SetWakeup(w Wakeup) { s.wakeup = w }
func (s *Service) prepareCallee(ctx context.Context, cidn string) {
	if s.wakeup == nil || !accounts.ValidCIDN(cidn) {
		return
	}
	lookup, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	target, err := s.wakeup.PushTarget(lookup, cidn)
	if err != nil {
		if errors.Is(err, accounts.ErrUnauthorized) {
			s.observeWakeup(WakeLookupMissing)
		} else {
			s.observeWakeup(WakeLookupFailed)
		}
		return
	}
	s.observeWakeup(WakeLookupFound)
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.peers[cidn]
	if p == nil {
		if len(s.peers) >= maxPeers || s.closed {
			return
		}
		p = &peer{profile: target.Profile, sessionTag: target.SessionTag, virtual: true, virtualUntil: time.Now().Add(30 * time.Second), out: make(chan Event, 32), done: make(chan struct{})}
		s.peers[cidn] = p
	}
	if p.sessionTag == target.SessionTag {
		p.pushTarget = &target
	}
}

// A live, receipt-capable socket gets a short chance to present the call
// before we ask FCM to wake the device. Offline calls bypass this grace.
const foregroundAlertGrace = 500 * time.Millisecond

// These queue helpers run under s.mu.
func (s *Service) scheduleIncomingWake(c *call, now time.Time) {
	if c.wakeTarget == nil {
		return
	}
	if c.callee.alertReceipts && !c.callee.virtual && !c.callee.stopped {
		c.wakeAt = now.Add(foregroundAlertGrace)
		return
	}
	s.queueIncomingWake(c, now)
}

func (s *Service) queueIncomingWake(c *call, now time.Time) {
	c.wakeAt = time.Time{}
	if c.wakeQueued || !now.Before(c.deadline) {
		return
	}
	select {
	case s.wakeJobs <- wakeJob{target: *c.wakeTarget, id: c.id, caller: c.caller.profile, deadline: c.deadline, alertToken: c.alertToken}:
		c.wakeQueued = true
		s.observeWakeup(WakeIncomingQueued)
	default:
		s.observeWakeup(WakeQueueFull)
		if c.callee.virtual {
			s.end(c, "disconnected", now)
		}
	}
}

func (s *Service) queueEndWake(c *call, now time.Time) {
	select {
	case s.wakeJobs <- wakeJob{target: *c.wakeTarget, id: c.id, caller: c.caller.profile, deadline: now.Add(30 * time.Second), ended: true}:
		s.observeWakeup(WakeEndQueued)
	default:
		s.observeWakeup(WakeQueueFull)
	}
}

func (s *Service) beginIncomingWake(id string) *call {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.calls[id]
	if c == nil || c.state != "ringing" || !time.Now().Before(c.deadline) {
		return nil
	}
	if c.alerted && !c.callee.virtual && !c.callee.stopped {
		// A late WebSocket receipt made this push unnecessary. If the
		// callee subsequently disconnects, it can still get a fresh wake.
		c.wakeQueued = false
		return nil
	}
	return c
}

func (s *Service) finishIncomingWake(c *call) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c.wakeDispatched = true
	// Keep the cancellation behind the original send, even with multiple
	// workers. Both messages share an FCM collapse key.
	if c.state == "ended" {
		s.queueEndWake(c, time.Now())
	}
}

func (s *Service) runWakeups(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case job := <-s.wakeJobs:
			if time.Now().After(job.deadline) {
				s.observeWakeup(WakeExpired)
				continue
			}
			var pending *call
			if !job.ended {
				pending = s.beginIncomingWake(job.id)
				if pending == nil {
					continue
				}
			}
			send, cancel := context.WithTimeout(ctx, 5*time.Second)
			s.observeWakeup(WakeDispatch)
			_ = s.wakeup.Send(send, job.target, job.id, job.caller, job.deadline, job.ended, job.alertToken)
			cancel()
			if pending != nil {
				s.finishIncomingWake(pending)
			}
		}
	}
}
func tokenTag(raw string) [32]byte {
	var tag [32]byte
	digest, _ := accounts.Digest(raw)
	copy(tag[:], digest)
	return tag
}

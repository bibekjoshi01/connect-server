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
func (s *Service) notifyWake(p *peer) {
	if s.wakeup == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.calls[p.callID]
	if c == nil || c.caller != p || c.state != "ringing" || c.pushRequested || c.callee.pushTarget == nil {
		return
	}
	c.pushRequested = true
	c.wakeTarget = c.callee.pushTarget
	select {
	case s.wakeJobs <- wakeJob{target: *c.wakeTarget, id: c.id, caller: p.profile, deadline: c.deadline, alertToken: c.alertToken}:
		s.observeWakeup(WakeIncomingQueued)
	default:
		s.observeWakeup(WakeQueueFull)
		if c.callee.virtual {
			s.end(c, "disconnected", time.Now())
		}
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
			send, cancel := context.WithTimeout(ctx, 5*time.Second)
			s.observeWakeup(WakeDispatch)
			_ = s.wakeup.Send(send, job.target, job.id, job.caller, job.deadline, job.ended, job.alertToken)
			cancel()
		}
	}
}
func tokenTag(raw string) [32]byte {
	var tag [32]byte
	digest, _ := accounts.Digest(raw)
	copy(tag[:], digest)
	return tag
}

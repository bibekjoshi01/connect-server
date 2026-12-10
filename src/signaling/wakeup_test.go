package signaling

import (
	"context"
	"testing"
	"time"

	"connect.local/api/src/accounts"
	"github.com/google/uuid"
)

type fakeWakeup struct {
	target accounts.PushTarget
	sent   chan wakeJob
}

func onlineWakeFixture(t *testing.T) (alertFixture, time.Time) {
	t.Helper()
	s := New(nil, true)
	t.Cleanup(s.Close)
	now := time.Now()
	target := accounts.PushTarget{
		Profile:    accounts.Profile{AccountID: uuid.NewString(), CIDN: "9876543210", Username: "bob"},
		SessionTag: tokenTag(accounts.RandomValue()),
		Address:    "synthetic-push-address",
	}
	a, _ := s.joinWithFeatures(accounts.Profile{CIDN: "0123456789"}, tokenTag(accounts.RandomValue()), now, signalingFeatures{alertReceipts: true})
	b, _ := s.joinWithFeatures(target.Profile, target.SessionTag, now, signalingFeatures{alertReceipts: true})
	<-a.out
	<-b.out
	s.SetWakeup(&fakeWakeup{target: target})
	s.SetAlertSessionVerifier(func(context.Context, []byte) (accounts.Profile, error) { return target.Profile, nil })
	s.prepareCallee(context.Background(), target.Profile.CIDN)
	s.command(a, Command{Type: "invite", RequestID: uuid.NewString(), ToCIDN: target.Profile.CIDN}, now)
	invite := (<-b.out).Call
	<-a.out
	<-a.out
	return alertFixture{s, a, b, invite.ID, invite.AlertToken, target.Profile}, now
}

func TestLiveCallAlertSuppressesWakeAndDisconnectRestoresIt(t *testing.T) {
	f, now := onlineWakeFixture(t)
	if len(f.s.wakeJobs) != 0 || f.request(t, f.proof) != 204 {
		t.Fatal("live invite did not wait for a presentation receipt")
	}
	f.s.expire(now.Add(2 * time.Second))
	if len(f.s.wakeJobs) != 0 {
		t.Fatal("confirmed presentation sent a duplicate wake")
	}
	f.s.leave(f.b)
	select {
	case job := <-f.s.wakeJobs:
		if job.ended || job.id != f.id || job.alertToken != f.proof {
			t.Fatal("disconnect lost the pending invite or its receipt")
		}
	default:
		t.Fatal("disconnect did not send a wake")
	}
	reconnected, _ := f.s.joinWithFeatures(f.callee, f.b.sessionTag, now.Add(3*time.Second), signalingFeatures{alertReceipts: true})
	<-reconnected.out
	if got := (<-reconnected.out).Call; got.ID != f.id || got.State != "ringing" {
		t.Fatal("same-session reconnect did not restore the ringing call")
	}
}

func TestUnconfirmedLiveAlertFallsBackAndCancellationFollowsDispatch(t *testing.T) {
	for _, sent := range []bool{false, true} {
		t.Run(map[bool]string{false: "cancel_before_dispatch", true: "cancel_during_dispatch"}[sent], func(t *testing.T) {
			f, now := onlineWakeFixture(t)
			f.s.expire(now.Add(foregroundAlertGrace))
			f.s.expire(now.Add(2 * time.Second))
			if len(f.s.wakeJobs) != 1 {
				t.Fatal("missing or repeated fallback wake")
			}
			job := <-f.s.wakeJobs
			var dispatch *call
			if sent {
				dispatch = f.s.beginIncomingWake(job.id)
				if dispatch == nil {
					t.Fatal("live wake skipped")
				}
			}
			f.s.command(f.a, Command{Type: "cancel", RequestID: uuid.NewString(), CallID: f.id}, now.Add(3*time.Second))
			if len(f.s.wakeJobs) != 0 {
				t.Fatal("cancellation queued ahead of the incoming send")
			}
			if !sent {
				if f.s.beginIncomingWake(job.id) != nil {
					t.Fatal("cancelled call could still ring")
				}
				return
			}
			f.s.finishIncomingWake(dispatch)
			select {
			case ended := <-f.s.wakeJobs:
				if !ended.ended || ended.id != job.id {
					t.Fatal("missing call-specific cancellation")
				}
			default:
				t.Fatal("completed incoming dispatch did not queue its cancellation")
			}
		})
	}
}

func TestRingingCalleeCanReplaceOldSocketBeforeItsCleanup(t *testing.T) {
	f, now := onlineWakeFixture(t)
	b, _ := f.s.joinWithFeatures(f.callee, f.b.sessionTag, now.Add(time.Second), signalingFeatures{alertReceipts: true})
	f.s.leave(f.b)
	<-b.out
	if got := (<-b.out).Call; got.ID != f.id || got.State != "ringing" || got.Version < 2 {
		t.Fatal("new connection did not inherit the same-session invite")
	}
	if c := f.s.calls[f.id]; c.callee != b || c.state != "ringing" {
		t.Fatal("stale socket cleanup changed the ringing call")
	}
}

func (f *fakeWakeup) PushTarget(context.Context, string) (accounts.PushTarget, error) {
	return f.target, nil
}
func (f *fakeWakeup) Send(_ context.Context, to accounts.PushTarget, id string, caller accounts.Profile, deadline time.Time, ended bool, alertToken string) error {
	f.sent <- wakeJob{target: to, id: id, caller: caller, deadline: deadline, ended: ended, alertToken: alertToken}
	return nil
}
func TestOfflinePushInviteAdoptedOnlyBySameSession(t *testing.T) {
	for _, same := range []bool{true, false} {
		t.Run(map[bool]string{true: "same", false: "replaced"}[same], func(t *testing.T) {
			s := New(nil, false)
			defer s.Close()
			now := time.Now()
			calleeToken := accounts.RandomValue()
			target := accounts.PushTarget{Profile: accounts.Profile{AccountID: uuid.NewString(), CIDN: "9876543210", Username: "bob"}, SessionTag: tokenTag(calleeToken), Address: "synthetic-push-address"}
			wake := &fakeWakeup{target: target, sent: make(chan wakeJob, 4)}
			s.SetWakeup(wake)
			a, _ := s.joinAuthenticated(accounts.Profile{CIDN: "0123456789", Username: "alice"}, tokenTag(accounts.RandomValue()), now)
			<-a.out
			s.prepareCallee(context.Background(), target.Profile.CIDN)
			s.command(a, Command{Type: "invite", RequestID: uuid.NewString(), ToCIDN: target.Profile.CIDN}, now)
			ringing := <-a.out
			<-a.out
			job := <-s.wakeJobs
			if job.id != ringing.Call.ID || job.ended || len(job.alertToken) != 43 || ringing.Call.AlertToken != "" {
				t.Fatal("missing bounded incoming push")
			}
			tag := target.SessionTag
			if !same {
				tag = tokenTag(accounts.RandomValue())
			}
			b, _ := s.joinAuthenticated(target.Profile, tag, now.Add(time.Second))
			<-b.out
			if same {
				event := <-b.out
				if event.Call == nil || event.Call.Direction != "incoming" {
					t.Fatal("missing adopted snapshot")
				}
			}
			if same {
				if b.callID != ringing.Call.ID || s.calls[b.callID].callee != b {
					t.Fatal("pending invite not adopted")
				}
			} else if s.calls[ringing.Call.ID].state != "ended" || b.callID != "" {
				t.Fatal("replacement session inherited old invite")
			}
		})
	}
}

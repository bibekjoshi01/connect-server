// Package observability exposes bounded operational counters without user labels.
package observability

import (
	"database/sql"
	"fmt"
	"io"
	"sync/atomic"
	"time"

	"connect.local/api/src/accounts"
	"connect.local/api/src/push"
	"connect.local/api/src/signaling"
)

type Metrics struct {
	quality            qualityCounters
	PushConfigured     atomic.Uint64
	wakeup             [signaling.WakeupEventCount]atomic.Uint64
	pushResults        [push.ResultCount]atomic.Uint64
	PushSent           atomic.Uint64
	PushFailures       atomic.Uint64
	Requests           atomic.Uint64
	RequestNanoseconds atomic.Uint64
	ReadinessChecks    atomic.Uint64
	ReadinessFailures  atomic.Uint64
	auth               [accounts.EventCount][accounts.OutcomeCount]atomic.Uint64
}

func (m *Metrics) ObserveWakeup(event signaling.WakeupEvent) {
	if event >= 0 && event < signaling.WakeupEventCount {
		m.wakeup[event].Add(1)
	}
}

func (m *Metrics) ObservePush(success bool) {
	if success {
		m.PushSent.Add(1)
	} else {
		m.PushFailures.Add(1)
	}
}

func (m *Metrics) ObservePushResult(result push.Result) {
	if result >= 0 && result < push.ResultCount {
		m.pushResults[result].Add(1)
	}
}

func (m *Metrics) ObserveRequest(duration time.Duration) { m.RequestNanoseconds.Add(uint64(duration)) }

func (m *Metrics) Write(w io.Writer, stats sql.DBStats) {
	// All names are static and there are no request paths, account IDs or labels.
	_, _ = fmt.Fprintf(w, `# TYPE connect_http_requests_total counter
connect_http_requests_total %d
# TYPE connect_http_request_duration_seconds_total counter
connect_http_request_duration_seconds_total %.9f
# TYPE connect_readiness_checks_total counter
connect_readiness_checks_total %d
# TYPE connect_readiness_failures_total counter
connect_readiness_failures_total %d
# TYPE connect_db_open_connections gauge
connect_db_open_connections %d
# TYPE connect_db_in_use_connections gauge
connect_db_in_use_connections %d
# TYPE connect_db_idle_connections gauge
connect_db_idle_connections %d
# TYPE connect_db_wait_total counter
connect_db_wait_total %d
`, m.Requests.Load(), float64(m.RequestNanoseconds.Load())/float64(time.Second), m.ReadinessChecks.Load(), m.ReadinessFailures.Load(), stats.OpenConnections, stats.InUse, stats.Idle, stats.WaitCount)
	_, _ = fmt.Fprintf(w, "# TYPE connect_push_sent_total counter\nconnect_push_sent_total %d\n# TYPE connect_push_failures_total counter\nconnect_push_failures_total %d\n", m.PushSent.Load(), m.PushFailures.Load())
	_, _ = fmt.Fprintf(w, "# TYPE connect_push_configured gauge\nconnect_push_configured %d\n# TYPE connect_push_pipeline_total counter\n", m.PushConfigured.Load())
	for event := signaling.WakeupEvent(0); event < signaling.WakeupEventCount; event++ {
		_, _ = fmt.Fprintf(w, "connect_push_pipeline_total{stage=%q} %d\n", event.String(), m.wakeup[event].Load())
	}
	_, _ = fmt.Fprintln(w, "# TYPE connect_auth_events_total counter")
	_, _ = fmt.Fprintln(w, "# TYPE connect_push_results_total counter")
	for result := push.Result(0); result < push.ResultCount; result++ {
		_, _ = fmt.Fprintf(w, "connect_push_results_total{result=%q} %d\n", result.String(), m.pushResults[result].Load())
	}
	for event := accounts.Event(0); event < accounts.EventCount; event++ {
		for outcome := accounts.Outcome(0); outcome < accounts.OutcomeCount; outcome++ {
			_, _ = fmt.Fprintf(w, "connect_auth_events_total{event=%q,outcome=%q} %d\n", event.String(), outcome.String(), m.auth[event][outcome].Load())
		}
	}
	m.quality.write(w)
}

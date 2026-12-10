package observability

import (
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"connect.local/api/src/transport"
)

var qualityPaths = []string{"websocket", "udp", "turn", "mixed"}
var qualityNetworks = []string{"wifi", "mobile", "other"}

var qualityMetrics = []struct {
	name string
	step int
}{
	{"rtt_ms", 50},
	{"jitter_ms", 10},
	{"loss_percent", 5},
	{"mos_tenths", 5},
}

// Counts only fixed buckets. No per-call report, address or identifier is retained.
type qualityCounters struct {
	buckets [4][3][4][42]atomic.Uint64
	mu      sync.Mutex
	window  time.Time
	count   int
}

type qualityReport struct {
	Network string `json:"network"`
	Path    string `json:"path"`
	RTT     *int   `json:"rtt_ms"`
	Jitter  *int   `json:"jitter_ms"`
	Loss    *int   `json:"loss_percent"`
	MOS     *int   `json:"mos_tenths"`
}

func (m *Metrics) AcceptQuality(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	content, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if !transport.IsHTTPS(r) || content != "application/json" || r.URL.ForceQuery ||
		r.URL.RawQuery != "" || len(r.Header.Values("Authorization")) != 0 ||
		len(r.Header.Values("Cookie")) != 0 || len(r.Header.Values("Origin")) != 0 || r.ContentLength > 512 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	q := &m.quality
	q.mu.Lock()
	now := time.Now()
	if now.Sub(q.window) >= time.Minute {
		q.window, q.count = now, 0
	}
	allowed := q.count < 120
	if allowed {
		q.count++
	}
	q.mu.Unlock()
	if !allowed {
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	var report qualityReport
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&report) != nil || decoder.Decode(new(any)) != io.EOF {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	path := slices.Index(qualityPaths, report.Path)
	network := slices.Index(qualityNetworks, report.Network)
	values := []*int{report.RTT, report.Jitter, report.Loss, report.MOS}
	maximums := [4]int{2000, 400, 100, 45}
	if path < 0 || network < 0 || report.Jitter == nil || report.Loss == nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	for i, value := range values {
		if value != nil && (*value < 0 || *value > maximums[i] || *value%qualityMetrics[i].step != 0 ||
			i == 3 && *value < 10) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
	}
	for i, value := range values {
		if value != nil {
			q.buckets[path][network][i][*value/qualityMetrics[i].step].Add(1)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (q *qualityCounters) write(w io.Writer) {
	_, _ = fmt.Fprintln(w, "# TYPE connect_call_quality_reports_total counter")
	for path, name := range qualityPaths {
		for network, class := range qualityNetworks {
			for i, metric := range qualityMetrics {
				for bucket := range q.buckets[path][network][i] {
					if count := q.buckets[path][network][i][bucket].Load(); count != 0 {
						_, _ = fmt.Fprintf(w, "connect_call_quality_reports_total{path=%q,network=%q,metric=%q,value=%q} %d\n",
							name, class, metric.name, fmt.Sprint(bucket*metric.step), count)
					}
				}
			}
		}
	}
}

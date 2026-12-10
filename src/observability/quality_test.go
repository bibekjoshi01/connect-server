package observability

import (
	"bytes"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestQualityAcceptsOnlyAnonymousCoarseReports(t *testing.T) {
	metrics := &Metrics{}
	report := `{"network":"wifi","path":"udp","rtt_ms":150,"jitter_ms":20,"loss_percent":5,"mos_tenths":40}`
	send := func(body, token string) int {
		r := httptest.NewRequest(http.MethodPost, "https://connect.test/v1/call-quality", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if token != "" {
			r.Header.Set("Authorization", token)
		}
		w := httptest.NewRecorder()
		metrics.AcceptQuality(w, r)
		return w.Code
	}
	if status := send(report, ""); status != http.StatusNoContent {
		t.Fatalf("quality report got status %d", status)
	}
	for _, invalid := range []string{
		strings.Replace(report, "150", "139", 1),
		strings.TrimSuffix(report, "}") + `,"call_id":"private"}`,
	} {
		if send(invalid, "") != http.StatusBadRequest {
			t.Fatal("accepted an unexpected payload")
		}
	}
	if send(report, "Bearer private") != http.StatusBadRequest {
		t.Fatal("accepted an authenticated report")
	}
	var output bytes.Buffer
	metrics.Write(&output, sql.DBStats{})
	if !strings.Contains(output.String(), `connect_call_quality_reports_total{path="udp",network="wifi",metric="rtt_ms",value="150"} 1`) ||
		strings.Contains(output.String(), "private") {
		t.Fatal("wrong aggregate")
	}
}

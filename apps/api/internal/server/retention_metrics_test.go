package server

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"nazr/api/internal/store"
)

// Every series of the retention and deletion metrics is exported from the
// start, so that the first run or request of a process is seen by increase()
// and rate().
func TestRetentionAndDeletionSeriesExported(t *testing.T) {
	w := httptest.NewRecorder()
	NewMetricsHandler().ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	body := w.Body.String()
	want := []string{"nazr_retention_last_success_timestamp_seconds ", "nazr_retention_last_duration_seconds "}
	for _, r := range []string{"ok", "error", "skipped"} {
		want = append(want, `nazr_retention_runs_total{result="`+r+`"} `)
	}
	for _, tbl := range []string{"events", "widget_reports", "client_logs", "widget_visitors", "visitors", "visitor_thumbmarks"} {
		want = append(want, `nazr_retention_deleted_rows_total{table="`+tbl+`"} `)
	}
	for _, k := range []string{"visitor", "thumbmark", "frame_visitor", "device_hash"} {
		for _, r := range []string{"ok", "dry_run", "no_match", "refused", "incomplete", "error"} {
			want = append(want, `nazr_deletion_requests_total{kind="`+k+`",result="`+r+`"} `)
		}
	}
	for _, tbl := range []string{"visitors", "visitor_thumbmarks", "events", "widget_visitors", "widget_visitor_hashes", "widget_reports", "client_logs"} {
		want = append(want, `nazr_deletion_deleted_rows_total{table="`+tbl+`"} `)
	}
	for _, series := range want {
		if !strings.Contains(body, "\n"+series) {
			t.Errorf("series %q is not exported", series)
		}
	}
	// No label of these metrics can carry a key, an identifier or an address.
	for line := range strings.Lines(body) {
		if !strings.HasPrefix(line, "nazr_retention_") && !strings.HasPrefix(line, "nazr_deletion_") {
			continue
		}
		for _, label := range []string{"key", "visitor_id", "thumbmark=", "device_hash=", "ip", "value"} {
			if strings.Contains(line, "{"+label) || strings.Contains(line, ","+label) {
				t.Errorf("label %q in %q", label, line)
			}
		}
	}
}

func TestReportRetentionRun(t *testing.T) {
	runs := func(r string) float64 { return metricValue(t, `nazr_retention_runs_total{result="`+r+`"}`) }
	rows := func(tbl string) float64 { return metricValue(t, `nazr_retention_deleted_rows_total{table="`+tbl+`"}`) }
	tables := []string{"events", "widget_reports", "client_logs", "widget_visitors", "visitors", "visitor_thumbmarks"}
	before := map[string]float64{}
	for _, tbl := range tables {
		before[tbl] = rows(tbl)
	}
	ok, failed, skipped := runs("ok"), runs("error"), runs("skipped")

	// A skipped and a failed run move neither the timestamp nor the duration.
	stamp, dur := metricValue(t, "nazr_retention_last_success_timestamp_seconds"), metricValue(t, "nazr_retention_last_duration_seconds")
	ReportRetentionRun(RetentionSkipped, store.RetentionCounts{}, time.Hour)
	ReportRetentionRun(RetentionError, store.RetentionCounts{Events: 7}, time.Hour)
	if runs("skipped") != skipped+1 || runs("error") != failed+1 || runs("ok") != ok {
		t.Errorf("runs: ok %v error %v skipped %v", runs("ok"), runs("error"), runs("skipped"))
	}
	if metricValue(t, "nazr_retention_last_success_timestamp_seconds") != stamp || metricValue(t, "nazr_retention_last_duration_seconds") != dur {
		t.Error("a run that did not end ok moved the success timestamp or the duration")
	}
	// The rows a failed run deleted before it failed are gone, and counted.
	if rows("events") != before["events"]+7 {
		t.Errorf("events after a failed run: %v, want %v", rows("events"), before["events"]+7)
	}

	start := time.Now()
	ReportRetentionRun(RetentionOK, store.RetentionCounts{Events: 1, WidgetReports: 2, ClientLogs: 3, WidgetVisitors: 4, Visitors: 5, VisitorThumbmarks: 6}, 1500*time.Millisecond)
	if runs("ok") != ok+1 {
		t.Errorf("ok runs: %v, want %v", runs("ok"), ok+1)
	}
	for i, tbl := range tables {
		want := before[tbl] + float64(i+1)
		if tbl == "events" {
			want += 7
		}
		if got := rows(tbl); got != want {
			t.Errorf("%s: %v, want %v", tbl, got, want)
		}
	}
	if got := metricValue(t, "nazr_retention_last_success_timestamp_seconds"); got < float64(start.Unix()) || got > float64(time.Now().Unix()+1) {
		t.Errorf("success timestamp %v is not now", got)
	}
	if got := metricValue(t, "nazr_retention_last_duration_seconds"); got != 1.5 {
		t.Errorf("duration %v, want 1.5", got)
	}
}

func TestReportDeletion(t *testing.T) {
	req := func(kind, result string) float64 {
		return metricValue(t, `nazr_deletion_requests_total{kind="`+kind+`",result="`+result+`"}`)
	}
	rows := func(tbl string) float64 { return metricValue(t, `nazr_deletion_deleted_rows_total{table="`+tbl+`"}`) }
	tables := []string{"visitors", "visitor_thumbmarks", "events", "widget_visitors", "widget_visitor_hashes", "widget_reports", "client_logs"}
	before := map[string]float64{}
	for _, tbl := range tables {
		before[tbl] = rows(tbl)
	}
	ok, refused := req("thumbmark", "ok"), req("device_hash", "refused")
	ReportDeletion(store.SelectorThumbmark, DeletionOK, store.DeletionCounts{Visitors: 1, VisitorThumbmarks: 2, Events: 3,
		WidgetVisitors: 4, WidgetVisitorHashes: 5, WidgetReports: 6, ClientLogs: 7})
	ReportDeletion(store.SelectorDeviceHash, DeletionRefused, store.DeletionCounts{})
	if req("thumbmark", "ok") != ok+1 || req("device_hash", "refused") != refused+1 {
		t.Errorf("requests: %v %v", req("thumbmark", "ok"), req("device_hash", "refused"))
	}
	for i, tbl := range tables {
		if got, want := rows(tbl), before[tbl]+float64(i+1); got != want {
			t.Errorf("%s: %v, want %v", tbl, got, want)
		}
	}

	// A kind or a result that is not one of the fixed values is counted
	// nowhere: a value from a request body never becomes a label.
	w := httptest.NewRecorder()
	NewMetricsHandler().ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	series := strings.Count(w.Body.String(), "nazr_deletion_requests_total{")
	ReportDeletion("01KDZ3M8Q2X7W5T9R4B6N0PCAV", DeletionOK, store.DeletionCounts{Events: 100})
	ReportDeletion(store.SelectorVisitor, "0123456789abcdef0123456789abcdef", store.DeletionCounts{Events: 100})
	w = httptest.NewRecorder()
	NewMetricsHandler().ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	if got := strings.Count(w.Body.String(), "nazr_deletion_requests_total{"); got != series {
		t.Errorf("%d series after an unknown kind and result, want %d", got, series)
	}
	if strings.Contains(w.Body.String(), "01KDZ3M8Q2X7W5T9R4B6N0PCAV") || strings.Contains(w.Body.String(), "0123456789abcdef0123456789abcdef") {
		t.Error("a request value became a label")
	}
	if got := rows("events"); got != before["events"]+3 {
		t.Errorf("events after unknown labels: %v, want %v", got, before["events"]+3)
	}
}

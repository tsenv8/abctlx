package cmd

import (
	"reflect"
	"testing"

	"abctlx/internal/airbyte"
)

func TestJobRow(t *testing.T) {
	got := jobRow(airbyte.Job{JobId: 42, JobType: "sync", Status: "succeeded", StartTime: "2026-12-02T03:29:20Z", Duration: "PT6M10.4S", RowsSynced: 2, BytesSynced: 900})
	want := []string{"42", "sync", "succeeded", "2026-12-02 03:29:20", "2026-12-02 03:35:30", "6m10s", "2", "900"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
	running := jobRow(airbyte.Job{JobId: 1, Status: "running", StartTime: "2026-12-02T03:29:20Z"})
	if running[4] != "" || running[5] != "" {
		t.Fatalf("running job: end %q, duration %q; want both blank", running[4], running[5])
	}
}

func TestJobsQuery(t *testing.T) {
	q, err := jobsQuery("c1", "2026-11-11", "2026-11-12", "")
	if err != nil || q.Since.Format("2006-01-02") != "2026-11-11" || q.Until.Format("2006-01-02") != "2026-11-12" {
		t.Fatalf("got %+v, %v", q, err)
	}
	for _, bad := range [][2]string{{"2026-11-12", "2026-11-11"}, {"2026-11-11", "2026-11-11"}, {"nope", ""}, {"", "nope"}} {
		if _, err := jobsQuery("c1", bad[0], bad[1], ""); err == nil {
			t.Errorf("since %q until %q: want an error", bad[0], bad[1])
		}
	}
}

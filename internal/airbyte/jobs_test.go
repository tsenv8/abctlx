package airbyte

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"

	"abctlx/internal/config"
)

// jobsServer serves n jobs in pages and records each query.
func jobsServer(t *testing.T, n int) (AirbyteClient, *[]url.Values) {
	t.Helper()
	var queries []url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/public"+JOBS_ENDPOINT {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		q := r.URL.Query()
		queries = append(queries, q)
		off, _ := strconv.Atoi(q.Get("offset"))
		lim, _ := strconv.Atoi(q.Get("limit"))
		var data []Job
		for i := off; i < n && i < off+lim; i++ {
			data = append(data, Job{JobId: int64(i + 1), Status: "succeeded"})
		}
		json.NewEncoder(w).Encode(ListJobsResponse{Data: data})
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())
	return NewAirbyteClient(config.AirbyteConfig{URL: "http://" + u.Hostname(), Port: port, API_URL: "/api/public"}), &queries
}

func TestListJobsPages(t *testing.T) {
	for _, n := range []int{0, 5, 100, 250} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			c, queries := jobsServer(t, n)
			since := time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC)
			jobs, pages, err := listJobs(context.Background(), c, "tok", JobsQuery{ConnectionId: "c1", Since: since, Status: "succeeded"})
			if err != nil {
				t.Fatal(err)
			}
			if len(jobs) != n {
				t.Fatalf("got %d jobs, want %d", len(jobs), n)
			}
			for i, j := range jobs {
				if j.JobId != int64(i+1) {
					t.Fatalf("job %d has id %d: pages out of order", i, j.JobId)
				}
			}
			wantPages := n/jobsPageSize + 1
			if len(pages) != wantPages || len(*queries) != wantPages {
				t.Fatalf("got %d pages, %d requests, want %d", len(pages), len(*queries), wantPages)
			}
			q := (*queries)[0]
			for k, v := range map[string]string{"connectionId": "c1", "createdAtStart": "2026-11-11T00:00:00Z", "status": "succeeded", "orderBy": "createdAt|ASC", "limit": "100", "offset": "0"} {
				if q.Get(k) != v {
					t.Errorf("%s = %q, want %q", k, q.Get(k), v)
				}
			}
			if q.Has("createdAtEnd") {
				t.Error("createdAtEnd sent without --until")
			}
		})
	}
}

func TestListJobsNeedsConnection(t *testing.T) {
	c, queries := jobsServer(t, 1)
	if _, _, err := listJobs(context.Background(), c, "tok", JobsQuery{}); err == nil {
		t.Fatal("want an error without a connection id")
	}
	if len(*queries) != 0 {
		t.Fatal("sent a request without a connection id")
	}
}

func TestListJobsUnderDryRun(t *testing.T) {
	c, queries := jobsServer(t, 3)
	old := DryRun
	DryRun = true
	t.Cleanup(func() { DryRun = old })
	jobs, _, err := listJobs(context.Background(), c, "tok", JobsQuery{ConnectionId: "c1"})
	if err != nil || len(jobs) != 3 || len(*queries) != 1 {
		t.Fatalf("dry run should still read: err=%v jobs=%d requests=%d", err, len(jobs), len(*queries))
	}
}

func TestParseISODuration(t *testing.T) {
	good := map[string]time.Duration{
		"PT5M12S":    5*time.Minute + 12*time.Second,
		"PT0S":       0,
		"PT1.5S":     1500 * time.Millisecond,
		"PT2H":       2 * time.Hour,
		"P1DT2H3M4S": 26*time.Hour + 3*time.Minute + 4*time.Second,
		"P2D":        48 * time.Hour,
	}
	for in, want := range good {
		got, err := ParseISODuration(in)
		if err != nil || got != want {
			t.Errorf("%q: got %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"", "P", "PT", "P1Y", "5m", "PT5", "P1DT"} {
		if _, err := ParseISODuration(in); err == nil {
			t.Errorf("%q: want an error", in)
		}
	}
}

func TestJobEnd(t *testing.T) {
	cases := []struct {
		name string
		job  Job
		want string // "" = no end
	}{
		{"start + duration", Job{Status: "succeeded", StartTime: "2026-11-18T09:56:50Z", Duration: "PT6M10S", LastUpdatedAt: "2026-11-18T10:30:00Z"}, "2026-11-18T10:03:00Z"},
		{"lastUpdatedAt without duration", Job{Status: "failed", StartTime: "2026-11-18T09:56:50Z", LastUpdatedAt: "2026-11-18T10:01:00Z"}, "2026-11-18T10:01:00Z"},
		{"lastUpdatedAt without start", Job{Status: "cancelled", Duration: "PT1M", LastUpdatedAt: "2026-11-18T10:01:00Z"}, "2026-11-18T10:01:00Z"},
		{"offset times become UTC", Job{Status: "succeeded", StartTime: "2026-11-18T17:56:50+08:00", Duration: "PT10S"}, "2026-11-18T09:57:00Z"},
		{"running has no end", Job{Status: "running", StartTime: "2026-11-18T09:56:50Z", Duration: "PT1M", LastUpdatedAt: "2026-11-18T09:57:50Z"}, ""},
		{"nothing to go on", Job{Status: "succeeded"}, ""},
	}
	for _, c := range cases {
		got, ok := c.job.End()
		if c.want == "" {
			if ok {
				t.Errorf("%s: got %v, want no end", c.name, got)
			}
			continue
		}
		if !ok || got.Format(time.RFC3339) != c.want || got.Location() != time.UTC {
			t.Errorf("%s: got %v (%v), want %s", c.name, got, ok, c.want)
		}
	}
}

func TestParseWhen(t *testing.T) {
	for in, want := range map[string]string{
		"2026-11-11":                "2026-11-11T00:00:00Z",
		"2026-11-18T17:56:50+08:00": "2026-11-18T09:56:50Z",
		"2026-11-18T09:56:50Z":      "2026-11-18T09:56:50Z",
	} {
		got, err := ParseWhen(in)
		if err != nil || got.Format(time.RFC3339) != want {
			t.Errorf("%q: got %v, %v; want %s", in, got, err, want)
		}
	}
	if got, err := ParseWhen(""); err != nil || !got.IsZero() {
		t.Errorf("empty: got %v, %v", got, err)
	}
	for _, in := range []string{"11/11/2026", "2026-11-11 09:00"} {
		if _, err := ParseWhen(in); err == nil {
			t.Errorf("%q: want an error", in)
		}
	}
}

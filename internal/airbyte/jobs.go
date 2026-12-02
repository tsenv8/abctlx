package airbyte

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const JOBS_ENDPOINT = "/v1/jobs"

// jobsPageSize is the largest page the public API returns.
const jobsPageSize = 100

// jobsMaxPages stops a paging loop that never ends (a server ignoring offset).
const jobsMaxPages = 1000

// Job is one sync or reset job as the public API lists it.
type Job struct {
	JobId         int64  `json:"jobId"`
	Status        string `json:"status"`
	JobType       string `json:"jobType"`
	StartTime     string `json:"startTime"`
	LastUpdatedAt string `json:"lastUpdatedAt"`
	Duration      string `json:"duration"`
	BytesSynced   int64  `json:"bytesSynced"`
	RowsSynced    int64  `json:"rowsSynced"`
	ConnectionId  string `json:"connectionId"`
}

type ListJobsResponse struct {
	Previous string `json:"previous"`
	Next     string `json:"next"`
	Data     []Job  `json:"data"`
}

// JobsQuery filters GET /v1/jobs. Zero times and an empty status are left out.
type JobsQuery struct {
	ConnectionId string
	Since        time.Time
	Until        time.Time
	Status       string
}

func (q JobsQuery) endpoint(offset int) string {
	v := url.Values{}
	v.Set("connectionId", q.ConnectionId)
	if !q.Since.IsZero() {
		v.Set("createdAtStart", q.Since.UTC().Format(time.RFC3339))
	}
	if !q.Until.IsZero() {
		v.Set("createdAtEnd", q.Until.UTC().Format(time.RFC3339))
	}
	if q.Status != "" {
		v.Set("status", q.Status)
	}
	v.Set("orderBy", "createdAt|ASC")
	v.Set("limit", strconv.Itoa(jobsPageSize))
	v.Set("offset", strconv.Itoa(offset))
	return JOBS_ENDPOINT + "?" + v.Encode()
}

// listJobs reads every page of a jobs query, oldest first. It also returns each
// page's raw body, for --json.
func listJobs(ctx context.Context, c AirbyteClient, token string, q JobsQuery) ([]Job, []json.RawMessage, error) {
	if q.ConnectionId == "" {
		return nil, nil, fmt.Errorf("connection id is required")
	}
	var jobs []Job
	var pages []json.RawMessage
	for page := 0; page < jobsMaxPages; page++ {
		res, err := c.Request(ctx, http.MethodGet, q.endpoint(page*jobsPageSize), nil, &token)
		if err != nil {
			return jobs, pages, err
		}
		var r ListJobsResponse
		if err := json.Unmarshal(res.Body, &r); err != nil {
			return jobs, pages, fmt.Errorf("jobs page %d: %w", page, err)
		}
		jobs = append(jobs, r.Data...)
		pages = append(pages, json.RawMessage(res.Body))
		if len(r.Data) < jobsPageSize {
			return jobs, pages, nil
		}
	}
	return jobs, pages, fmt.Errorf("jobs: stopped after %d pages", jobsMaxPages)
}

// ListJobs lists a connection's jobs, oldest first, with the raw pages.
func (s *airbyteService) ListJobs(q JobsQuery) ([]Job, []json.RawMessage, error) {
	return listJobs(s.ctx, s.client, s.GetAccessToken(), q)
}

// Finished reports whether the job has stopped (no further updates expected).
func (j Job) Finished() bool {
	switch strings.ToLower(j.Status) {
	case "succeeded", "failed", "cancelled":
		return true
	}
	return false
}

// Start is the job's start time, if it parses.
func (j Job) Start() (time.Time, bool) {
	return parseAPITime(j.StartTime)
}

// End is when a finished job stopped: start + duration, else lastUpdatedAt.
// A job that is still running has no end.
func (j Job) End() (time.Time, bool) {
	if !j.Finished() {
		return time.Time{}, false
	}
	if start, ok := j.Start(); ok {
		if d, err := ParseISODuration(j.Duration); err == nil {
			return start.Add(d), true
		}
	}
	return parseAPITime(j.LastUpdatedAt)
}

func parseAPITime(s string) (time.Time, bool) {
	if s == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, false
	}
	return t.UTC(), true
}

var isoDuration = regexp.MustCompile(`^P(?:(\d+)D)?(?:T(?:(\d+)H)?(?:(\d+)M)?(?:(\d+(?:\.\d+)?)S)?)?$`)

// ParseISODuration parses the ISO 8601 durations the API returns, such as
// "PT5M12S" or "P1DT2H". Years, months and weeks are not accepted.
func ParseISODuration(s string) (time.Duration, error) {
	m := isoDuration.FindStringSubmatch(s)
	if m == nil || s == "P" || s == "PT" || strings.HasSuffix(s, "T") {
		return 0, fmt.Errorf("not an ISO 8601 duration: %q", s)
	}
	var d time.Duration
	units := []time.Duration{24 * time.Hour, time.Hour, time.Minute}
	for i, u := range units {
		if m[i+1] != "" {
			n, err := strconv.ParseInt(m[i+1], 10, 64)
			if err != nil {
				return 0, err
			}
			d += time.Duration(n) * u
		}
	}
	if m[4] != "" {
		f, err := strconv.ParseFloat(m[4], 64)
		if err != nil {
			return 0, err
		}
		d += time.Duration(f * float64(time.Second))
	}
	return d, nil
}

// ParseWhen reads a --since/--until value: a date (UTC midnight) or RFC 3339.
func ParseWhen(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return t.UTC(), nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC(), nil
	}
	return time.Time{}, fmt.Errorf("want YYYY-MM-DD or RFC 3339, got %q", s)
}

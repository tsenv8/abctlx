package cmd

import (
	"abctlx/helpers"
	"abctlx/internal/airbyte"
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/jedib0t/go-pretty/v6/table"
	"github.com/spf13/cobra"
)

var jobsConId, jobsSince, jobsUntil, jobsStatus string
var jobsRaw bool

var jobsCmd = &cobra.Command{
	Use:   "jobs",
	Short: "Read-only: lists the sync jobs of a connection, oldest first, times in UTC.",
	Long: `Read-only: lists the sync jobs of a connection, oldest first, times in UTC.

End is start + duration for a finished job (lastUpdatedAt when the duration is
missing), blank while the job runs.

  abctlx -P staging-airbyte connection jobs --id <conn> --since 2026-11-11
  abctlx -P staging-airbyte connection jobs --id <conn> --since 2026-11-18T09:00:00Z --until 2026-11-18T11:00:00Z --json`,
	Run: func(cmd *cobra.Command, args []string) {
		if jobsConId == "" {
			helpers.Error("--id is required", nil)
		}
		q, err := jobsQuery(jobsConId, jobsSince, jobsUntil, jobsStatus)
		if err != nil {
			helpers.Error("Bad flag", err)
		}
		jobs, pages, err := airbyte.NewAirbyteService(context.Background()).ListJobs(q)
		if err != nil {
			helpers.Error("List Jobs Failed", err)
		}
		if jobsRaw {
			out, err := json.MarshalIndent(pages, "", "  ")
			if err != nil {
				helpers.Error("JSON Marshal Failed", err)
			}
			fmt.Println(string(out))
			return
		}
		var body []table.Row
		for _, j := range jobs {
			body = append(body, helpers.ToRow(jobRow(j)))
		}
		helpers.Table(
			table.Row{"Job", "Type", "Status", "Start (UTC)", "End (UTC)", "Duration", "Rows", "Bytes"},
			body,
			fmt.Sprintf("Jobs: %s (%d)", jobsConId, len(body)),
		)
	},
}

func jobsQuery(conId, since, until, status string) (airbyte.JobsQuery, error) {
	q := airbyte.JobsQuery{ConnectionId: conId, Status: status}
	var err error
	if q.Since, err = airbyte.ParseWhen(since); err != nil {
		return q, fmt.Errorf("--since: %w", err)
	}
	if q.Until, err = airbyte.ParseWhen(until); err != nil {
		return q, fmt.Errorf("--until: %w", err)
	}
	if !q.Since.IsZero() && !q.Until.IsZero() && !q.Until.After(q.Since) {
		return q, fmt.Errorf("--until must be after --since")
	}
	return q, nil
}

const jobTimeLayout = "2006-01-02 15:04:05"

func jobRow(j airbyte.Job) []string {
	start, end, dur := "", "", ""
	if t, ok := j.Start(); ok {
		start = t.Format(jobTimeLayout)
	}
	if t, ok := j.End(); ok {
		end = t.Format(jobTimeLayout)
	}
	if d, err := airbyte.ParseISODuration(j.Duration); err == nil {
		dur = d.Round(time.Second).String()
	}
	return []string{
		strconv.FormatInt(j.JobId, 10), j.JobType, j.Status, start, end, dur,
		strconv.FormatInt(j.RowsSynced, 10), strconv.FormatInt(j.BytesSynced, 10),
	}
}

func init() {
	conCmd.AddCommand(jobsCmd)
	jobsCmd.Flags().StringVar(&jobsConId, "id", "", "Connection ID.")
	jobsCmd.Flags().StringVar(&jobsSince, "since", "", "Jobs created at or after this time: YYYY-MM-DD (UTC) or RFC 3339.")
	jobsCmd.Flags().StringVar(&jobsUntil, "until", "", "Jobs created before this time: YYYY-MM-DD (UTC) or RFC 3339.")
	jobsCmd.Flags().StringVar(&jobsStatus, "status", "", "Only jobs with this status (pending, running, incomplete, failed, succeeded, cancelled).")
	jobsCmd.Flags().BoolVar(&jobsRaw, "json", false, "Print the raw API pages (used to check the real shape).")
}

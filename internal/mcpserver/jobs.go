package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
)

type (
	runJobIn struct {
		Job      string   `json:"job,omitempty" jsonschema:"the saved job, by its id or its name; leave it out to list those you may run"`
		AlertID  string   `json:"alert_id,omitempty" jsonschema:"the alert group it is for: its commands get the alert as JSON on standard input, and the run is shown on the alert"`
		Machines []string `json:"machines,omitempty" jsonschema:"the machines to run it on, instead of the job's own"`
		Episode  *string  `json:"expected_episode,omitempty" jsonschema:"the episode from get_alert: a newer one is refused"`
		Wait     int      `json:"wait,omitempty" jsonschema:"seconds to wait for it to end, at most 60"`
		runArgs
	}
	savedJob struct {
		ID       string   `json:"id"`
		Name     string   `json:"name"`
		Command  string   `json:"command"`
		Machines []string `json:"machines,omitempty"`
		Groups   []string `json:"groups,omitempty"`
		Account  string   `json:"account,omitempty"`
	}
	runJobOut struct {
		Jobs    []savedJob        `json:"jobs,omitempty"`
		Job     string            `json:"job,omitempty"`
		State   string            `json:"state,omitempty"`
		Results []store.JobResult `json:"results,omitempty"`
		Next    string            `json:"next,omitempty"`
	}
)

// addJobTool adds run_job: a job its owner saved, run by the agent with its own rights.
func addJobTool(s *mcp.Server, b *bridge.Bridge, g SSH, acts *mcp.ToolAnnotations) {
	registerTool(s, &mcp.Tool{Name: "run_job", Title: "Run a saved job", Annotations: acts,
		Description: "Run a job the person you act for has saved: a command with its machines. Without job it lists them. It runs with your own access, " +
			"on the job's machines or those you name; a machine you may not use is refused, with its code, and the others go on. With alert_id its " +
			"commands get the alert as JSON on standard input (a Telnet device gets none), and the run is shown on the alert. Answers with the job; get_job follows it. " +
			"While the job still runs on a machine it is not started there again (job.running)."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in runJobIn) (*mcp.CallToolResult, runJobOut, error) {
			who, err := acting(ctx, in.runArgs, "machines:ssh")
			if err != nil {
				return nil, runJobOut{}, err
			}
			p, _ := caller(ctx)
			if in.AlertID != "" && !p.Has("status:read") {
				return nil, runJobOut{}, errors.New("auth.scope: running a job for an alert needs machines:ssh and status:read")
			}
			if strings.TrimSpace(in.Job) == "" {
				jobs, err := g.Gate.OwnJobs(gateOf(who))
				if err != nil {
					return nil, runJobOut{}, sessionToolError(err)
				}
				out := runJobOut{Jobs: []savedJob{}, Next: "run_job with job runs one"}
				for _, j := range jobs {
					out.Jobs = append(out.Jobs, savedJob{ID: j.ID, Name: j.Name, Command: j.Command, Machines: j.Machines, Groups: j.Groups, Account: j.Account})
				}
				if len(jobs) == 0 {
					out.Next = "no job is saved; run_command runs a command"
				}
				return nil, out, nil
			}
			j, err := b.RunAlertJob(ctx, who, in.AlertID, bridge.AlertJobInput{Job: in.Job, Machines: in.Machines, Episode: in.Episode})
			switch {
			case errors.Is(err, bridge.ErrEpisodeChanged):
				return nil, runJobOut{}, fmt.Errorf("incident.changed: %w. Read it again with get_alert before retrying", err)
			case errors.Is(err, bridge.ErrNoJobs):
				return nil, runJobOut{}, fmt.Errorf("ssh.disabled: %w", err)
			case err != nil:
				return nil, runJobOut{}, sessionToolError(err)
			}
			if in.Wait > 0 {
				if j, err = g.Gate.WaitJob(ctx, p, j.ID, time.Duration(min(in.Wait, 60))*time.Second); err != nil {
					return nil, runJobOut{}, err
				}
			}
			out := runJobOut{Job: j.ID, State: j.State, Results: j.Results}
			if j.State == store.JobRunning {
				out.Next = "get_job " + j.ID + " returns each machine's output so far; get_job with stop stops it"
			}
			return nil, out, nil
		})
}

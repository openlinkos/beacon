package api

import (
	"context"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
)

// alertJobs is the bastion as the bridge runs saved jobs for alerts with it.
type alertJobs struct{ gate *sshgate.Gate }

// AlertJobs gives the bridge g to run saved jobs for alerts on (bridge.Deps.Jobs).
func AlertJobs(g *sshgate.Gate) bridge.JobRunner { return alertJobs{g} }

func (a alertJobs) CheckJob(who bridge.Actor, job string, own bool) (string, error) {
	return a.gate.CheckAlertJob(gateActor(who), job, own)
}

func (a alertJobs) RunJob(ctx context.Context, who bridge.Actor, in bridge.JobRun) (store.Job, []bridge.JobLeft, error) {
	j, not, err := a.gate.RunAlertJob(ctx, gateActor(who), sshgate.AlertJob{Job: in.Job, Machines: in.Machines, Stdin: in.Stdin, Trigger: in.Trigger})
	left := make([]bridge.JobLeft, len(not))
	for i, n := range not {
		left[i] = bridge.JobLeft(n)
	}
	return j, left, err
}

func (a alertJobs) FindJob(delivery string, from time.Time) (store.Job, bool) {
	return a.gate.AlertJobOf(delivery, from)
}

func (a alertJobs) JobEnd(ctx context.Context, id string, d time.Duration) (store.Job, bool) {
	return a.gate.AlertJobEnd(ctx, id, d)
}

func (a alertJobs) JobCode(err error) string { return sshgate.ErrorCode(err) }

package sshgate

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"slices"
	"strings"
	"sync"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// Sending a file to many machines, as JumpServer's file distribution: a person uploads the file once,
// and Beacon writes it to the same path on each machine over SFTP, ten at a time, each as the access
// rules let the person use the machine and each write a recorded SFTP session with its file transfer on
// record. The directories the file goes in are made when they are missing. It is a job of its own (kind file), followed like any other: each machine's result, its
// session, why one was refused.

// MaxSendFile is the largest file sent to many machines at once (Beacon holds it while it sends).
const MaxSendFile = 64 << 20

// SendFileInput sends a file: the machines (named, and those in the groups that the caller reaches),
// the account, and the path on each, a directory when it ends in a slash (the file keeps its name).
type SendFileInput struct {
	Name     string   `json:"name"`
	Path     string   `json:"path"`
	Machines []string `json:"machines,omitempty"`
	Groups   []string `json:"groups,omitempty"`
	Account  string   `json:"account,omitempty"`
}

// SendFile starts a job that writes content to each machine and returns it as it starts.
func (g *Gate) SendFile(ctx context.Context, who Actor, in SendFileInput, content []byte) (store.Job, error) {
	if g == nil {
		return store.Job{}, ErrDisabled
	}
	if err := g.requireLeader(); err != nil {
		return store.Job{}, err
	}
	in.Name = path.Base(strings.TrimSpace(in.Name))
	in.Path = strings.TrimSpace(in.Path)
	switch {
	case len(content) > MaxSendFile:
		return store.Job{}, fmt.Errorf("%w: a file sent to many machines is at most %d MiB", ErrTooLarge, MaxSendFile>>20)
	case !path.IsAbs(in.Path):
		return store.Job{}, fmt.Errorf("%w: path is absolute: /etc/app/app.conf, or a directory ending in /", ErrBadInput)
	}
	target := in.Path
	if strings.HasSuffix(target, "/") {
		if in.Name == "" || in.Name == "." || in.Name == "/" {
			return store.Job{}, fmt.Errorf("%w: name the file, or give its whole path", ErrBadInput)
		}
		target += in.Name
	}
	target = path.Clean(target)
	if in.Name == "" || in.Name == "." || in.Name == "/" {
		in.Name = path.Base(target)
	}
	p, ok := g.principal(who)
	if !ok || !p.Has("machines:ssh") {
		return store.Job{}, fmt.Errorf("%w: sending files requires the machines:ssh scope%s", ErrForbidden, p.RequestHint())
	}
	machines, err := g.jobMachines(p, JobInput{Machines: in.Machines, Groups: in.Groups, files: true})
	if err != nil {
		return store.Job{}, err
	}
	sum := sha256.Sum256(content)
	now := g.now().UTC()
	j := store.Job{ID: newID(now), Command: "send " + in.Name + " to " + target, Actor: who.Name, Principal: who.Key, Via: who.Via,
		State: store.JobRunning, Created: now,
		File: &store.JobFile{Name: in.Name, Size: int64(len(content)), SHA256: hex.EncodeToString(sum[:]), Path: target}}
	for _, m := range machines {
		j.Results = append(j.Results, store.JobResult{Machine: m, State: "pending"})
	}
	if err := g.d.Store.PutJob(j); err != nil {
		return store.Job{}, ErrEvidenceUnavailable
	}
	_ = g.d.Store.Audit(store.AuditEntry{Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "job_send_file", Target: j.ID,
		Detail: fmt.Sprintf("%s (%d bytes, sha256 %s) to %s on %d machines", in.Name, len(content), j.File.SHA256[:12], target, len(machines))})
	jctx, cancel := context.WithCancel(context.Background())
	rj := &runningJob{job: j, cancel: cancel, done: make(chan struct{})}
	g.jobs.mu.Lock()
	g.jobs.by[j.ID] = rj
	g.jobs.mu.Unlock()
	filed := g.working()
	go func() {
		defer filed()
		g.runFileJob(jctx, who, in.Account, content, rj)
	}()
	return g.jobView(rj), nil
}

// runFileJob writes the file to each machine, jobParallel at a time, and files the job as each ends.
func (g *Gate) runFileJob(ctx context.Context, who Actor, account string, content []byte, rj *runningJob) {
	defer close(rj.done)
	sem := make(chan struct{}, jobParallel)
	var wg sync.WaitGroup
	for i := range rj.job.Results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
			}
			g.sendFileTo(ctx, who, account, content, rj, i)
		}(i)
	}
	wg.Wait()
	rj.mu.Lock()
	rj.job.State, rj.job.Ended = store.JobDone, g.now().UTC()
	if rj.stopped != "" {
		rj.job.State = rj.stopped
	}
	j := rj.job
	j.Results = slices.Clone(rj.job.Results)
	rj.mu.Unlock()
	if err := g.d.Store.PutJob(j); err != nil {
		g.d.Log.Error("job was not filed", "job", j.ID, "err", err)
	}
	g.jobs.mu.Lock()
	delete(g.jobs.by, j.ID)
	g.jobs.mu.Unlock()
	ok := 0
	for _, r := range j.Results {
		if r.State == "ok" {
			ok++
		}
	}
	g.echo.queue(who.Name, fmt.Sprintf("%d machines", len(j.Results)), i18n.T(g.lang(), "%s sent %s to %s: %d of %d machines", who.Name, j.File.Name, j.File.Path, ok, len(j.Results)))
}

// sendFileTo writes the file to the job's i-th machine.
func (g *Gate) sendFileTo(ctx context.Context, who Actor, account string, content []byte, rj *runningJob, i int) {
	update := func(f func(r *store.JobResult)) {
		rj.mu.Lock()
		f(&rj.job.Results[i])
		rj.mu.Unlock()
	}
	machine, file := rj.job.Results[i].Machine, rj.job.File.Path
	if ctx.Err() != nil {
		update(func(r *store.JobResult) { r.State = cmp.Or(rj.stopped, store.JobStopped) })
		return
	}
	start := g.now().UTC()
	update(func(r *store.JobResult) { r.State, r.Started = "running", start })
	n, rec, err := g.uploadFile(ctx, who, machine, account, "", file, bytes.NewReader(content), true)
	update(func(r *store.JobResult) {
		r.Ended = g.now().UTC()
		r.Ms = r.Ended.Sub(start).Milliseconds()
		r.Session, r.Account = rec.ID, rec.Account
		switch {
		case err == nil && n == int64(len(content)):
			r.State, r.Output = "ok", fmt.Sprintf("%d bytes written to %s", n, file)
		case ctx.Err() != nil:
			r.State = cmp.Or(rj.stopped, store.JobStopped)
		case rec.ID == "":
			r.State, r.Error, r.Code = "refused", err.Error(), ErrorCode(err)
		default:
			r.State, r.Error, r.Code = "failed", fmt.Sprint(err), ErrorCode(err)
		}
	})
	rj.mu.Lock()
	j := rj.job
	j.Results = slices.Clone(rj.job.Results)
	rj.mu.Unlock()
	if err := g.d.Store.PutJob(j); err != nil {
		g.d.Log.Warn("job progress was not filed", "job", j.ID, "err", err)
	}
}

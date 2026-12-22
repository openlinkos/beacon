package sshgate

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// Sessions in Kubernetes pods. Beacon's Kubernetes proxy (package kube) records an exec, an attach and a
// port-forward as a session of the channel: indexed with the SSH sessions (their Machine is the
// cluster's store.ClusterTarget, Cluster, Namespace, Pod and Container say where), recorded as
// asciicast v3 (stdin, stdout, stderr and resizes; a port-forward, as a forward, by its metadata),
// watched live, ended by a person, closed by the pause switch and by Recheck when access ends, audited
// and echoed to the chat. The requests and streams the proxy has open are tracked here too, so that the
// pause switch and Recheck close them.

// Kinds of the sessions in pods.
const (
	KindKubeExec        = "kube_exec"
	KindKubeAttach      = "kube_attach"
	KindKubePortForward = "kube_port_forward"
)

// TrackKube remembers how to close a request or a stream who has open through the Kubernetes proxy,
// until the returned function is called: the pause switch closes it, losing the HA lease does, and
// Recheck does once still reports false (who may no longer use the cluster).
func (g *Gate) TrackKube(closer func(), who Actor, still func() bool) func() {
	if g == nil {
		return func() {}
	}
	id := g.seq.Add(1)
	g.mu.Lock()
	g.open[id] = tracked{close: closer, who: who, check: still}
	g.mu.Unlock()
	return func() {
		g.mu.Lock()
		delete(g.open, id)
		g.mu.Unlock()
	}
}

// Echo sends text to the alert chat, as the channel's own messages go.
func (g *Gate) Echo(ctx context.Context, text string) {
	if g != nil {
		g.post(ctx, text)
	}
}

// Language is the language of the channel's messages to the chat.
func (g *Gate) Language() i18n.Lang {
	if g == nil {
		return i18n.EN
	}
	return g.lang()
}

// KubeReady reports why the channel cannot take work from the Kubernetes proxy now: it is not
// configured, this instance is the standby, or access is paused; nil when it can.
func (g *Gate) KubeReady() error {
	if g == nil {
		return ErrDisabled
	}
	if err := g.requireLeader(); err != nil {
		return err
	}
	if g.Paused() {
		return fmt.Errorf("%w since %s; a person resumes it with beacon ssh resume", ErrPaused, g.PausedSince().Format(time.RFC3339))
	}
	return nil
}

// KubeTarget is where a session in a pod runs and what it is: Kind one of KindKubeExec, KindKubeAttach
// and KindKubePortForward; Command the command an exec runs (its words joined), or the ports a
// port-forward reaches; TTY whether it has a terminal, of Cols by Rows when known.
type KubeTarget struct {
	Cluster, Namespace, Pod, Container string
	Kind, Command                      string
	TTY                                bool
	Cols, Rows                         int
	Beacon                             bool // Beacon's own command, for one of its pages: listing or copying a pod's files
}

// where is the target as the record's account names it: namespace/pod, and /container when named.
func (t KubeTarget) where() string {
	w := t.Namespace + "/" + t.Pod
	if t.Container != "" {
		w += "/" + t.Container
	}
	return w
}

// KubeSession is a session in a pod, open: what passes through it is recorded before it passes on.
type KubeSession struct {
	g      *Gate
	s      *session
	target KubeTarget
	start  time.Time
}

// OpenKubeSession starts recording a session in a pod for who: its record is stored and it goes live
// before anything passes. Terminate closes both its connections, when a person ends it or its
// recording takes no more. It fails with ErrEvidenceUnavailable when the recording cannot be made, and
// so nothing may pass.
func (g *Gate) OpenKubeSession(who Actor, t KubeTarget, terminate func()) (*KubeSession, error) {
	if err := g.KubeReady(); err != nil {
		return nil, err
	}
	switch t.Kind {
	case KindKubeExec, KindKubeAttach, KindKubePortForward:
	default:
		return nil, fmt.Errorf("%w: no session kind %q", ErrBadInput, t.Kind)
	}
	now := g.now()
	s := &session{g: g, who: who, cols: t.Cols, rows: t.Rows, pty: t.TTY, rec: store.SessionRecord{ID: newID(now), Agent: who.Name,
		Principal: who.Key, Credential: who.Cred, Via: who.Via, Machine: store.ClusterTarget(t.Cluster), Account: t.where(),
		Cluster: t.Cluster, Namespace: t.Namespace, Pod: t.Pod, Container: t.Container, Started: now.UTC(), Run: who.Run, Reason: who.Reason, Address: who.Address}}
	if t.Kind == KindKubeExec && t.Command != "" {
		s.recordAs = KindKubeExec
		if t.Beacon {
			s.recordAs = store.KindBeacon
		}
	}
	s.terminate = terminate
	s.stop = func(error) { terminate() }
	if err := s.start(t.Kind, t.Command); err != nil {
		return nil, err
	}
	return &KubeSession{g: g, s: s, target: t, start: now}, nil
}

// ID is the session's id.
func (k *KubeSession) ID() string { return k.s.rec.ID }

// Input takes what is sent to the pod, recorded when it is a command's stdin rather than typed into a
// terminal, and reports whether it may pass: not once the
// recording takes no more, which closes the session.
func (k *KubeSession) Input(p []byte) bool { return k.s.input(p) }

// Output records what the pod sends (stdout, or stderr) and reports whether it may pass.
func (k *KubeSession) Output(p []byte, stderr bool) bool {
	_, ok := k.s.output(p, stderr)
	return ok
}

// Resize records the terminal's new size and reports whether it may pass.
func (k *KubeSession) Resize(cols, rows int) bool {
	return k.s.resize(cols, rows)
}

// Traffic counts what passed through a session recorded by its metadata (a port-forward): in to the
// pod, out from it.
func (k *KubeSession) Traffic(in, out int64) {
	k.s.in.Add(in)
	k.s.out.Add(out)
}

// SetPorts names the ports a port-forward reached, as they come to be known.
func (k *KubeSession) SetPorts(ports []string) {
	if len(ports) == 0 {
		return
	}
	cmd := "port-forward " + strings.Join(ports, ",")
	k.s.mu.Lock()
	k.s.rec.Command = cmd
	k.s.mu.Unlock()
	k.g.live.mu.Lock()
	if ls := k.g.live.by[k.s.rec.ID]; ls != nil {
		ls.mu.Lock()
		ls.rec.Command = cmd
		ls.mu.Unlock()
	}
	k.g.live.mu.Unlock()
}

// Transfer files what the console's file manager moved through the session (package kube's files.go):
// a file transfer on record (Operation, Path, Size and, for an upload, SHA256After), and a marker in the
// recording, which holds the command and its errors but not the file's content, as an SFTP session's
// holds none. It comes before Finish.
func (k *KubeSession) Transfer(t store.TransferRecord, err error) {
	cast, _, _ := k.s.parts()
	cast.event("m", fmt.Sprintf("beacon: %s %s, %d bytes", t.Operation, t.Path, t.Size))
	t.Protocol = KindKubeExec
	k.g.writeTransfer(k.s.record(), t, err)
}

// FileMode is a file's permissions as ls shows them (drwxr-xr-x) and its type (file, dir, link or
// other), from its mode bits as stat gives them.
func FileMode(perm uint32) (mode, typ string) { return modeString(perm) }

// Stopped reports whether Beacon closed the session itself (a person ended it, or its recording took no
// more), and why, in the record's words.
func (k *KubeSession) Stopped() string {
	k.s.mu.Lock()
	defer k.s.mu.Unlock()
	return k.s.stopped
}

// Finish files the session as it ended, with the exit status an exec reported (nil when none), and
// returns its record: the transcript beside the recording, the record, the audit log, the chat, and a
// command record for an exec.
func (k *KubeSession) Finish(exit *int) store.SessionRecord {
	defer k.g.working()()
	t := k.s.finish(exit, true)
	rec := t.SessionRecord
	if k.s.recordAs != "" {
		k.g.recordCommand(k.s.who, rec, k.s.recordAs, rec.Command, 0, exit, rec.Ended.Sub(rec.Started).Milliseconds())
	}
	return rec
}

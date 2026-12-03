package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/ctl"
	"github.com/openlinkos/beacon/internal/kube"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
)

// newKube builds the Kubernetes proxy, which records through the SSH channel: none when the channel is
// off.
func newKube(st *store.Store, gate *sshgate.Gate, masterKey []byte, auth *api.Auth, mgr *config.Manager, log *slog.Logger) (*kube.Service, error) {
	if gate == nil {
		return nil, nil
	}
	return kube.New(kube.Deps{Store: st, Gate: gate, Key: masterKey, Auth: auth, Log: log, PublicURL: func() string {
		if c, _ := mgr.Current(); c != nil {
			return c.PublicURL
		}
		return ""
	}})
}

// fileArg is a value given on the command line, or @FILE to read it from a file.
func fileArg(s string) (string, error) {
	path, ok := strings.CutPrefix(s, "@")
	if !ok {
		return s, nil
	}
	b, err := os.ReadFile(path) //nolint:gosec // the person running beacon names the file
	if err != nil {
		return "", err
	}
	return string(b), nil
}

const kubeUsage = `kube list
kube add NAME -server https://HOST:6443 [-ca @FILE | -insecure] [-token @FILE | -client-cert @FILE -client-key @FILE]
         [-impersonate] [-labels k=v,...] [-groups g,...] [-critical] [-note TEXT] [-replace]
kube add NAME -kubeconfig FILE [-context NAME] [...]
kube remove NAME
kube check NAME
kube config NAME [-namespace NS] [-token-file PATH] [-run ALERT/DELIVERY] [-ca @FILE]`

// kubeCmd is beacon kube: Kubernetes clusters whose credentials Beacon keeps.
func kubeCmd(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, kubeUsage)
		return 2
	}
	ctx := context.Background()
	switch args[0] {
	case "list":
		c, ok := dial(stderr)
		if !ok {
			return 1
		}
		list, err := c.Clusters(ctx)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "NAME\tSERVER\tCREDENTIAL\tIMPERSONATE\tCRITICAL\tURL")
		for _, cl := range list {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%t\t%t\t%s\n", cl.Name, cl.Server, cl.Credential.Kind, cl.Impersonate, cl.Critical, cl.URL)
		}
		_ = tw.Flush()
		return 0
	case "add":
		return kubeAdd(ctx, args[1:], stdout, stderr)
	case "remove", "check":
		if len(args) != 2 {
			fmt.Fprintln(stderr, kubeUsage)
			return 2
		}
		c, ok := dial(stderr)
		if !ok {
			return 1
		}
		if args[0] == "remove" {
			if err := c.RemoveCluster(ctx, args[1]); err != nil {
				fmt.Fprintln(stderr, err)
				return 1
			}
			fmt.Fprintf(stdout, "cluster %s removed, with its credential\n", args[1])
			return 0
		}
		res, err := c.CheckCluster(ctx, args[1])
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stdout, "reachable: %t\nauthenticated: %t\n", res.Reachable, res.Authenticated)
		if res.Version != "" {
			fmt.Fprintf(stdout, "version: %s\n", res.Version)
		}
		if res.User != "" {
			fmt.Fprintf(stdout, "the cluster knows Beacon's credential as: %s\n", res.User)
		}
		if res.Problem != "" {
			fmt.Fprintf(stdout, "problem: %s\n", res.Problem)
			return 1
		}
		return 0
	case "config":
		fs := flag.NewFlagSet("kube config", flag.ContinueOnError)
		fs.SetOutput(stderr)
		ns := fs.String("namespace", "", "the context's namespace")
		tokenFile := fs.String("token-file", "", "where kubectl reads the Beacon token from (none: a placeholder to replace)")
		run := fs.String("run", "", "ALERT/DELIVERY: the agent run its requests are for, for the record")
		ca := fs.String("ca", "", "the CA bundle Beacon's own certificate chains to, when not a public one (@FILE)")
		pos, ok := positional(fs, args[1:])
		if !ok || len(pos) != 1 {
			fmt.Fprintln(stderr, "kube config NAME [-namespace NS] [-token-file PATH] [-run ALERT/DELIVERY] [-ca @FILE]")
			return 2
		}
		caPEM, err := fileArg(*ca)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		c, ok := dial(stderr)
		if !ok {
			return 1
		}
		out, err := c.ClusterKubeconfig(ctx, pos[0], ctl.KubeconfigRequest{Namespace: *ns, TokenFile: *tokenFile, Run: *run, CA: caPEM})
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprint(stdout, out)
		return 0
	}
	fmt.Fprintln(stderr, kubeUsage)
	return 2
}

// kubeAdd is beacon kube add.
func kubeAdd(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("kube add", flag.ContinueOnError)
	fs.SetOutput(stderr)
	server := fs.String("server", "", "the API server's https URL")
	ca := fs.String("ca", "", "the PEM bundle its certificate chains to (@FILE); none: the system's roots")
	insecure := fs.Bool("insecure", false, "check no certificate (insecure-skip-tls-verify)")
	tlsName := fs.String("tls-server-name", "", "the name to check its certificate for")
	token := fs.String("token", "", "a bearer token, such as a ServiceAccount's (@FILE)")
	cert := fs.String("client-cert", "", "a client certificate, PEM (@FILE)")
	key := fs.String("client-key", "", "its private key, PEM (@FILE)")
	kubeconfig := fs.String("kubeconfig", "", "a kubeconfig file to take a context's cluster and user from")
	kcContext := fs.String("context", "", "the kubeconfig's context (none: its current context)")
	impersonate := fs.Bool("impersonate", false, "send Impersonate-User and Impersonate-Group naming who acts")
	labels := fs.String("labels", "", "labels, k=v,...")
	groups := fs.String("groups", "", "machine group IDs, g,...")
	critical := fs.Bool("critical", false, "rules select it only by name; only an owner changes it")
	note := fs.String("note", "", "a note")
	replace := fs.Bool("replace", false, "replace a cluster of the same name")
	pos, ok := positional(fs, args)
	if !ok || len(pos) != 1 {
		fmt.Fprintln(stderr, kubeUsage)
		return 2
	}
	in := kube.ClusterInput{Name: pos[0], Server: *server, Insecure: *insecure, TLSServerName: *tlsName, Context: *kcContext,
		Impersonate: *impersonate, Critical: *critical, Note: *note, Replace: *replace}
	var err error
	for _, f := range []struct {
		arg string
		to  *string
	}{{*ca, &in.CA}, {*token, &in.Token}, {*cert, &in.ClientCert}, {*key, &in.ClientKey}} {
		if *f.to, err = fileArg(f.arg); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	}
	if *kubeconfig != "" {
		if in.Kubeconfig, err = fileArg("@" + strings.TrimPrefix(*kubeconfig, "@")); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	}
	if *labels != "" {
		if in.Labels, err = labelsArg(*labels); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	}
	if *groups != "" {
		in.Groups = strings.Split(*groups, ",")
	}
	c, ok := dial(stderr)
	if !ok {
		return 1
	}
	v, err := c.AddCluster(ctx, in)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "cluster %s added; Beacon keeps its credential (%s)\n", v.Name, v.Credential.Kind)
	fmt.Fprintf(stdout, "check it:          beacon kube check %s\n", v.Name)
	fmt.Fprintf(stdout, "let someone use it: beacon access add -name NAME -subjects agent:AGENT -clusters %s -actions kube\n", v.Name)
	fmt.Fprintf(stdout, "a kubeconfig:      beacon kube config %s\n", v.Name)
	return 0
}

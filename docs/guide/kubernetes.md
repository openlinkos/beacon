# Kubernetes clusters

By the end of this page people and agents use a Kubernetes cluster with `kubectl` through Beacon, and none of them holds the cluster's credential. How a request goes:

- `kubectl` sends it to `https://beacon.example.com/k8s/CLUSTER/…` with the caller's own Beacon token;
- Beacon checks the token, the scope `kubernetes:access` and an access rule that lets the caller use the cluster;
- Beacon sends the request on to the cluster's API server with the credential it keeps, and passes the answer back;
- the request goes in the audit log, and an exec, an attach or a port-forward is recorded as a session.

Beacon's job here is the channel and the record, not policy. A person or an agent may use a cluster or not; what they may do inside it is the cluster's own RBAC, for the identity Beacon keeps or, with [impersonation](#impersonation), for each person and agent. The pause switch stops everything. Afterwards, a person or an agent reads in the record what was done.

You need:

- Beacon running with the SSH channel on: the proxy records exec and port-forward sessions with it ([Turn it on](machines.md#turn-it-on)). With `-ssh-listen off`, the proxy answers `kube.unavailable`.
- Beacon's public URL set (**Settings › General**), which the kubeconfigs Beacon writes point at.
- `kubectl` 1.30 or later for exec and attach, and 1.31 or later (with a cluster of 1.31 or later) for port-forward over WebSocket. Older `kubectl` port-forwards over SPDY, which Beacon also relays.
- If Beacon sits behind a reverse proxy, the proxy must pass WebSocket upgrades on `/k8s/`, as it does for the console's terminal.

## Add a cluster {#add-a-cluster}

Beacon keeps one credential for each cluster: a bearer token (a ServiceAccount's, say) or a client certificate and its key. Give the identity the rights you want people and agents to have through Beacon; for read and write access across the cluster, a ServiceAccount bound to `cluster-admin` or a narrower ClusterRole of your own:

```bash
kubectl -n kube-system create serviceaccount beacon
kubectl create clusterrolebinding beacon --clusterrole=edit --serviceaccount=kube-system:beacon
kubectl -n kube-system create token beacon --duration=8760h > beacon.token
```

Then, on the centre:

```bash
docker exec beacon beacon kube add prod -server https://k8s.example.com:6443 -ca @/data/prod-ca.pem -token @/data/beacon.token \
  -labels env=prod -note "Production"
```

Or import a kubeconfig: Beacon takes one context's cluster and user (`-context`, or its current context). A user that gets its credential from an `exec` or `auth-provider` plugin (`aws`, `gke-gcloud-auth-plugin`, `kubelogin`) is refused with `kube.plugin`: Beacon keeps a credential itself and runs nothing. A kubeconfig that names files is refused too; `kubectl config view --raw --flatten --minify --context NAME` writes one with them embedded.

```bash
docker exec beacon beacon kube add staging -kubeconfig /data/staging.kubeconfig -context staging
```

In the console, **Kubernetes clusters › Add cluster** takes the same. Through the API: `POST /api/v1/kubernetes/clusters` ([API reference](../reference/api.md#kubernetes-clusters)).

- The credential is sealed with the master key and never shown again: views say only its kind and that it is set. A new one replaces it (`PATCH`, or **Credential** in the cluster's drawer).
- Without a CA bundle Beacon checks the API server's certificate against the system's roots; `insecure_skip_tls_verify` checks none, and says so wherever the cluster is shown.
- Adding, changing and removing a cluster takes `machines:write` with access to all machines, as changing machines does. A critical (core) cluster, or the mark itself, takes an owner. A cluster at this host's own address or link (`localhost`, `127.0.0.1`, `169.254.…`) is added only by `beacon kube` on the host, and Beacon checks the address it reached too.
- Clusters sit in machine groups and carry labels, as machines do, so that access rules select them the same way.
- Each change is in the audit log (`cluster_add`, `cluster_update`, `cluster_remove`, without the credential) and echoed to the chat.

**Check** (`beacon kube check prod`, `POST /api/v1/kubernetes/clusters/prod/check`) asks the cluster for `/version`, then `/api` and a SelfSubjectReview with the credential Beacon keeps, and says whether it is reachable, whether it took the credential, its version and who it knows the credential as.

## Let people and agents use it {#access}

An access rule lets its subjects use the clusters it selects, as it lets them use its machines. It selects clusters as it selects machines: all of them, by name, by machine group or by label, critical ones included.

```bash
docker exec beacon beacon access add -name "on call: production clusters" -subjects group:oncall,agent:claude-code \
  -clusters label:env=prod
```

In the console, an access rule's form has **Kubernetes clusters** beside **Machines**.

- People need the scope `kubernetes:access`, which the on-call, operator and owner roles give; an agent, its preset within its owner's role.
- An owner uses every cluster. Anyone else needs a rule; an agent needs a rule of its own and its owner must be able to use the cluster too.
- An OAuth sign-in (MCP) never reaches a cluster: `kubectl` takes an agent's static token.
- Taking access away closes what is open at once: a watch, an exec, an attach, a port-forward. So do removing the cluster, the agent or its token, and the pause switch, which refuses every request with `kube.paused` until a person resumes it ([Stop an agent, pause everything](stop.md)).

## Use it with kubectl {#kubectl}

An agent needs nothing new: its Beacon token and the cluster's URL through Beacon. The URL is `https://`: kubectl sends a token over HTTPS only.

```bash
kubectl --server https://beacon.example.com/k8s/prod --token "$BEACON_TOKEN" get pods -A
```

For a kubeconfig, `GET /api/v1/kubernetes/clusters/prod/kubeconfig` (or `beacon kube config prod`) writes one whose server is `https://beacon.example.com/k8s/prod`. Beacon never shows a token again once it is made, so the kubeconfig has a placeholder for the agent's own token, or reads it from a file with `?token_file=PATH`:

```bash
curl -s -H "Authorization: Bearer $BEACON_TOKEN" \
  "https://beacon.example.com/api/v1/kubernetes/clusters/prod/kubeconfig?token_file=$HOME/.beacon/token&namespace=web" > ~/.kube/beacon-prod
KUBECONFIG=~/.kube/beacon-prod kubectl get deploy
```

A person downloads one from the cluster's drawer in the console (**Download kubeconfig**). It holds a credential of their own for `kubectl` (`lbk_…`), for that cluster alone, valid for 12 hours. Issuing it takes a recent sign-in, and it ends with the person's sessions: a new password, signing out everywhere or disabling the account ends it.

An agent woken for an alert can name its run, so that the record ties its requests to it:

- put `/run/ALERT/DELIVERY` after the cluster in the server (`?run=ALERT/DELIVERY` when asking for the kubeconfig);
- or send the `X-Beacon-Run: ALERT/DELIVERY` header, which also takes one id of the agent's own.

`X-Beacon-Reason` says why, in one line. The request's record, and its sessions in pods, keep both as given, as the REST API, MCP and the SSH channel do ([Pass the run back](on-call.md#pass-the-run-back)). Neither header goes on to the cluster.

When Beacon refuses a request, `kubectl` prints Beacon's reason as the cluster's own errors are printed:

```
Error from server (Forbidden): beacon: no access rule lets alice / claude-code use cluster prod (a rule that selects the cluster); clusters you may use: staging
```

## Work in the console {#console}

A person works with a cluster in the browser too, as with Headlamp, Lens or the Kubernetes Dashboard. **Kubernetes clusters** lists the clusters; **Open**, beside one you may use, opens its pages:

- **Its objects, kind by kind** (`/workspace/clusters/prod/pods`): namespaces, nodes and events; pods, Deployments, StatefulSets, DaemonSets, Jobs and CronJobs; Services and Ingresses; ConfigMaps and Secrets.

  A list has the columns `kubectl get` prints, as the cluster's API server prints them (a pod's ready containers, status, restarts, age and node). It is filtered by namespace and searched by name. A list of Secrets has their names, types and how many values they hold, never the values.
- **An object's page**: its YAML, as `kubectl get -o yaml` shows it, without the managed fields.
  - **Edit** shows the object as JSON, which **Apply** sends as it is, an update as `kubectl replace` sends one: the cluster refuses it if the object changed since it was read.
  - **Delete** asks first, as any console does.
  - A Deployment or a StatefulSet has **Scale**; a Deployment, a StatefulSet or a DaemonSet has **Restart**, which changes its pod template as `kubectl rollout restart` does.
- **A pod's logs**: choose the container, how many of the last lines, the previous container's logs and timestamps; **Follow** streams them as `kubectl logs -f` does; search keeps the lines that match; **Download** saves the whole log.
- **A terminal in a pod**: a shell in the container you choose (`sh` unless you name another command), in the same terminal as the machines' terminal, with your font and theme.
- **A pod's files** (**Files** on the pod's page, or beside a container): browse the container's directories from its working directory, download a file and upload files (chosen or dropped, each with its progress), as the machines' file manager does.

  A container speaks no SFTP, so Beacon runs a command in it for each, as `kubectl cp` runs `tar` there: `sh` with `stat` (or `ls` without it) to list, `cat` to read, `head -c` to write. A container without a shell, a distroless or `scratch` image, cannot be browsed this way, and the page says so: add an ephemeral container with one (`kubectl debug`).

  Through the API: `GET /api/v1/kubernetes/clusters/prod/pods/NAMESPACE/POD/files` and `…/files/content` ([API reference](../reference/api.md#kubernetes-clusters)), with the scope `kubernetes:access`. Agents use `kubectl cp` and `kubectl exec` through Beacon, recorded the same way.

Every one of these is a request through the same proxy as `kubectl`'s, for you, by the console's way to it: `/api/v1/kubernetes/clusters/prod/proxy/…`, the Kubernetes API's own path under the cluster ([API reference](../reference/api.md#kubernetes-clusters)). It takes only your console session, from Beacon's own pages, with the session's secret on every request, reads too. So no other page, and no link followed to it, gets anything of a cluster. From there it is `kubectl`'s way:

- the same checks: the scope `kubernetes:access`, an access rule that selects the cluster, and the pause switch;
- the same credential, the one Beacon keeps, which the browser never sees;
- the same record:
  - each request an audit entry (`kube_request`, via `console`), a write with its body and Secrets' values redacted;
  - the terminal a session of kind `kube_exec`, recorded, watched live and ended in **Sessions**, replayed there and on the timeline;
  - each listing, download and upload of the file manager an exec of its own, with the user agent `beacon-file-manager`: a session of kind `kube_exec` with its command, its errors and its exit status, and a command record;
  - for each file moved, a file transfer (**File transfers**, through `Exec in a pod`), an upload's with the SHA-256 of what was written. The recording keeps a listing as it came, and of a file only a marker with how many bytes passed, as an SFTP session keeps none of a file.

What a cluster lets you do is its RBAC's, for the identity Beacon keeps or, with impersonation, for you: Beacon adds no rule of its own. The YAML shows a Secret's values as `kubectl get -o yaml` does, encoded, when the cluster lets you read them.

An edit is JSON because the Kubernetes API takes JSON as it is, and the record keeps a write's body only as JSON. Beacon writes the YAML you read itself, without a library, and does not read YAML back.

On the timeline, a request to a cluster, a session in a pod and a command there name the `cluster` and carry a `page`, the console's page of what they touched: the object a request named, a pod's logs for its logs, the kind it listed, the session's pod, or the cluster. **Open in the cluster** follows it.

## What is recorded {#record}

Everything is read through the routes the record already has, so a person or an agent can reconstruct what happened:

- **Every request** is an audit entry (`GET /api/v1/audit?action=kube_request&target=cluster:prod`) with who (the person, or `person / agent`) and `via` `kube` (`console` for the console's). Its `kube` field holds:
  - the cluster, and the verb as Kubernetes reads it (`get`, `list`, `watch`, `create`, `patch`, `delete`…);
  - the API group, version, resource, subresource, namespace and name, and the path;
  - the status the cluster answered, the duration and the bytes;
  - the agent run and the `kubectl` version.

  A refused request has the code Beacon refused it with.
- **Watches and logs followed** have an entry as they start (`kube_stream`) and one as they end, with how long they streamed.
- **Writes** (`create`, `update`, `patch`, `delete`) keep their body, as JSON. Every Secret's `data` and `stringData` values, the `kubectl.kubernetes.io/last-applied-configuration` annotation of a Secret (which repeats them), every value of a JSON patch to a Secret and every TokenReview's token are replaced by `(redacted)`. A body over 128 KiB, or not JSON (protobuf, YAML), is not kept; `body_omitted` says why. Answers are never kept.
- **exec and attach** are sessions of the bastion (kind `kube_exec` or `kube_attach`, machine `cluster:prod`, with `namespace`, `pod` and `container`). They are recorded as asciicast v3 with what was typed (stdin), printed (stdout and stderr) and every resize, and the exit status.

  They show in **Sessions**, can be watched live and ended there (`POST /api/v1/sessions/{id}/terminate`), and replay as SSH sessions do. The command an exec runs is a command record (`GET /api/v1/commands?kind=kube_exec`). Nothing passes unrecorded: a recording that cannot be written, or reaches its 16 MiB limit, closes the session.
- **port-forward** is a session of kind `kube_port_forward` with its pod, its duration and the bytes each way. Its data is not read. The ports are recorded when the request names them; `kubectl` names them inside its SPDY streams, which Beacon passes without reading, so for `kubectl port-forward` the record has the pod but not the port.

The audit entries' detail, path and body are shown to owners and to whoever may use the cluster with a scope that reads sessions; anyone else with `status:read` sees who did what to which resource, without them. Sessions in pods are seen by owners and by whoever a rule gives the cluster.

`kubectl get secret` shows a Secret's values to whoever the cluster's RBAC lets read Secrets: Beacon does not record answers, so they are not in the record either, but it does not hide them from the caller. Give the identity Beacon keeps (or, with impersonation, each person and agent) only the Secrets they need.

## Impersonation {#impersonation}

With **impersonate** on (`-impersonate`, `"impersonate": true`), Beacon sends each request as who acts, so the cluster's own RBAC can apply to each person and agent:

| Who | `Impersonate-User` | `Impersonate-Group` |
| --- | --- | --- |
| A person | `beacon:NAME` | `beacon:people`, and `beacon:group:GROUP` for each of their groups |
| An agent | `beacon:agent:NAME` | `beacon:agents`, `beacon:agents-of:OWNER` |
| A token of its own | `beacon:token:NAME` | `beacon:tokens` |

The caller's own `Impersonate-*` headers never reach the cluster. The identity Beacon keeps needs the right to impersonate, and the impersonated names need bindings of their own:

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: beacon-impersonator
rules:
  - apiGroups: [""]
    resources: ["users", "groups"]
    verbs: ["impersonate"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: beacon-impersonator
roleRef: {apiGroup: rbac.authorization.k8s.io, kind: ClusterRole, name: beacon-impersonator}
subjects:
  - {kind: ServiceAccount, name: beacon, namespace: kube-system}
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: beacon-agents-view
roleRef: {apiGroup: rbac.authorization.k8s.io, kind: ClusterRole, name: view}
subjects:
  - {kind: Group, name: "beacon:agents", apiGroup: rbac.authorization.k8s.io}
```

## Limits {#limits}

- exec and attach over SPDY (`kubectl` before 1.30, or with `KUBECTL_REMOTE_COMMAND_WEBSOCKETS=false`) are refused with `kube.spdy`: Beacon records them only over WebSocket.
- Upgrades other than a pod's exec, attach and port-forward (a WebSocket to a service through `proxy`) are refused with `kube.upgrade`; plain `proxy` requests pass and are recorded.
- A session in a pod cannot be shared; it can be watched and ended.
- The console browses the kinds listed in [Work in the console](#console); others, custom resources among them, are reached with `kubectl`. It has no port-forward and no attach to a running container; `kubectl port-forward` and `attach` through Beacon do these, recorded as above.
- A pod's file manager lists, downloads and uploads; it does not rename, move, remove or edit files, or download a directory as an archive, as the machines' does, and an upload keeps the SHA-256 of what was written but not a diff. `kubectl exec` and `kubectl cp` through Beacon do the rest, recorded as above. It needs `sh` in the container, with `cat` and `head` (`stat` for sizes, times and permissions; without it, `ls` gives the names alone).
- The console's terminal finds the session it opened among your live sessions in the pod, to link to it; with two shells open in the same container, the link may name the other.

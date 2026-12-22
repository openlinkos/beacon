# Kubernetes clusters

Use a Kubernetes cluster with `kubectl` through Beacon, which keeps the cluster's credential: the people and agents who use it do not hold it.

You need:

- Beacon running with the SSH channel on ([Turn it on](machines.md#turn-it-on)). With `-ssh-listen off`, the proxy answers `kube.unavailable`.
- Beacon's public URL set (**System settings › General**), which the kubeconfigs Beacon writes point at.
- `kubectl` 1.30 or later for exec and attach, and 1.31 or later (with a cluster of 1.31 or later) for port-forward over WebSocket. Older `kubectl` port-forwards over SPDY, which Beacon also relays.
- If Beacon sits behind a reverse proxy, the proxy must pass WebSocket upgrades on `/k8s/`.

## Add a cluster {#add-a-cluster}

Beacon keeps one credential for each cluster: a bearer token (a ServiceAccount's, say) or a client certificate and its key. Give the identity the rights you want people and agents to have through Beacon. The ServiceAccount below is bound to `edit`, which reads and changes most objects in every namespace; bind it to `cluster-admin` for the whole cluster, or to a narrower ClusterRole of your own:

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

Or import a kubeconfig: Beacon takes one context's cluster and user (`-context`, or its current context). A user that gets its credential from an `exec` or `auth-provider` plugin (`aws`, `gke-gcloud-auth-plugin`, `kubelogin`) is refused with `kube.plugin`. A kubeconfig that names files is refused too; `kubectl config view --raw --flatten --minify --context NAME` writes one with them embedded.

```bash
docker exec beacon beacon kube add staging -kubeconfig /data/staging.kubeconfig -context staging
```

In the console: **Add cluster**, or **Import kubeconfig**, on **Kubernetes clusters**. Through the API: `POST /api/v1/kubernetes/clusters` ([API reference](../reference/api.md#kubernetes-clusters)).

- The credential is sealed with the master key and never shown again. A new one replaces it (`PATCH`, or **Credential** in **Edit** on the cluster's page).
- A kept token goes only to the server it was saved for. Give it again when you change the API server's host or port, its CA bundle or its TLS server name, or turn the certificate check off. A client certificate stays.
- Without a CA bundle Beacon checks the API server's certificate against the system's roots; `insecure_skip_tls_verify` checks none.
- Adding, changing and removing a cluster takes `machines:write` with access to all machines. A critical (core) cluster, or the mark itself, takes an owner. A cluster at this host's own address or link (`localhost`, `127.0.0.1`, `169.254.…`) is added only by `beacon kube` on the host.
- Clusters sit in machine groups and carry labels, for access rules to select them by.
- Each change is in the audit log (`cluster_add`, `cluster_update`, `cluster_remove`, without the credential) and echoed to the chat.

**Check connection** (`beacon kube check prod`, `POST /api/v1/kubernetes/clusters/prod/check`) says whether it is reachable, whether it took the credential, its version and who it knows the credential as.

## Let people and agents use it {#access}

Access rules select clusters as they select machines: all of them, by name, by machine group or by label, critical ones included.

```bash
docker exec beacon beacon access add -name "production clusters" -subjects group:ops,agent:claude-code \
  -clusters label:env=prod
```

In the console, an access rule's form has **Kubernetes clusters**.

- People need the scope `kubernetes:access`, which the user, operator and owner roles give; an agent, its preset within its owner's role.
- An owner uses every cluster. Anyone else needs a rule; an agent needs a rule of its own and its owner must be able to use the cluster too.
- An OAuth sign-in (MCP) never reaches a cluster: `kubectl` takes an agent's static token.
- Taking access away closes what is open at once: a watch, an exec, an attach, a port-forward. So do removing the cluster, the agent or its token, and the pause switch, which refuses every request with `kube.paused` until a person resumes it ([Pause access](stop.md)).

## Use it with kubectl {#kubectl}

A person downloads a kubeconfig from the cluster's page in the console (**Download kubeconfig**). It holds a credential of their own for `kubectl` (`lbk_…`), for that cluster alone, valid for 12 hours. Issuing it takes a recent sign-in; a new password, signing out everywhere or disabling the account ends it.

An agent uses its own Beacon token, and the URL must be `https://`:

```bash
kubectl --server https://beacon.example.com/k8s/prod --token "$BEACON_TOKEN" get pods -A
```

For a kubeconfig, `GET /api/v1/kubernetes/clusters/prod/kubeconfig` (or `beacon kube config prod`) writes one whose server is `https://beacon.example.com/k8s/prod`. It has a placeholder for the agent's own token, or reads it from a file with `?token_file=PATH`:

```bash
curl -s -H "Authorization: Bearer $BEACON_TOKEN" \
  "https://beacon.example.com/api/v1/kubernetes/clusters/prod/kubeconfig?token_file=$HOME/.beacon/token&namespace=web" > ~/.kube/beacon-prod
KUBECONFIG=~/.kube/beacon-prod kubectl get deploy
```

An agent notified of an alert can name its run:

- put `/run/ALERT/DELIVERY` after the cluster in the server (`?run=ALERT/DELIVERY` when asking for the kubeconfig);
- or send the `X-Beacon-Run: ALERT/DELIVERY` header, which also takes one id of the agent's own.

`X-Beacon-Reason` says why, in one line. The request's record, and its sessions in pods, keep both as given ([Pass the run back](on-call.md#pass-the-run-back)). Neither header goes on to the cluster.

When Beacon refuses a request, `kubectl` prints its reason:

```
Error from server (Forbidden): beacon: no access rule lets alice / claude-code use cluster prod (a rule that selects the cluster); clusters you may use: staging
```

## Work in the console {#console}

On **Kubernetes clusters**, open a cluster you may use. **Objects** has:

- **Its objects, kind by kind** (`/workspace/clusters/prod/pods`): namespaces, nodes and events; pods, Deployments, StatefulSets, DaemonSets, Jobs and CronJobs; Services and Ingresses; ConfigMaps and Secrets. Filter by namespace and search by name. A list of Secrets has their names, types and how many values they hold.
- **An object's page** shows its YAML, under **YAML**, without the managed fields.
  - **Edit** changes the object as JSON, and **Apply** sends it, as `kubectl replace` does: the cluster refuses it if the object changed since it was read.
  - **Delete**, in the **…** menu, asks first.
  - A Deployment or a StatefulSet has **Scale**; a Deployment, a StatefulSet or a DaemonSet has **Restart**, as `kubectl rollout restart` does.
- **A pod's logs**, under **Logs**: choose the container, how many of the last lines, the previous container's logs and timestamps; **Follow** streams them; **Download** saves the whole log.
- **A terminal in a pod**, under **Terminal**: a shell in the container you choose, `sh` unless you name another command.
- **A pod's files**, under **Files**: browse directories, download and upload files.

  Beacon runs commands such as `sh` and `cat` in the container for this. A container without a shell, a distroless or `scratch` image, cannot be browsed: add an ephemeral container with one (`kubectl debug`).

  Through the API: `GET /api/v1/kubernetes/clusters/prod/pods/NAMESPACE/POD/files` and `…/files/content` ([API reference](../reference/api.md#kubernetes-clusters)), with the scope `kubernetes:access`. Agents use `kubectl cp` and `kubectl exec` through Beacon.

The console sends these requests for you through `/api/v1/kubernetes/clusters/prod/proxy/…` ([API reference](../reference/api.md#kubernetes-clusters)), with the same checks as `kubectl`'s. It takes only your console session, from Beacon's own pages. On record:

- each request is an audit entry (`kube_request`, via `console`), a write with its body and Secrets' values redacted;
- the terminal is a session of kind `kube_exec`, and each line entered in it is a command record;
- each listing, download and upload of the file manager is a session of kind `kube_exec` (user agent `beacon-file-manager`) and a command record of kind `beacon`;
- each file moved is a file transfer, an upload's with its SHA-256. The recording keeps none of a file's contents.

What a cluster lets you do is its RBAC's, for the identity Beacon keeps or, with [impersonation](#impersonation), for you. The YAML shows a Secret's values, encoded, when the cluster lets you read them.

## What is recorded {#record}

- **Every request** is an audit entry (`GET /api/v1/audit?action=kube_request&target=cluster:prod`) with who (the person, or `person / agent`) and `via` `kube` (`console` for the console's). Its `kube` field holds:
  - the cluster, and the verb as Kubernetes reads it (`get`, `list`, `watch`, `create`, `patch`, `delete`…);
  - the API group, version, resource, subresource, namespace and name, and the path;
  - the status the cluster answered, the duration and the bytes;
  - the agent run and the `kubectl` version.

  A refused request has the code Beacon refused it with.
- **Watches and logs followed** have an entry as they start (`kube_stream`) and one as they end, with how long they streamed.
- **Writes** (`create`, `update`, `patch`, `delete`) keep their body, as JSON. Every Secret's `data` and `stringData` values, the `kubectl.kubernetes.io/last-applied-configuration` annotation of a Secret, every value of a JSON patch to a Secret and every TokenReview's token are replaced by `(redacted)`. A body over 128 KiB, or not JSON (protobuf, YAML), is not kept; `body_omitted` says why. Answers are never kept.
- **exec and attach** are sessions of the bastion (kind `kube_exec` or `kube_attach`, machine `cluster:prod`, with `namespace`, `pod` and `container`). They are recorded as asciicast v3 with what was printed (stdout and stderr), every resize and the exit status. What is typed into a terminal is not recorded; without a terminal, stdin is in the transcript. An attach has a terminal only when the container has one (`tty: true` in the pod). Beacon reads the pod to find out, so its identity needs `get` on `pods`; when it cannot read the pod, what is typed is recorded.

  They can be watched live, ended (`POST /api/v1/sessions/{id}/terminate`) and replayed in **Sessions**. The command an exec runs is a command record (`GET /api/v1/commands?kind=kube_exec`). A recording that cannot be written, or reaches its 16 MiB limit, closes the session.
- **port-forward** is a session of kind `kube_port_forward` with its pod, its duration and the bytes each way. Its data is not read. For `kubectl port-forward` the record has the pod but not the port.

The audit entries' detail, path and body are shown to owners and to whoever may use the cluster with a scope that reads sessions; anyone else with `status:read` sees who did what to which resource, without them. Sessions in pods are seen by owners and by whoever a rule gives the cluster.

`kubectl get secret` shows a Secret's values to whoever the cluster's RBAC lets read Secrets. Give the identity Beacon keeps (or, with impersonation, each person and agent) only the Secrets they need.

## Impersonation {#impersonation}

With impersonation on (**Impersonate whoever acts, for the cluster's RBAC** in the console, `-impersonate`, or `"impersonate": true`), Beacon sends each request as who acts, so the cluster's own RBAC can apply to each person and agent:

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

- exec and attach over SPDY (`kubectl` before 1.30, or with `KUBECTL_REMOTE_COMMAND_WEBSOCKETS=false`) are refused with `kube.spdy`.
- Upgrades other than a pod's exec, attach and port-forward (a WebSocket to a service through `proxy`) are refused with `kube.upgrade`; plain `proxy` requests pass.
- A cluster that answers an exec or an attach in a protocol Beacon cannot record is refused with `kube.upgrade` (502).
- A malformed message from the client or the cluster ends an exec or an attach; `error` in the request's record says why.
- A session in a pod cannot be shared.
- The console browses the kinds listed in [Work in the console](#console); others, custom resources among them, are reached with `kubectl`. It has no port-forward and no attach to a running container: use `kubectl port-forward` and `kubectl attach` through Beacon.
- A pod's file manager does not rename, move, remove or edit files, or download a directory as an archive, and an upload keeps no diff: use `kubectl exec` and `kubectl cp` through Beacon. It needs `sh`, `cat`, `head`, and `stat` or `ls` in the container (`ls` gives no sizes, times or permissions).
- With two shells open in the same container, the console's terminal may link to the other's session.

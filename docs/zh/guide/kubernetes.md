---
sourceHash: sha256-dbfa10bd
---

# Kubernetes 集群

通过 Beacon 用 `kubectl` 使用 Kubernetes 集群，集群的凭据由 Beacon 保存，人和 Agent 不需要持有凭据。

你需要：

- Beacon 已经运行，并且打开了 SSH 服务（[打开 SSH 服务](machines.md#turn-it-on)）。使用 `-ssh-listen off` 时，代理会返回 `kube.unavailable`。
- 已设置 Beacon 的公开地址（**系统设置 › 常规**），Beacon 生成的 kubeconfig 会使用这个地址。
- exec 和 attach 需要 `kubectl` 1.30 或更高版本；通过 WebSocket 转发端口需要 `kubectl` 和集群都是 1.31 或更高版本。更早的 `kubectl` 用 SPDY 转发端口，Beacon 也支持。
- 如果 Beacon 在反向代理后面，反向代理要在 `/k8s/` 上放行 WebSocket 升级。

## 添加集群 {#add-a-cluster}

Beacon 为每个集群保存一个凭据：一个 bearer 令牌（例如 ServiceAccount 的令牌），或者一张客户端证书和它的私钥。先给这个身份分配人和 Agent 需要的权限。下面的 ServiceAccount 绑定到 `edit`，可以读写每个命名空间里的大多数对象；要管理整个集群，绑定到 `cluster-admin`；要缩小范围，绑定到自己定义的 ClusterRole：

```bash
kubectl -n kube-system create serviceaccount beacon
kubectl create clusterrolebinding beacon --clusterrole=edit --serviceaccount=kube-system:beacon
kubectl -n kube-system create token beacon --duration=8760h > beacon.token
```

然后在中心上运行：

```bash
docker exec beacon beacon kube add prod -server https://k8s.example.com:6443 -ca @/data/prod-ca.pem -token @/data/beacon.token \
  -labels env=prod -note "Production"
```

也可以导入一个 kubeconfig：Beacon 只取其中一个上下文的集群和用户（用 `-context` 指定，否则用当前上下文）。通过 `exec` 或 `auth-provider` 插件获取凭据的用户（`aws`、`gke-gcloud-auth-plugin`、`kubelogin`）会被拒绝，错误码是 `kube.plugin`。引用了文件的 kubeconfig 也会被拒绝；用 `kubectl config view --raw --flatten --minify --context NAME` 可以生成把文件内容内嵌进去的版本。

```bash
docker exec beacon beacon kube add staging -kubeconfig /data/staging.kubeconfig -context staging
```

在控制台里，在 **Kubernetes 集群**页点**添加集群**或**导入 kubeconfig**。API 是 `POST /api/v1/kubernetes/clusters`（[API 参考](../reference/api.md#kubernetes-clusters)）。

- 凭据用主密钥加密，保存后不再显示。新的凭据会替换旧的（`PATCH`，或者在集群详情里点**编辑**，修改**凭据**）。
- 保存的令牌只发往保存时的服务器。修改 API 服务器的主机或端口、CA 证书、TLS 服务器名称，或关闭证书检查时，要重新填写令牌。客户端证书不用重新填写。
- 不提供 CA 证书时，Beacon 用系统根证书检查 API 服务器的证书；`insecure_skip_tls_verify` 表示不检查证书。
- 添加、修改和移除集群需要 `machines:write`，并且能访问全部机器。核心集群和核心标记本身，只有所有者能修改。地址是 Beacon 主机自身或链路本地地址的集群（`localhost`、`127.0.0.1`、`169.254.…`）只能用主机上的 `beacon kube` 添加。
- 集群可以放进机器分组、带标签，供授权规则选择。
- 每次修改都记入操作日志（`cluster_add`、`cluster_update`、`cluster_remove`，不含凭据），并同步到告警群。

**检测连接**（`beacon kube check prod`，`POST /api/v1/kubernetes/clusters/prod/check`）报告集群能否连接、是否接受这个凭据、集群的版本，以及这个凭据在集群里的身份。

## 授权使用 {#access}

授权规则选择集群的方式和选择机器一样：全部、按名称、按机器分组或按标签，核心集群也包括在内。

```bash
docker exec beacon beacon access add -name "production clusters" -subjects group:ops,agent:claude-code \
  -clusters label:env=prod
```

在控制台里，授权规则的表单有 **Kubernetes 集群**。

- 人需要 `kubernetes:access` 作用域，普通用户、操作员和所有者角色都有；Agent 由自己的角色决定，并受所有者角色的限制。
- 所有者能使用每个集群。其他人需要一条授权规则；Agent 需要自己的规则，它的所有者也必须能使用这个集群。
- 通过 OAuth 登录（MCP）不能使用集群：`kubectl` 使用 Agent 的静态令牌。
- 收回权限会立即关闭正在进行的 watch、exec、attach 和端口转发。移除集群、Agent 或它的令牌，以及暂停访问，也会关闭；暂停期间每个请求都会以 `kube.paused` 被拒绝，直到有人恢复（[暂停访问](stop.md)）。

## 用 kubectl 连接 {#kubectl}

人在控制台的集群详情里点**下载 kubeconfig**。其中的 `kubectl` 凭据（`lbk_…`）属于这个人，只能用于这一个集群，12 小时内有效。签发时需要最近登录过；修改密码、在所有地方退出登录或停用账号，都会让它失效。

Agent 使用自己的 Beacon 令牌，服务器地址必须是 `https://`：

```bash
kubectl --server https://beacon.example.com/k8s/prod --token "$BEACON_TOKEN" get pods -A
```

Agent 需要 kubeconfig 时，用 `GET /api/v1/kubernetes/clusters/prod/kubeconfig`（或 `beacon kube config prod`）生成，它的服务器地址是 `https://beacon.example.com/k8s/prod`。其中的令牌是一个占位符，要换成 Agent 自己的令牌，或者用 `?token_file=PATH` 让它从文件读取：

```bash
curl -s -H "Authorization: Bearer $BEACON_TOKEN" \
  "https://beacon.example.com/api/v1/kubernetes/clusters/prod/kubeconfig?token_file=$HOME/.beacon/token&namespace=web" > ~/.kube/beacon-prod
KUBECONFIG=~/.kube/beacon-prod kubectl get deploy
```

收到告警通知的 Agent 可以写明这次运行：

- 在服务器地址里集群名后面加上 `/run/ALERT/DELIVERY`（获取 kubeconfig 时用 `?run=ALERT/DELIVERY`）；
- 或者发送 `X-Beacon-Run: ALERT/DELIVERY` 请求头，也可以填 Agent 自己的一个 ID。

`X-Beacon-Reason` 用一行说明原因。两者会原样记在请求和 Pod 会话的记录里（[授权 Agent 处理告警](on-call.md#pass-the-run-back)），不会转发给集群。

Beacon 拒绝请求时，`kubectl` 会打印原因：

```
Error from server (Forbidden): beacon: no access rule lets alice / claude-code use cluster prod (a rule that selects the cluster); clusters you may use: staging
```

## 在控制台里操作 {#console}

在 **Kubernetes 集群**页打开一个你能使用的集群，**对象**里有：

- **按类型列出对象**（`/workspace/clusters/prod/pods`）：命名空间、节点和事件；Pod、Deployment、StatefulSet、DaemonSet、Job 和 CronJob；Service 和 Ingress；ConfigMap 和 Secret。可以按命名空间筛选、按名称搜索。Secret 的列表只显示名称、类型和值的个数。
- **对象的详情**：在 **YAML** 里显示 YAML，不含 managed fields。
  - **编辑**以 JSON 修改对象，**应用**提交修改，和 `kubectl replace` 一样：对象在读取之后被改过时，集群会拒绝。
  - **…** 菜单里的**删除**需要确认。
  - Deployment 和 StatefulSet 有**伸缩**；Deployment、StatefulSet 和 DaemonSet 有**重启**，和 `kubectl rollout restart` 一样。
- **Pod 的日志**（**日志**）：选择容器、最后多少行、上一个容器的日志和时间戳；**持续跟随**持续输出；**下载**保存完整的日志。
- **Pod 里的终端**（**终端**）：在你选择的容器里打开一个 shell，默认是 `sh`，也可以填其他命令。
- **Pod 的文件**（**文件**）：浏览目录、下载文件、上传文件。

  Beacon 在容器里运行 `sh`、`cat` 等命令来读写文件。没有 shell 的容器（distroless 或 `scratch` 镜像）不能浏览文件，请添加一个带 shell 的临时容器（`kubectl debug`）。

  API：`GET /api/v1/kubernetes/clusters/prod/pods/NAMESPACE/POD/files` 和 `…/files/content`（[API 参考](../reference/api.md#kubernetes-clusters)），需要 `kubernetes:access`。Agent 通过 Beacon 使用 `kubectl cp` 和 `kubectl exec`。

控制台以你的身份，经 `/api/v1/kubernetes/clusters/prod/proxy/…` 发送这些请求（[API 参考](../reference/api.md#kubernetes-clusters)），权限检查和 `kubectl` 相同。这个地址只接受 Beacon 自己的页面用控制台会话发来的请求。记录如下：

- 每个请求记入操作日志（`kube_request`，via 为 `console`），写操作带请求体，其中 Secret 的值已隐去；
- 终端是一个类型为 `kube_exec` 的会话，其中输入的每一行是一条命令记录；
- 文件管理每次列目录、下载和上传，都是一个类型为 `kube_exec` 的会话（用户代理为 `beacon-file-manager`），并有一条类型为 `beacon` 的命令记录；
- 每个传输的文件还有一条文件传输记录，上传的记录带 SHA-256。录像不保存文件内容。

在集群里能做什么，由集群的 RBAC 决定：没有开启[模拟身份](#impersonation)时看 Beacon 保存的身份，开启后看你本人。集群允许你读取 Secret 时，YAML 会显示它的值（编码后的）。

## 记录内容 {#record}

- **每个请求**都有一条操作日志（`GET /api/v1/audit?action=kube_request&target=cluster:prod`），包括操作者（某个人，或 `person / agent`），`via` 为 `kube`（控制台发来的是 `console`）。它的 `kube` 字段包括：
  - 集群，以及 Kubernetes 的动词（`get`、`list`、`watch`、`create`、`patch`、`delete`…）；
  - API 组、版本、资源、子资源、命名空间和名称，以及路径；
  - 集群返回的状态码、耗时和字节数；
  - Agent 运行和 `kubectl` 的版本。

  被拒绝的请求带有错误码。
- **watch 和持续跟随的日志**在开始时有一条记录（`kube_stream`），结束时再有一条，写明持续了多久。
- **写操作**（`create`、`update`、`patch`、`delete`）以 JSON 保存请求体。以下内容会替换成 `(redacted)`：每个 Secret 的 `data` 和 `stringData` 里的值、Secret 的 `kubectl.kubernetes.io/last-applied-configuration` 注解、发给 Secret 的 JSON patch 里的每个值，以及每个 TokenReview 的令牌。超过 128 KiB 或者不是 JSON（protobuf、YAML）的请求体不保存，`body_omitted` 说明原因。集群的返回内容不保存。
- **exec 和 attach** 是类型为 `kube_exec` 或 `kube_attach` 的会话，机器写作 `cluster:prod`，并带有 `namespace`、`pod` 和 `container`。录像是 asciicast v3，包括输出（stdout 和 stderr）、窗口大小变化和退出码。终端里输入的内容不记录；不分配终端时，stdin 保存在文字记录里。attach 时，容器本身有终端（Pod 里写了 `tty: true`）才算有终端。Beacon 会先读取 Pod 来确认，所以它的身份需要 `pods` 的 `get` 权限；读不到 Pod 时，输入的内容会被记录。

  可以在**会话**里实时观看、结束（`POST /api/v1/sessions/{id}/terminate`）和回放。exec 运行的命令是一条命令记录（`GET /api/v1/commands?kind=kube_exec`）。录像无法写入，或者达到 16 MiB 上限时，会话会关闭。
- **端口转发**是类型为 `kube_port_forward` 的会话，记录 Pod、持续时间和两个方向的字节数，不读取转发的数据。`kubectl port-forward` 的记录里没有端口。

所有者，和能使用这个集群并有读取会话作用域的人，可以看到操作日志条目的详情、路径和请求体；其他有 `status:read` 的人只能看到谁对哪个资源做了什么。Pod 里的会话，所有者和授权规则允许使用这个集群的人可以看到。

`kubectl get secret` 会把 Secret 的值显示给集群 RBAC 允许读取的任何人。只给 Beacon 保存的身份（开启模拟身份时，给每个人和 Agent）授予需要的 Secret。

## 模拟身份 {#impersonation}

打开模拟身份（控制台里的**模拟操作者身份，由集群 RBAC 授权**，`-impersonate`，或 `"impersonate": true`）后，Beacon 以操作者的身份发送每个请求，集群的 RBAC 可以对每个人和每个 Agent 分别授权：

| 操作者 | `Impersonate-User` | `Impersonate-Group` |
| --- | --- | --- |
| 人 | `beacon:NAME` | `beacon:people`，以及所在每个组的 `beacon:group:GROUP` |
| Agent | `beacon:agent:NAME` | `beacon:agents`、`beacon:agents-of:OWNER` |
| 独立令牌 | `beacon:token:NAME` | `beacon:tokens` |

调用者自己发送的 `Impersonate-*` 请求头不会转发给集群。Beacon 保存的身份需要有模拟身份的权限，被模拟的名称也需要各自的绑定：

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

## 限制 {#limits}

- 通过 SPDY 的 exec 和 attach（`kubectl` 1.30 之前，或设置了 `KUBECTL_REMOTE_COMMAND_WEBSOCKETS=false`）会以 `kube.spdy` 被拒绝。
- 除 Pod 的 exec、attach 和端口转发之外的升级请求（例如通过 `proxy` 连到服务的 WebSocket）会以 `kube.upgrade` 被拒绝；普通的 `proxy` 请求可以通过。
- 集群用 Beacon 无法记录的协议应答 exec 或 attach 时，请求会以 `kube.upgrade`（502）被拒绝。
- 客户端或集群发来格式错误的消息时，exec 或 attach 会结束，请求记录的 `error` 写明原因。
- Pod 里的会话不能共享。
- 控制台只能浏览[在控制台里操作](#console)里列出的类型；其他类型（包括自定义资源）用 `kubectl` 访问。控制台不能转发端口，也不能 attach 到正在运行的容器，请用 `kubectl port-forward` 和 `kubectl attach`。
- Pod 的文件管理不能重命名、移动、删除或编辑文件，也不能把目录打包下载；上传不保存差异。请用 `kubectl exec` 和 `kubectl cp`。容器里需要有 `sh`、`cat`、`head`，以及 `stat` 或 `ls`（只有 `ls` 时不显示大小、时间和权限）。
- 同一个容器里同时开着两个 shell 时，控制台终端里的会话链接可能指向另一个。

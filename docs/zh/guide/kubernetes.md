---
sourceHash: sha256-487afddb
---

# Kubernetes 集群

读完这一页，人和 Agent 就能通过 Beacon 用 `kubectl` 使用一个 Kubernetes 集群，而他们谁也不持有集群的凭据。一个请求是这样走的：

- `kubectl` 带着调用者自己的 Beacon 令牌，把请求发到 `https://beacon.example.com/k8s/CLUSTER/…`；
- Beacon 检查令牌、`kubernetes:access` 权限范围，以及允许调用者使用这个集群的访问规则；
- Beacon 用它保管的凭据把请求转给集群的 API 服务器，再把回答原样传回；
- 请求写进审计日志；exec、attach 和端口转发还会记录成会话。

Beacon 在这里负责的是通道和记录，不是策略。一个人或一个 Agent 要么能使用某个集群，要么不能；在集群里能做什么，由集群自己的 RBAC 决定：对象是 Beacon 保管的那个身份，或者开启[模拟身份](#impersonation)后的每个人和每个 Agent。暂停开关能停下一切。事后，人或 Agent 都能从记录里读到做过什么。

你需要：

- Beacon 已在运行，并且打开了 SSH 通道：代理用它记录 exec 和端口转发会话（[打开通道](machines.md#turn-it-on)）。如果用了 `-ssh-listen off`，代理会回答 `kube.unavailable`。
- 设置好 Beacon 的公开地址（**设置 › 常规**），Beacon 生成的 kubeconfig 指向这个地址。
- exec 和 attach 需要 `kubectl` 1.30 或更高版本；通过 WebSocket 做端口转发需要 `kubectl` 1.31 或更高版本（集群也要 1.31 或更高）。更早的 `kubectl` 用 SPDY 做端口转发，Beacon 同样能转发。
- 如果 Beacon 在反向代理后面，代理要在 `/k8s/` 上放行 WebSocket 升级，就像控制台的终端那样。

## 添加集群 {#add-a-cluster}

Beacon 为每个集群保管一个凭据：一个 bearer 令牌（例如某个 ServiceAccount 的），或者一张客户端证书和它的私钥。给这个身份分配你希望人和 Agent 通过 Beacon 拥有的权限；要在整个集群读写，可以把 ServiceAccount 绑定到 `cluster-admin`，或者你自己定义的更窄的 ClusterRole：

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

也可以导入一个 kubeconfig：Beacon 只取其中一个上下文的集群和用户（`-context` 指定，否则用它的当前上下文）。通过 `exec` 或 `auth-provider` 插件获取凭据的用户（`aws`、`gke-gcloud-auth-plugin`、`kubelogin`）会被拒绝，错误码是 `kube.plugin`：Beacon 自己保管凭据，不运行任何程序。引用了文件的 kubeconfig 也会被拒绝；`kubectl config view --raw --flatten --minify --context NAME` 可以生成把文件内容内嵌进去的版本。

```bash
docker exec beacon beacon kube add staging -kubeconfig /data/staging.kubeconfig -context staging
```

在控制台里，**Kubernetes 集群 › 添加集群** 填的是同样的内容。通过 API：`POST /api/v1/kubernetes/clusters`（[API 参考](../reference/api.md#kubernetes-clusters)）。

- 凭据用主密钥加密保管，之后不会再显示：各处只显示它的类型和已设置。新的凭据会替换旧的（`PATCH`，或者在集群抽屉里改 **凭据**）。
- 不给 CA 证书时，Beacon 用系统根证书校验 API 服务器的证书；`insecure_skip_tls_verify` 表示不校验任何证书，并且凡是显示这个集群的地方都会注明。
- 添加、修改和移除集群需要 `machines:write`，并且能访问所有机器，和修改机器的要求一样。核心（critical）集群，以及这个标记本身，只有所有者能改。位于本机自身地址或链路上的集群（`localhost`、`127.0.0.1`、`169.254.…`）只能由主机上的 `beacon kube` 添加，Beacon 也会检查实际连到的地址。
- 集群像机器一样可以放进机器分组、带上标签，访问规则就用同样的方式选中它们。
- 每次修改都会写进审计日志（`cluster_add`、`cluster_update`、`cluster_remove`，不含凭据），并同步到聊天。

**检查**（`beacon kube check prod`，`POST /api/v1/kubernetes/clusters/prod/check`）会向集群请求 `/version`，再用 Beacon 保管的凭据请求 `/api` 和一次 SelfSubjectReview，报告集群能否连通、是否接受这个凭据、它的版本，以及集群把这个凭据识别成谁。

## 让人和 Agent 使用它 {#access}

访问规则让规则里的主体使用它选中的集群，就像让他们使用它选中的机器一样。选中集群的方式和选中机器一样：全部、按名称、按机器分组或按标签，核心集群也包括在内。

```bash
docker exec beacon beacon access add -name "on call: production clusters" -subjects group:oncall,agent:claude-code \
  -clusters label:env=prod
```

在控制台里，访问规则的表单在 **机器** 旁边有 **Kubernetes 集群**。

- 人需要 `kubernetes:access` 权限范围，值班、运维和所有者角色都有；Agent 则看它的预设，并受所有者角色的限制。
- 所有者能使用每个集群。其他人需要一条规则；Agent 需要一条自己的规则，并且它的所有者也必须能使用这个集群。
- OAuth 登录（MCP）永远连不到集群：`kubectl` 用的是 Agent 的静态令牌。
- 收回访问权限会立即关闭正在进行的连接：watch、exec、attach、端口转发都一样。移除集群、Agent 或它的令牌，以及暂停开关，也会这样；暂停期间每个请求都会以 `kube.paused` 被拒绝，直到有人恢复（[停下 Agent，暂停一切](stop.md)）。

## 用 kubectl 使用它 {#kubectl}

Agent 不需要任何新东西：它的 Beacon 令牌，加上经 Beacon 访问集群的地址。地址是 `https://`：kubectl 只经 HTTPS 发送令牌。

```bash
kubectl --server https://beacon.example.com/k8s/prod --token "$BEACON_TOKEN" get pods -A
```

需要 kubeconfig 时，`GET /api/v1/kubernetes/clusters/prod/kubeconfig`（或 `beacon kube config prod`）会生成一个，它的服务器地址是 `https://beacon.example.com/k8s/prod`。令牌一旦创建，Beacon 就不会再显示，所以 kubeconfig 里给 Agent 自己的令牌留了一个占位符，或者用 `?token_file=PATH` 让它从文件读取：

```bash
curl -s -H "Authorization: Bearer $BEACON_TOKEN" \
  "https://beacon.example.com/api/v1/kubernetes/clusters/prod/kubeconfig?token_file=$HOME/.beacon/token&namespace=web" > ~/.kube/beacon-prod
KUBECONFIG=~/.kube/beacon-prod kubectl get deploy
```

人在控制台的集群抽屉里下载（**下载 kubeconfig**）。其中有一个专属于这个人的 `kubectl` 凭据（`lbk_…`），只能用于这一个集群，12 小时内有效。签发它需要最近登录过；它随这个人的会话一起结束：改密码、在所有地方退出登录或停用账号都会让它失效。

因为告警被叫醒的 Agent 可以写明自己的这次运行，让记录把它的请求和这次运行联系起来：在服务器地址里集群名后面加上 `/run/ALERT/DELIVERY`（获取 kubeconfig 时用 `?run=ALERT/DELIVERY`），或者发送 `X-Beacon-Run: ALERT/DELIVERY` 头。这个请求头也接受 Agent 自己的一个 ID，`X-Beacon-Reason` 用一行说明原因：请求的记录以及它在 Pod 里的会话会原样保留两者，与 REST API、MCP 和 SSH 通道相同（[把运行交回](on-call.md#pass-the-run-back)）。这两个请求头都不会转发给集群。

Beacon 拒绝请求时，`kubectl` 会像打印集群自己的错误那样打印 Beacon 给出的原因：

```
Error from server (Forbidden): beacon: no access rule lets alice / claude-code use cluster prod (a rule that selects the cluster); clusters you may use: staging
```

## 记录了什么 {#record}

所有内容都通过记录现有的接口读取，人或 Agent 都能据此还原发生了什么：

- **每个请求**都是一条审计记录（`GET /api/v1/audit?action=kube_request&target=cluster:prod`），包括操作者（某个人，或 `person / agent`）、`via` 为 `kube`，并在它的 `kube` 字段里记下集群、Kubernetes 解读出的动词（`get`、`list`、`watch`、`create`、`patch`、`delete`…）、API 组、版本、资源、子资源、命名空间和名称、路径、集群回答的状态码、耗时、字节数、Agent 的运行和 `kubectl` 的版本。被拒绝的请求带有 Beacon 拒绝它时的错误码。
- **watch 和持续跟随的日志**在开始时有一条记录（`kube_stream`），结束时再有一条，写明持续了多久。
- **写操作**（`create`、`update`、`patch`、`delete`）会以 JSON 保留请求体。每个 Secret 的 `data` 和 `stringData` 里的值、Secret 上 `kubectl.kubernetes.io/last-applied-configuration` 注解（它会重复这些值）、发给 Secret 的 JSON patch 里的每个值，以及每个 TokenReview 的令牌，都会被替换成 `(redacted)`。超过 128 KiB 或者不是 JSON（protobuf、YAML）的请求体不保留；`body_omitted` 说明原因。回答永远不保留。
- **exec 和 attach** 是堡垒机的会话（类型为 `kube_exec` 或 `kube_attach`，机器为 `cluster:prod`，并带有 `namespace`、`pod` 和 `container`）：以 asciicast v3 记录输入（stdin）、输出（stdout 和 stderr）、每次窗口大小变化，以及退出码。它们出现在 **会话** 里，可以在那里实时观看和结束（`POST /api/v1/sessions/{id}/terminate`），也能像 SSH 会话一样回放。exec 运行的命令是一条命令记录（`GET /api/v1/commands?kind=kube_exec`）。没有任何内容能不经记录就通过：录像写不进去，或者达到 16 MiB 上限时，会话会被关闭。
- **端口转发**是类型为 `kube_port_forward` 的会话，记录它的 Pod、持续时间和两个方向的字节数。转发的数据不会被读取。请求里写明端口时会记录端口；`kubectl` 把端口写在它的 SPDY 流里，Beacon 原样传递而不读取，所以对 `kubectl port-forward` 来说，记录里有 Pod，但没有端口。

审计记录的详情、路径和请求体只对所有者，以及能使用这个集群、并有读取会话权限范围的人显示；其他有 `status:read` 的人能看到谁对哪个资源做了什么，但看不到这些内容。Pod 里的会话对所有者，以及规则允许使用这个集群的人可见。

`kubectl get secret` 会把 Secret 的值显示给集群 RBAC 允许读取 Secret 的任何人：Beacon 不记录回答，所以这些值也不在记录里，但 Beacon 不会对调用者隐藏它们。只给 Beacon 保管的身份（或者开启模拟身份后的每个人和 Agent）授予他们需要的 Secret。

## 模拟身份 {#impersonation}

打开 **impersonate**（`-impersonate`，`"impersonate": true`）后，Beacon 以操作者的身份发送每个请求，集群自己的 RBAC 就能作用于每个人和每个 Agent：

| 操作者 | `Impersonate-User` | `Impersonate-Group` |
| --- | --- | --- |
| 人 | `beacon:NAME` | `beacon:people`，以及所在每个组的 `beacon:group:GROUP` |
| Agent | `beacon:agent:NAME` | `beacon:agents`、`beacon:agents-of:OWNER` |
| 独立令牌 | `beacon:token:NAME` | `beacon:tokens` |

调用者自己发送的 `Impersonate-*` 头永远到不了集群。Beacon 保管的身份需要拥有模拟身份的权限，被模拟的名字也需要各自的绑定：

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

- 通过 SPDY 的 exec 和 attach（`kubectl` 1.30 之前，或设置了 `KUBECTL_REMOTE_COMMAND_WEBSOCKETS=false`）会以 `kube.spdy` 被拒绝：Beacon 只在 WebSocket 上记录它们。
- 除 Pod 的 exec、attach 和端口转发之外的升级请求（例如通过 `proxy` 连到服务的 WebSocket）会以 `kube.upgrade` 被拒绝；普通的 `proxy` 请求可以通过，并会被记录。
- Pod 里的会话不能共享；可以观看和结束。
- 控制台暂时还没有 Pod 的终端和文件管理器；人用 `kubectl`。

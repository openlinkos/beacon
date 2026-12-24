---
sourceHash: sha256-e7afa0e9
---

# Kubernetes

集群加进 Beacon 以后，同事不用各自拿一份集群的凭据：在浏览器里就能看 Pod，用 kubectl 也是经 Beacon 连接，做过的事都有记录。

## 添加集群 {#add-a-cluster}

1. 找一台已经能用 `kubectl` 管这个集群的电脑，运行下面的命令，把输出整段复制下来：

   ```bash
   kubectl config view --raw --flatten --minify
   ```

2. 打开**堡垒机 › Kubernetes 集群**，点**导入 kubeconfig**，填上**名称**，把刚才的输出粘贴进去，点**导入**。

   ![导入 kubeconfig 的窗口，已填写名称和内容](/media/guide/cluster-add-zh.webp)

   如果输出里的 `server` 是 `127.0.0.1`，Beacon 是连不上的，粘贴之前先改成 Beacon 能连到的地址。

3. 点**检测连接**，状态显示**就绪**就加好了。

集群的凭据加密保存在 Beacon 里，存进去以后不会再显示出来。

## 在浏览器里查看 Pod {#pods}

不想开终端敲 kubectl 的时候，打开集群页面的**对象**，点一个 Pod，就能看它的 **YAML**、**事件**和**日志**。还可以打开**终端**进到容器里，或者在**文件**里上传、下载。

![集群页面的对象，列出 Pod](/media/guide/cluster-page-zh.webp)

## 用 kubectl 连接 {#kubectl}

在集群页面的**基本**里点**下载 kubeconfig**，然后让 kubectl 用这个文件：

```bash
export KUBECONFIG=~/Downloads/beacon-prod.kubeconfig
kubectl get pods -A
```

这个文件只有 12 小时有效，过期了重新下载一份。同事要用这个集群，先在[授权规则](access.md)里把集群授权给他，他再下载自己的 kubeconfig。

## kubeconfig 不能导入时 {#service-account}

有些云厂商给的 kubeconfig 里没有凭据，要靠电脑上的一个命令临时去取，这种 Beacon 导入不了。这时在集群里单独建一个账号给 Beacon 用：

```bash
kubectl -n kube-system create serviceaccount beacon
kubectl create clusterrolebinding beacon --clusterrole=edit \
  --serviceaccount=kube-system:beacon
kubectl apply -f - <<'EOF'
apiVersion: v1
kind: Secret
type: kubernetes.io/service-account-token
metadata:
  name: beacon
  namespace: kube-system
  annotations:
    kubernetes.io/service-account.name: beacon
EOF
```

再把这个账号的 CA 证书和令牌取出来。然后回到 Beacon 点**添加集群**，填上 **API 服务器**的地址，把这两段分别粘贴到 **CA 证书**和**令牌**里：

```bash
kubectl -n kube-system get secret beacon -o jsonpath='{.data.ca\.crt}' | base64 -d
kubectl -n kube-system get secret beacon -o jsonpath='{.data.token}' | base64 -d
```

大家经 Beacon 操作集群，用的都是这个账号的权限，所以权限别给太大。

## 接下来 {#next}

- [让同事也能使用集群](access.md)
- [查看操作回放](sessions.md)
- [授权 Agent 接替你的工作](agents.md)

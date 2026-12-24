---
sourceHash: sha256-4cf4fd5e
---

# Kubernetes

把集群的 kubeconfig 分发给每位同事，凭据一旦泄露就很难追查和收回。集群添加到 Beacon 以后，凭据只保存在 Beacon 里：同事在浏览器里查看 Pod，或者让 kubectl 通过 Beacon 连接，每个请求都有记录。

## 添加集群 {#add-a-cluster}

1. 在一台已经可以用 `kubectl` 管理这个集群的电脑上运行下面的命令，复制全部输出：

   ```bash
   kubectl config view --raw --flatten --minify
   ```

2. 打开**堡垒机 › Kubernetes 集群**，点**导入 kubeconfig**，填写**名称**，粘贴刚才的输出，点**导入**。

   ![导入 kubeconfig 的窗口，已填写名称和内容](/media/guide/cluster-add-zh.webp)

   输出里的 `server` 如果是 `127.0.0.1`，Beacon 无法连接，粘贴之前先改成 Beacon 可以访问的地址。

3. 点**检测连接**，状态显示**就绪**，说明添加成功。

集群的凭据加密保存，以后不会再显示。

## 在浏览器里查看 Pod {#pods}

排查问题时不必打开终端使用 kubectl。在集群页面的**对象**里点一个 Pod，可以查看 **YAML**、**事件**和**日志**，还可以打开**终端**进入容器，或者在**文件**里上传和下载文件。

![集群页面的对象，列出 Pod](/media/guide/cluster-page-zh.webp)

## 用 kubectl 连接 {#kubectl}

要继续使用 kubectl，在集群页面的**基本**里点**下载 kubeconfig**，然后让 kubectl 使用这个文件：

```bash
export KUBECONFIG=~/Downloads/beacon-prod.kubeconfig
kubectl get pods -A
```

这个文件的有效期是 12 小时，过期后重新下载。同事要使用这个集群，先在[授权规则](access.md)里把集群授权给他，再由他下载自己的 kubeconfig。

## kubeconfig 不能导入时 {#service-account}

有些云厂商提供的 kubeconfig 不包含凭据，而是在使用时调用电脑上的命令临时获取，这类 kubeconfig 无法导入。遇到这种情况，在集群里为 Beacon 单独创建一个账号：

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

接着取出这个账号的 CA 证书和令牌。回到 Beacon 点**添加集群**，填写 **API 服务器**的地址，把这两段内容分别粘贴到 **CA 证书**和**令牌**里：

```bash
kubectl -n kube-system get secret beacon -o jsonpath='{.data.ca\.crt}' | base64 -d
kubectl -n kube-system get secret beacon -o jsonpath='{.data.token}' | base64 -d
```

所有人通过 Beacon 操作集群时，使用的都是这个账号的权限，所以只授予这个账号实际需要的权限。

## 接下来 {#next}

- [授权同事使用集群](access.md)
- [查看操作回放](sessions.md)
- [授权 Agent 接替你的工作](agents.md)

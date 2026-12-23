---
sourceHash: sha256-00000000
---

# Kubernetes

## 添加集群 {#add-a-cluster}

1. 在能使用 `kubectl` 的电脑上运行下面的命令，复制输出：

   ```bash
   kubectl config view --raw --flatten --minify
   ```

2. 打开**堡垒机 › Kubernetes 集群**，点**导入 kubeconfig**，填写名称，粘贴刚才的输出，点**导入**。

   ![导入 kubeconfig 的窗口，已填写名称和内容](/media/guide/cluster-add-zh.webp)

   输出里的 `server` 是 `127.0.0.1` 时，先改成 Beacon 能连到的地址。

3. 点**检测连接**，显示**就绪**。

Beacon 加密保存集群的凭据，不会再显示。

## 在浏览器里查看 Pod {#pods}

在集群页面的**对象**里点一个 Pod，查看它的 **YAML**、**事件**和**日志**，打开**终端**，或上传、下载**文件**。

![集群页面的对象，列出 Pod](/media/guide/cluster-page-zh.webp)

## 用 kubectl {#kubectl}

在集群页面的**基本**里点**下载 kubeconfig**，然后：

```bash
export KUBECONFIG=~/Downloads/beacon-prod.kubeconfig
kubectl get pods -A
```

文件 12 小时后失效，到时重新下载。同事要使用，先在[授权规则](access.md)里给他这个集群。

## kubeconfig 不能导入时 {#service-account}

有的云厂商的 kubeconfig 靠本机命令获取凭据，Beacon 不接受。改为在集群里建一个账号：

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

取出 CA 证书和令牌，点**添加集群**，与 API 服务器的地址一起填写：

```bash
kubectl -n kube-system get secret beacon -o jsonpath='{.data.ca\.crt}' | base64 -d
kubectl -n kube-system get secret beacon -o jsonpath='{.data.token}' | base64 -d
```

所有人通过 Beacon 能做的事，就是这个账号能做的事。

## 接下来 {#next}

- [让同事也能使用](access.md)
- [回放做过的事](sessions.md)
- [授权 Agent](agents.md)

# Kubernetes

## Add a cluster {#add-a-cluster}

1. Where `kubectl` already works, run this and copy what it prints:

   ```bash
   kubectl config view --raw --flatten --minify
   ```

2. Open **Bastion › Kubernetes clusters**, press **Import kubeconfig**, give a name, paste, and press **Import**.

   ![The Import kubeconfig dialog with a name and its content](/media/guide/cluster-add-en.webp)

   If `server` in it is `127.0.0.1`, first change that to an address Beacon can reach.

3. Press **Check connection**. It says **Ready**.

Beacon keeps the cluster's credential encrypted and does not show it again.

## Look into pods in the browser {#pods}

Under **Objects** on the cluster's page, click a pod to see its **YAML**, **Events** and **Logs**, open a **Terminal**, or upload and download **Files**.

![Objects on the cluster's page, listing pods](/media/guide/cluster-page-en.webp)

## With kubectl {#kubectl}

On the cluster's page, under **Basic**, press **Download kubeconfig**. Then:

```bash
export KUBECONFIG=~/Downloads/beacon-prod.kubeconfig
kubectl get pods -A
```

The file works for 12 hours; download a new one after that. For a colleague, first add the cluster to an [access rule](access.md).

## When a kubeconfig cannot be imported {#service-account}

Some cloud providers' kubeconfigs run a local command to get a credential, and Beacon does not take those. Make an account in the cluster instead:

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

Print its CA certificate and token, press **Add cluster**, and enter both with the address of the API server:

```bash
kubectl -n kube-system get secret beacon -o jsonpath='{.data.ca\.crt}' | base64 -d
kubectl -n kube-system get secret beacon -o jsonpath='{.data.token}' | base64 -d
```

What this account may do is what everyone can do through Beacon.

## Next {#next}

- [Let a colleague use it](access.md)
- [Replay what was done](sessions.md)
- [Authorise an agent](agents.md)

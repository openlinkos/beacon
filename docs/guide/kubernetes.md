# Kubernetes

Hand every colleague a copy of the cluster's kubeconfig, and a leaked credential is hard to trace or take back. Once a cluster is added to Beacon, its credential stays in Beacon: colleagues look at pods in the browser or connect kubectl through Beacon, and every request is recorded.

## Add a cluster {#add-a-cluster}

1. On a computer where `kubectl` already manages the cluster, run this command and copy all of its output:

   ```bash
   kubectl config view --raw --flatten --minify
   ```

2. Open **Bastion › Kubernetes clusters** and click **Import kubeconfig**. Enter a **Name**, paste the output and click **Import**.

   ![The Import kubeconfig dialog with a name and its content](/media/guide/cluster-add-en.webp)

   If `server` in the output is `127.0.0.1`, change it to an address Beacon can reach before you paste.

3. Click **Check connection**. When the status shows **Ready**, the cluster is added.

Beacon stores the cluster's credential encrypted and never shows it again.

## Look at pods in the browser {#pods}

You can look into a pod without opening a terminal for kubectl. Open **Objects** on the cluster's page and click a pod. You can read its **YAML**, **Events** and **Logs**, open a **Terminal** in a container, or upload and download under **Files**.

![Objects on the cluster's page, listing pods](/media/guide/cluster-page-en.webp)

## Connect with kubectl {#kubectl}

To keep using kubectl, go to **Basic** on the cluster's page and click **Download kubeconfig**, then point kubectl at the file:

```bash
export KUBECONFIG=~/Downloads/beacon-prod.kubeconfig
kubectl get pods -A
```

The file is valid for 12 hours, after which you download a new one. Before a colleague can use the cluster, add it to an [access rule](access.md) for them. They then download a kubeconfig of their own.

## When a kubeconfig cannot be imported {#service-account}

The kubeconfig from some cloud providers holds no credential and runs a command on your computer to fetch one, which Beacon cannot import. Create an account in the cluster for Beacon instead:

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

Then print the account's CA certificate and token. In Beacon, click **Add cluster**, enter the address of the **API server**, and paste the two values under **CA bundle** and **Token**:

```bash
kubectl -n kube-system get secret beacon -o jsonpath='{.data.ca\.crt}' | base64 -d
kubectl -n kube-system get secret beacon -o jsonpath='{.data.token}' | base64 -d
```

Everyone who uses the cluster through Beacon works with this account's permissions, so give it no more than it needs.

## Next {#next}

- [Authorise a colleague to use the cluster](access.md)
- [Replay a session](sessions.md)
- [Authorise an agent to take over your work](agents.md)

# Kubernetes

Once a cluster is added to Beacon, your colleagues no longer each need a copy of its credential. They can look at pods in the browser, their kubectl connects through Beacon, and what they do is recorded.

## Add a cluster {#add-a-cluster}

1. On a computer where `kubectl` already manages this cluster, run the command below and copy all of its output:

   ```bash
   kubectl config view --raw --flatten --minify
   ```

2. Open **Bastion › Kubernetes clusters** and click **Import kubeconfig**. Enter a **Name**, paste the output and click **Import**.

   ![The Import kubeconfig dialog with a name and its content](/media/guide/cluster-add-en.webp)

   If `server` in the output is `127.0.0.1`, Beacon cannot connect to it. Change it to an address Beacon can reach before you paste.

3. Click **Check connection**. When the status shows **Ready**, the cluster is added.

Beacon stores the cluster's credential encrypted and never shows it again.

## Look at pods in the browser {#pods}

When you would rather not open a terminal and type kubectl, open **Objects** on the cluster's page and click a pod. You can read its **YAML**, **Events** and **Logs**, open a **Terminal** in a container, or upload and download under **Files**.

![Objects on the cluster's page, listing pods](/media/guide/cluster-page-en.webp)

## Connect with kubectl {#kubectl}

On the cluster's page, under **Basic**, click **Download kubeconfig**, then point kubectl at the file:

```bash
export KUBECONFIG=~/Downloads/beacon-prod.kubeconfig
kubectl get pods -A
```

The file is valid for 12 hours. Download a new one when it expires. Before a colleague can use the cluster, add it to an [access rule](access.md) for them. They then download a kubeconfig of their own.

## When a kubeconfig cannot be imported {#service-account}

The kubeconfig from some cloud providers holds no credential. It runs a command on your computer to fetch one each time, and Beacon cannot import that. In this case, create an account in the cluster for Beacon to use:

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

Next, print the account's CA certificate and token. Back in Beacon, click **Add cluster**, enter the address of the **API server**, and paste the two values under **CA bundle** and **Token**:

```bash
kubectl -n kube-system get secret beacon -o jsonpath='{.data.ca\.crt}' | base64 -d
kubectl -n kube-system get secret beacon -o jsonpath='{.data.token}' | base64 -d
```

Everyone who works on the cluster through Beacon does so with this account's permissions, so do not give it more than it needs.

## Next {#next}

- [Let a colleague use the cluster](access.md)
- [Replay a session](sessions.md)
- [Authorise an agent to take over your work](agents.md)

# Deployment events

Send deployments, configuration changes and Flux's reconciliations to Beacon, and the evidence for an alert says what changed just before it.

1. Make a token with the `changes:write` scope on the centre:

   ```bash
   docker exec beacon beacon token create ci-deploy -scopes changes:write -expires 365d
   ```

2. Post the event to the gateway (port 17006):

   ```bash
   curl -fsS -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
     -d '{"source": "github-actions", "kind": "deploy", "service": "hub-example-com", "summary": "hub v2.1",
          "url": "https://github.com/example/hub/actions/runs/1"}' \
     https://metrics.example.com/api/v1/changes
   ```

| Field | Meaning |
| --- | --- |
| `source` | Required: the sender, such as `github-actions` or `deploy-script`; not `beacon` |
| `kind` | `deploy`, `config`, `rollback` or another word; `change` by default |
| `summary` | Required: what changed |
| `service`, `machine` | What it concerns, as the alerts' `service` label and the machines' names say it |
| `url`, `revision` | Where to read more; the commit or version |
| `time` | RFC 3339; now by default; at most an hour ahead of Beacon's clock or behind it |

Unknown fields are refused. Beacon keeps the token's name with each change.

Beacon records changes of its own, with the source `beacon`:

- `deploy`, when it starts on a version other than the one it last ran;
- `drill`, on the service `drill`, when a [drill](../guide/drills.md) starts or is ended early.

## Flux

Point Flux's notification-controller at `/api/v1/changes/flux`:

```yaml
apiVersion: v1
kind: Secret
metadata: {name: beacon-changes, namespace: flux-system}
stringData:
  address: https://metrics.example.com/api/v1/changes/flux
  headers: |
    Authorization: Bearer lbt_…
---
apiVersion: notification.toolkit.fluxcd.io/v1beta3
kind: Provider
metadata: {name: beacon-changes, namespace: flux-system}
spec:
  type: generic
  secretRef: {name: beacon-changes}
---
apiVersion: notification.toolkit.fluxcd.io/v1beta3
kind: Alert
metadata: {name: beacon-changes, namespace: flux-system}
spec:
  providerRef: {name: beacon-changes}
  eventSeverity: info
  eventSources:
    - {kind: Kustomization, name: "*"}
    - {kind: HelmRelease, name: "*"}
  eventMetadata:
    service: hub-example-com    # what these objects run
```

| Flux event | Change |
| --- | --- |
| `reason` | `kind`, such as `ReconciliationSucceeded` or `UpgradeFailed` |
| `involvedObject` | `object`: `Kustomization/flux-system/apps` |
| `message` (after the Alert's `summary`, if any) | `summary` |
| `metadata`: `…/revision` | `revision` |
| `severity`, `timestamp` | `severity`, `time` |
| `metadata`: `service`, `machine` (the Alert's `eventMetadata`), or `?service=…&machine=…` in the address | `service`, `machine` |

`source` is `flux`. Change events notify nobody and are not echoed to the chat. Send Flux alerts that people should hear of to `POST /api/v2/alerts`.

**Keeping.** Change events are kept for `changes.keep` (`720h`, 30 days, by default), at most 50,000. The console does not show that setting: change it with `PATCH /api/v1/settings/alerting` and `{"settings": {"changes": {"keep": "2160h"}}}`, with the `if_version` that `GET /api/v1/settings/alerting` answers.

**Reading.** The console lists them under **Audits › Changes › Deploys**. `GET /api/v1/changes` (scope `status:read`) lists them, newest first, by `service`, `machine`, `source` and `since` (`2h`, `7d` or a time; the last day by default).

**The limit.** A token may post 60 change events a minute. The ones beyond that are refused with `429` and `changes.too_many`, and counted in `beacon_gateway_changes_limited_total{token}`.

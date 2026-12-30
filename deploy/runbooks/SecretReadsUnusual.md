# SecretReadsUnusual: an agent reads many secrets

## What it means

One agent read at least 10 different secrets within 10 minutes, or exported a vault. Reading is what gives the agent the value: revealing or copying a field, filling a form, a one-time code, an attachment, or having `beacon vault run` give it to a program on the agent's own computer. A request, a command or a file on a machine that Beacon puts a secret into does not count. The alert ends 30 minutes after the last time there were as many.

## What to check

1. What it read, and the reason it gave: the audit log, filtered by the agent (`GET /api/v1/audit?actor=PERSON / AGENT`, its owner's name before its own).
2. Why: its commands around that time (the command records with the same filter), and what it was asked to do. When the entries name an agent run, **Agent runs** on the agent's page shows what it did in that run. Text on a page or in a file can ask an agent for this.

## How to fix

It was not its work: disable the agent (its page, or `beacon agent disable NAME`), then change each secret it read, where it is used and in the vault. Give it back less: only the items it needs, and *use* instead of *read* where that is enough.

## How to verify

The agent is disabled or reads no more, and the alert resolves by itself.

To be told no longer: Monitoring, Notification rules, Security alerts.

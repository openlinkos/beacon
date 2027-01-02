# Goals

## Purpose

Beacon is agent-native SRE infrastructure (Agent SRE Infra) for teams whose people and agents look after the same production systems. It has monitoring, alerts, self-healing, a bastion and a vault, grants each person and each agent access to the machines and credentials they need, and keeps a record of every action.

Its functions share one set of accounts and one audit log. People can authorise an agent to take over their work.

## Who it is for

Teams that host their own services, from one person with a dozen machines to a small team of people and agents. Beacon's makers run their own operations on it first.

## Functions

| Function | Target |
| --- | --- |
| **1. Monitoring** (Uptime Kuma) | The common monitor types, each with its own interval, retries and notification channels. Heartbeat bars, uptime, response times, status pages, maintenance and badges. Self-healing: a saved job, an HTTP callback or an agent acts when an alert fires. A critical outage is notified within 5 minutes. With several locations, one failing alone raises no alert. Every failure names its location and reason |
| **2. Bastion** (JumpServer) | Machine groups, labels and accounts. Access rules say who may use which machines, clusters and databases, as which accounts, for how long. Web terminal, file manager, live sessions, command records, file transfers and jobs. Machines behind NAT, Telnet devices, Kubernetes clusters, PostgreSQL, MySQL, SQL Server, MongoDB and Redis. A connection adds less than 50 ms |
| **3. Vault** (Vaultwarden) | Logins, notes, cards, identities, SSH keys and API credentials. Folders, custom fields, password history, TOTP codes and a trash. Collections shared with people and groups at four permission levels. A generator, Send, import, export and health reports. An authorised agent uses a secret without its value entering the conversation, and each use is recorded. Every reveal is recorded |
| **4. Platform** | One account across all functions. Each action is recorded once, in the list it belongs to, and is found by person, agent, agent run, machine or alert. An alert has its own response record and shows the changes made just before it. A machine is enrolled once. An agent has one identity on SSH, REST and MCP. People can review and replay what an agent did, and pause it |

## Design goals

| Goal | Target |
| --- | --- |
| **5. Standard protocols** | SSH, HTTP with JSON, Prometheus queries and MCP, with no configuration language of our own. MCP tools carry the names and meaning of agents' own tools. Results are structured and error codes stable |
| **6. Records, not approvals** | Sessions are recorded. Commands, file transfers, SQL statements and Kubernetes requests are kept for at least six months, and the audit log has a hash chain. There are no approval workflows, command filters or session locks. People can pause access, end sessions and limit which machines and clusters may be used |
| **7. Credentials stay in Beacon** | Machines are reached with certificates valid for minutes; clusters, databases and Telnet devices with credentials Beacon keeps and does not show again. Secrets are encrypted in the database. Tokens have scopes, and expire unless given without an end on purpose |
| **8. Configured in the console** | Monitors, machines, access rules, vault items and settings are changed in the console, with a history. Monitors and machines can also be changed through the API, MCP, the command line and files |
| **9. Small** | The centre runs on 2 CPUs and 4 GB. The probe, the collector and the connection program on a machine are as light as they can be, measured before and after every addition. Installing takes 30 minutes |
| **10. Open source** | Apache-2.0, with everything in this repository. No lock-in to a model, a chat service or a cloud |
| **11. Hostable** | The workspace, the storage interface, protocol versions and metering are kept as seams. No hosted feature is built ahead of need |

## Not doing

- Beacon is not an agent and calls no model.
- No approval workflow, and no limits on individual operations.
- No log platform, tracing, APM or custom dashboards. Beacon has built-in dashboards for machines, and no editor for dashboards of one's own.
- No time-series database of our own. Metrics live in VictoriaMetrics.
- No remote desktop and no deployment system. Beacon receives deployment events from Flux and the like.
- No code that only one deployment needs.

## Version 1.0

1. Everyday monitoring, machine access and password management are done in Beacon. Alerts can be handled on a phone.
2. Another team installs Beacon from the README in 30 minutes, adds a probe location and a machine, and connects its own chat and agent.
3. Most critical alerts are resolved by a healing rule or an authorised agent, and people handle the rest. Everything the agent does goes through Beacon.

## When goals conflict

1. Lose no alert and leak no credential.
2. Make it easy for people.
3. Keep a record.
4. Make it easy for agents.
5. Stay small.
6. Add features.

# OwnerRoleGiven: somebody was given the owner role

## What it means

A person or an agent was given the role Owner. An owner reads and changes everything in Beacon: accounts, agents, settings, every machine an access rule names for them. The alert stands for 24 hours, or until the role is taken back, and for an hour at least: a role that is given and taken back within seconds is told of too. The first owner of a new installation is not told of, nor is an owner who gives the role to an agent of their own.

## What to check

1. Who gave it: the alert names them. Ask them, on another channel than the one the request came by.
2. What was done with it since: in Beacon, the audit log, filtered by the new owner (`GET /api/v1/audit?person=NAME`, which has their agents' actions too; for an agent `actor=PERSON / AGENT`); on machines, the command records with the same filter (`GET /api/v1/commands`).

## How to fix

It was meant: end the alert on its page, as an owner, or acknowledge it. It was not: change the role back on the person's or the agent's page (on the host, `beacon user role NAME oncall` or `beacon agent role NAME oncall`; `beacon agent disable NAME` stops an agent altogether), then look at whoever gave it, whose account or agent did it: disable it too until you know.

## How to verify

The person or the agent has another role, and the alert resolves within a minute, or an hour after the role was given.

To be told no longer: Monitoring, Notification rules, Security alerts.

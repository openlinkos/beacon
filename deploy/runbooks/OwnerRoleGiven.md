# OwnerRoleGiven: somebody was given the owner role

## What it means

A person was given the role Owner, or an agent the preset Owner. An owner reads and changes everything in Beacon: accounts, agents, settings, every machine an access rule names for them. The alert stands for 24 hours, or until the role is taken back. The first owner of a new installation is not told of.

## What to check

1. Who gave it: the alert names them. Ask them, on another channel than the one the request came by.
2. What was done with it since: the operation log, filtered by the new owner (`GET /api/v1/timeline?actor=NAME`).

## How to fix

It was meant: acknowledge the alert. It was not: change the role back on the person's or the agent's page (`beacon user role NAME oncall`; `beacon agent disable NAME`), then look at whoever gave it, whose account or agent did it: disable it too until you know.

## How to verify

The person or the agent has another role, and the alert resolves within a minute.

To be told no longer: Monitoring, Notification rules, Security alerts.

# SecretReflected: a service gave a secret back to whoever used it

## What it means

A person, an agent or a token used a secret of the vault in a request, and the service's answer held its value. Beacon withheld that answer: whoever asked has the status and a note. Two things do this. A service repeats what it is sent, as a debugging endpoint that answers with the request's headers does. Or somebody sends guesses at the secret to such a service, to learn from what Beacon withholds which guess is right.

Each time is an alert of its own, which stands for an hour. From the first on, Beacon refuses everybody who may use the item and not read it any further request with it (`secret.reflected`), whoever got the answer, until somebody who may manage the item resumes its use. Those who may read it go on.

## What to check

1. Which item and which address: the audit log, filtered by the action **Answer held the secret** (`GET /api/v1/audit?action=vault.item.use_reflected`). Each entry names who used it, the item and the address.
2. Does the request belong to what they were asked to do? An address nobody expected, or a body full of candidates, does not.

## How to fix

The service repeats its input and the request was meant: use another address of it, and limit the item to the addresses it is for, in the item's website or allowed hosts. The request was not meant: disable the agent (its page, or `beacon agent disable NAME`) or the person's account, then change the secret, where it is used and in the vault. The service had it, and what it does with what it is sent is not known.

Then let the item be used again: **Resume use** on its page, or `POST /api/v1/vault/items/ID/use/resume`. This takes **Manage** on the item. Until the secret is changed, do so only when the request was meant: whoever tried guesses knows by now which few thousand of them the secret is among.

## How to verify

No new entry of the kind in the audit log; the alert resolves by itself after an hour.

To be told no longer: Monitoring, Notification rules, Security alerts.

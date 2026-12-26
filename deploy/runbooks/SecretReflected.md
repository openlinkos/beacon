# SecretReflected: a service gave a secret back to whoever used it

## What it means

A person, an agent or a token used a secret of the vault without seeing it, and the service's answer held its value. Beacon withheld that answer: whoever asked has the status and a note. Two things do this. A service repeats what it is sent, as a debugging endpoint that answers with the request's headers does. Or somebody sends guesses at the secret to such a service, to learn from what Beacon withholds which guess is right.

Each time is an alert of its own, which stands for an hour. After 3 within 24 hours, Beacon refuses whoever asked any further use of that item until the first of them is a day old.

## What to check

1. Which item and which address: the operation log, filtered by whoever used it (`GET /api/v1/timeline?actor=NAME&kinds=secret`), as **Answer held the secret**.
2. Does the request belong to what they were asked to do? An address nobody expected, or a body full of candidates, does not.

## How to fix

The service repeats its input and the request was meant: use another address of it, and limit the item to the addresses it is for, in the item's website or allowed hosts. The request was not meant: disable the agent (its page, or `beacon agent disable NAME`) or the person's account, then change the secret, where it is used and in the vault. The service had it, and what it does with what it is sent is not known.

## How to verify

No new entry of the kind in the operation log; the alert resolves by itself after an hour.

To be told no longer: Monitoring, Notification rules, Security alerts.

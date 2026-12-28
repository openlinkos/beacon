# Access requests

A task sometimes needs a role, a machine or a password that the agent working on it does not have. The agent then asks for it, and whoever may give that access grants it on the same page. Members ask in the same way.

## Answer a request {#answer}

1. Open the request under **To handle** on the overview, or under **User management › Access requests**. When Beacon can send email, you also receive a message with its address.

2. Check who asks, for what, and why.

   ![An agent's request for the role Owner, with its reason and the button Grant access](/media/guide/access-request-en.webp)

3. Click **Grant access**. Beacon may ask for your password first. The agent has the access from its next request on, without signing in again.

To turn a request down, click **Refuse request**. You can leave a note, which the agent reads.

You see the requests of your own agents, and those you may grant. Nobody can grant more than they have, so for some requests of your agents the page says that someone with more access has to grant them. An owner can.

A request that nobody answers ends after 7 days. What you grant is changed or withdrawn where it always is: on the [agent's page](agents.md#change), under [Access rules](access.md#take-away) or in the vault.

## Have an agent ask {#agent}

When Beacon refuses an agent something for lack of access, the answer also says how to request it, so an agent usually asks by itself. You can tell it to, for example: "Request the role Owner in Beacon, then add the notification channel."

It gives you the address of the request. Once you have granted it, tell the agent to go on.

An agent sees only what it was given. To let it find what to request, click **Edit** beside **Visibility** on the [agent's page](agents.md#change) and choose **Names of everything its owner sees**. It then sees your vault items, clusters and databases by name, without usernames or passwords, and can use one once you have granted it.

An agent can never have more than its owner. When you lack the access yourself, request it for yourself first.

## Ask for access yourself {#ask}

1. Open **User management › Access requests** and click **Request access**.
2. Under **Access**, choose a role, or the machines, clusters or databases you need, and how long you need them.
3. Enter a **Reason** and click **Send request**.

The request goes to the people who may grant it, and the same page shows their answer. For a password in the vault, ask someone who manages its [collection](sharing.md#collections).

## Next {#next}

- [Authorise an agent](agents.md)
- [See what each role can do](../reference/permissions.md)

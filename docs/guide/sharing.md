# Share passwords

## Share a set of passwords with colleagues {#collections}

Put the items you want to share into a collection, and every member of the collection can use them. Only owners and vault admins can add collections.

1. Open **Vault › Items** and click the plus sign beside **Collections**.
2. Enter a name. Under **Members**, enter a colleague's username, choose a permission and click **Add**. To add a whole user group, enter `@` and the group's name.

   ![The collection dialog with a permission beside each member](/media/guide/collection-members-en.webp)

3. Click **Add collection**.
4. Open the item you want to share, choose **Assign to collections** in its **⋯** menu, tick the collection and click **Save**.

Choose **View** for someone who only uses the password and **Edit** for someone who needs to change it. The other permissions are in the [vault reference](../reference/vault.md#permissions).

## Send something once {#send}

To pass some text or a file to someone for a short time, create a Send. It is a link that expires, and the recipient needs no Beacon account.

1. Open **Vault › Send**, click **New Send**, and enter some text or choose a file.
2. Choose a time under **Deleted after**. For more protection, open **Additional options** and set a password or **Most views**.

   ![The New Send dialog with its additional options open](/media/guide/send-en.webp)

3. Click **Make the link**, then **Copy link** straight away, and send the link to the recipient. Afterwards, only this browser can copy it again.

The content is encrypted in your browser and the key exists only in the link, so even Beacon cannot read it.

## Let an agent use a secret {#agent}

When an agent has to call a service's API, you can let it use the secret without ever showing it the secret.

Add an item of the type **API credential** and enter its **Endpoint**, such as `https://api.example.com`, and its **Secret**. Then open the item, open **Access**, enter the agent's name under **Agent**, choose **Use without seeing** and how long it lasts, and click **Give access**.

![An item's Access with an agent about to be given it](/media/guide/agent-secret-en.webp)

From then on, Beacon adds the secret to each request the agent makes, and the agent gets only the response. Every use is recorded. For items of other types, see [Authorise an agent](agents.md#secrets).

## Next {#next}

- [Authorise an agent to take over your work](agents.md)
- [Invite your colleagues](people.md)

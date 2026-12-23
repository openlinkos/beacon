# Sharing

## Share with colleagues {#collections}

The members of a collection can all use the items in it. Only owners and the vault's admins add collections.

1. Open **Vault › Items** and press the plus sign beside **Collections**.
2. Give it a name. Under **Members**, enter a username, choose a permission and press **Add**.

   ![The collection dialog with a permission beside each member](/media/guide/collection-members-en.webp)

3. Press **Add collection**.
4. Open the item to share, choose **Assign to collections** in its **⋯** menu, tick the collection and save.

Give **View** to someone who only uses the password, and **Edit** to someone who changes it. All permissions are in the [vault reference](../reference/vault.md#permissions).

## Send something once {#send}

A Send is a link that stops working. The recipient needs no Beacon account.

1. Open **Vault › Send**, press **New Send**, and enter a text or choose a file.
2. Choose **Deleted after**. **Additional options** has a password and **Most views**.

   ![The New Send dialog with its additional options open](/media/guide/send-en.webp)

3. Press **Make the link** and send it to the recipient.

Your browser encrypts the content. The key is in the link alone, so Beacon cannot read it.

## Let an agent use a secret {#agent}

An agent can make requests with a secret it never sees.

1. Add an item of the type **API credential** with its **Endpoint**, such as `https://api.example.com`, and its **Secret**.
2. Open the item, unfold **Access**, enter the agent's name, and choose **Use without seeing** and for how long.

   ![An item's Access with an agent about to be given it](/media/guide/agent-secret-en.webp)

3. Press **Give access**.

When the agent makes a request, Beacon adds the secret and hands back only the answer. Each use is recorded.

## Next {#next}

- [Authorise an agent](agents.md)
- [Invite a member](people.md)

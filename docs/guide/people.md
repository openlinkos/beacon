# People

## Invite a member {#invite}

1. Open **User management › People** and click **Invite someone**.
2. Choose their role and click **Make the link**.

   ![The Invite someone dialog with a role chosen](/media/guide/invite-en.webp)

3. The link is shown only this once, so copy it straight away and send it to that person alone. It works once and expires after 24 hours.

They can sign in once they open the link and choose a username and a password. Each member has an account of their own, and what they do is recorded under it.

A role decides what a member can do, and each role includes everything in the rows above it:

| Role | Can |
| --- | --- |
| **Viewer** | See monitoring, alerts and session replays |
| **User** | Also handle alerts and use machines, clusters and databases |
| **Operator** | Also add machines and plan maintenance |
| **Owner** | Also manage monitors, people and the system's settings |

By default, a user can log in to every machine. Add [access rules](access.md) to limit that. A member who needs more later can [request it](access-requests.md). Everyone has a vault of their own, whatever their role.

## Turn on two-factor sign-in {#two-step}

With two-factor sign-in turned on, you enter a six-digit code from your phone as well as your password.

1. Click your initial at the top right, open **Personal settings › My account**, click **Set up** beside **Two-factor sign-in** and enter your password.
2. Scan the QR code with an authenticator app on your phone, enter the six digits it shows and click **Confirm**.

   ![Setting up two-factor sign-in, with the QR code and the field for the code](/media/guide/two-step-en.webp)

3. Keep the recovery codes somewhere safe. They are how you sign in if you lose the phone.

To avoid typing a code every time, click **Add passkey** on the same page and sign in with your fingerprint or face.

An owner can also tick **Require two-factor sign-in of everyone** under **System settings › Security**.

## Help someone back in {#recover}

Open the person's page and use its **⋯** menu:

- They forgot their password: choose **Make reset link** and send them the link.
- They lost their phone and have no recovery code: choose **Reset two-factor sign-in**.

## When someone leaves {#leave}

Open the person's page and choose one of these from its **⋯** menu:

- **Disable** signs them out immediately and stops their agents. You can enable the account again later.
- **Remove** deletes their account, their agents and their personal vault. The record of what they did is kept.

::: warning
Removing is permanent, and nothing in their personal vault can be recovered. If you are not sure, disable the account first.
:::

To only make someone sign in again, click **Sign out everywhere** under **Signed-in devices** on their page.

## Next {#next}

- [Limit the machines a member can log in to](access.md)
- [Share passwords with members](sharing.md)
- [See what each role can do](../reference/permissions.md)

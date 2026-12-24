# Members

## Invite a member {#invite}

1. Open **User management › People** and click **Invite someone**.
2. Choose their role and click **Make the link**.

   ![The Invite someone dialog with a role chosen](/media/guide/invite-en.webp)

3. The link is shown only this once, so copy it straight away and send it to that person alone. It works once and expires after 24 hours.

When they open the link and choose a username and a password, they are in.

The role decides what they can do. Each role includes everything the ones above it can do:

| Role | Can |
| --- | --- |
| **Viewer** | See monitoring, alerts and session replays |
| **User** | Also handle alerts and use machines, clusters and databases |
| **Operator** | Also add machines and plan maintenance |
| **Owner** | Also manage monitors, people and the system's settings |

To begin with, a user can log in to every machine. Add [access rules](access.md) to limit that. Everyone has a vault of their own, whatever their role.

## Turn on two-factor sign-in {#two-step}

With two-factor sign-in, you enter a six-digit code from your phone as well as your password.

1. Click your initial at the top right, open **Personal settings › My account**, click **Set up** beside **Two-factor sign-in** and enter your password.
2. Scan the QR code with an authenticator app on your phone, enter the six digits it shows and click **Confirm**.

   ![Setting up two-factor sign-in, with the QR code and the field for the code](/media/guide/two-step-en.webp)

3. Keep the recovery codes somewhere safe. If you ever lose the phone, they are how you sign in.

If typing a code every time is a nuisance, click **Add passkey** on the same page and sign in with your fingerprint or face from then on.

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

If you only want to make someone sign in again, click **Sign out everywhere** under **Signed-in devices** on their page.

## Next {#next}

- [Limit the machines they can log in to](access.md)
- [Share passwords with them](sharing.md)
- [See what each role can do](../reference/permissions.md)

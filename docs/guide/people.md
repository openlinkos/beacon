# Members

## Invite a member {#invite}

1. Open **User management › People** and press **Invite someone**.
2. Choose a role and press **Make the link**.

   ![The Invite someone dialog with a role chosen](/media/guide/invite-en.webp)

3. Send the link to that person only. It is shown this once, works once and expires after 24 hours.

They open the link, choose a username and a password, and are signed in.

| Role | May |
| --- | --- |
| **Viewer** | See monitoring, alerts and session replays |
| **User** | Also handle alerts and use machines, clusters and databases |
| **Operator** | Also add machines and plan maintenance |
| **Owner** | Also manage monitors, people and the system's settings |

At first a user may use every machine. [Access rules](access.md) limit that. Everyone has a vault.

## Turn on two-step sign-in {#two-step}

1. Press your initial at the top right, open **Personal settings › My account**, press **Set up** beside **Two-factor sign-in** and enter your password.
2. Scan the QR code with an authenticator app on your phone, enter the six digits and press **Confirm**.

   ![Setting up two-factor sign-in, with the QR code and the field for the code](/media/guide/two-step-en.webp)

3. Keep the recovery codes somewhere safe. They sign you in if you lose the phone.

You can also press **Add passkey** on the same page and sign in with your fingerprint or face from then on.

An owner can tick **Require two-factor sign-in of everyone** under **System settings › Security**.

## Help someone back in {#recover}

Open the person's page and use its **⋯** menu:

- Forgotten password: choose **Make reset link** and send it to them.
- Lost phone: choose **Reset two-factor sign-in**.

## When someone leaves {#leave}

Open the person's page and choose one from its **⋯** menu:

- **Disable** signs them out at once and stops their agents. You can enable them again.
- **Remove** deletes their account, agents and personal vault for good. What they did stays on record.

To sign someone out and no more, press **Sign out everywhere** under **Signed-in devices**.

## Next {#next}

- [Limit which machines they use](access.md)
- [Share passwords](sharing.md)
- [Permissions](../reference/permissions.md)

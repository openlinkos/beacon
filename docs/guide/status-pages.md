# Status pages

## Publish a status page {#publish}

A status page is a public page where your users can see for themselves whether your services are up. It shows the results of your monitors, so [add those](monitors.md) first.

1. Open **Monitoring › Status pages** and click **Add status page**. Enter an **Address name** and a **Title**, tick the monitors you want to make public under **Monitors to show**, and click **Add status page**. The page's address is `/status/ADDRESS-NAME`.

2. The page is public as soon as you add it, and anyone can open it without signing in. Click **Open page** to see it.

   ![A public status page with its components and their last 90 days](/media/guide/status-public-en.webp)

3. Back in the editor, click the title, the description or the footer to change the text. **Add component group** sorts many monitors into groups.

   ![A status page being edited, components on the left and the announcement on the right](/media/guide/status-edit-en.webp)

4. Click **Publish** when you are done. Until you do, the public page stays as it was.

If a monitor's name is not meant for outsiders, click the name here and change it. The monitor itself keeps its name.

## Keep your users informed {#updates}

When a monitor goes down, an incident appears on the status page automatically. To tell your users how the fix is going, open the alert, write a line starting with `public:` under **Notes** and click **Add note**. It appears under the incident:

```
public: We are switching the database over and expect to be back in 10 minutes.
```

[Planned maintenance](maintenance.md) is shown automatically too. For anything else, write an **Announcement** on the right of the editor and click **Publish**.

## Use your own domain {#domain}

To serve the status page from a name such as `status.example.com`:

1. Point the domain at the server Beacon runs on.

2. In the status page's **Settings**, enter the name under **Custom domain** and click **Publish**.

3. Give the domain a certificate as described in [Set up HTTPS](https.md).

## Show the status on another site {#badges}

A badge is a small image that follows a monitor's status. In the status page's editor, click **⋯** beside a monitor, then **Badges**, then **Copy Markdown**, and paste it into a README or a web page. If the menu has no **Badges**, click **Publish** first.

## Next {#next}

- [Plan maintenance](maintenance.md)
- [Set up notifications](notifications.md)
- [Check from several locations](probes.md)

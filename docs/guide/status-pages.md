# Status pages

## Publish a status page {#publish}

When a service fails, your users first want to know whether the problem is on their side. A status page is a public page that shows them whether each service is up. It is built from the results of your monitors, so [add those](monitors.md) first.

1. Open **Monitoring › Status pages** and click **Add status page**. Enter an **Address name** and a **Title**, and tick the monitors to make public under **Monitors to show**. The page is public as soon as you add it: anyone can open it without signing in. Click **Add status page**. The page's address is `/status/ADDRESS-NAME`.

2. Click **Open page** to see it.

   ![A public status page with its components and their last 90 days](/media/guide/status-public-en.webp)

3. Back in the editor, click the title, the description or the footer to change the text. If you have many monitors, click **Add component group** to show them in groups.

   ![A status page being edited, components on the left and the announcement on the right](/media/guide/status-edit-en.webp)

4. Click **Publish** when you are done. Until you do, the public page stays as it was.

If a monitor's name is not suitable for the public, click the name in the editor and change it. The monitor itself keeps its name.

## Keep your users informed {#updates}

When a monitor goes down, an incident appears on the status page automatically. To tell your users how the fix is going, open the alert, write a line starting with `public:` under **Notes** and click **Add note**. It appears under the incident:

```
public: We are switching the database over and expect to be back in 10 minutes.
```

[Planned maintenance](maintenance.md) is shown automatically too. For anything else your users should know, write an **Announcement** on the right of the editor and click **Publish**.

## Use your own domain {#domain}

To serve the status page from a name such as `status.example.com`:

1. Point the domain at the server Beacon runs on.

2. In the status page's **Settings**, enter the name under **Custom domain** and click **Publish**.

3. Give the domain a certificate as described in [Set up HTTPS](https.md).

## Show the status on another site {#badges}

A badge is a small image that follows a monitor's status, for a README or another web page. In the status page's editor, click **⋯** beside a monitor, then **Badges**, then **Copy Markdown**, and paste it where you need it. If the menu has no **Badges**, click **Publish** first to publish your pending changes.

## Next {#next}

- [Plan maintenance](maintenance.md)
- [Set up notifications](notifications.md)
- [Check from several locations](probes.md)

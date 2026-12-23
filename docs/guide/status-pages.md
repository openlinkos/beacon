# Status pages

## Publish a status page {#publish}

A status page shows the results of your monitors, so [add those](monitors.md) first.

1. Open **Monitoring › Status pages** and press **Add status page**. Give the name for its address and a title, choose the monitors to show, and save.

2. The page is public at once, and nobody needs to sign in to read it. Press **Open page** to look at it.

   ![A public status page with its components and their last 90 days](/media/guide/status-public-en.webp)

3. Click the title, the description or the footer to change it. **Add component group** puts monitors under headings.

   ![A status page being edited, components on the left and the announcement on the right](/media/guide/status-edit-en.webp)

4. Press **Publish** to put your changes on the public page.

If a monitor's name is not meant for the public, change it here. The monitor keeps its own.

## Say what is going on {#updates}

When a monitor goes down, the page shows an incident by itself. Open the alert and add a **Note** that begins with `public:`. It appears under the incident:

```
public: We are switching the database over and expect to be back in 10 minutes.
```

[Planned maintenance](maintenance.md) shows up by itself too. For anything else, write an **Announcement** on the right of the page.

## Use a domain of your own {#domain}

1. Point the name, such as `status.example.com`, at Beacon.

2. In the page's **Settings**, fill in **Custom domain** and press **Publish**.

3. Give the name a certificate as [HTTPS](https.md) describes.

## Show the state on another site {#badges}

Press **⋯** beside a monitor and then **Badges**. Copy the Markdown into a README or a web page.

## Next {#next}

- [Plan maintenance](maintenance.md)
- [Notifications](notifications.md)
- [Check from other places](probes.md)

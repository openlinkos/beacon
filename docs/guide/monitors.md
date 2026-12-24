# Monitors

## Monitor a website {#add-a-monitor}

1. Open **Monitoring › Monitors** and click **Add monitor**.

   ![The list of monitors with their state, uptime and response time](/media/guide/monitor-list-en.webp)

2. Leave **Type** as **HTTP(s)** and enter the site's address under **URL**.

3. A broken site can still return a page. To check the content as well, select **Contain a keyword** under **The answer must** and enter a phrase from the page under **Keyword**.

   ![The Add monitor dialog with an address and a keyword](/media/guide/monitor-add-en.webp)

4. Click **Add monitor**. The monitor's page opens, and after about a minute it shows **Up**.

   ![A monitor's page: up, with its uptime and response time](/media/guide/monitor-page-en.webp)

A monitor goes **Down** and raises an alert once it has failed more times in a row than its **Retries** (1 by default). With several probe locations, at least two of them, and at least half, must see the failure. One successful check brings it back **Up**.

For a TCP port, a database, a Docker container and more, change **Type** in the same dialog. [Monitor types](../reference/monitors.md) lists the fields for each.

## Monitor a scheduled job {#push}

A scheduled job, such as the nightly backup, tells Beacon each time it succeeds. Its monitor goes down when no report arrives in time.

1. Add a monitor and set **Type** to **Push**. Set **Expect a push every (seconds)** a little longer than the job's interval: `90000` (25 hours) for a daily job.

2. Click **Add monitor**. The dialog shows the **Push address** only this once, so copy it before you click **Done**.

3. End the job with a command that requests the address on success:

   ```bash
   /usr/local/bin/backup.sh && curl -fsS --retry 5 "PUSH_ADDRESS"
   ```

A job that knows it has failed can say so: add `?status=down&msg=disk+full` to the address and the alert is raised straight away.

## Certificates and domains {#expiry}

The monitor for an HTTPS site alerts you 14 days before its certificate expires. To change that, edit the monitor and set **Days before expiry** under **Alerts**. To turn the alert off, untick **Warn before the certificate expires**.

For a domain, add a monitor with **Type** set to **Domain expiry**. It alerts you 30 days before the domain expires.

## Next {#next}

- [Get alerts on your phone](notifications.md)
- [Check from several locations](probes.md)
- [Publish a status page](status-pages.md)

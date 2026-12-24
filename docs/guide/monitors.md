# Monitors

## Monitor a website {#add-a-monitor}

Beacon alerts you when your site stops responding or its page is no longer right.

1. Open **Monitoring › Monitors** and click **Add monitor**.

   ![The list of monitors with their state, uptime and response time](/media/guide/monitor-list-en.webp)

2. Leave **Type** at its default, **HTTP(s)**, and enter the site's address under **URL**.

3. A broken site can still return a page. To check the content too, select **Contain a keyword** under **The answer must** and enter a phrase from the page under **Keyword**.

   ![The Add monitor dialog with an address and a keyword](/media/guide/monitor-add-en.webp)

4. Click **Add monitor**. The monitor's own page opens. After about a minute it shows **Up**, which means checks are running.

   ![A monitor's page: up, with its uptime and response time](/media/guide/monitor-page-en.webp)

A monitor goes **Down** and raises an alert once it has failed more times in a row than its **Retries** (1 by default). With several probe locations, at least two of them, and at least half, must see the failure. One successful check brings it back **Up**.

To monitor a TCP port, a database, a Docker container and more, change **Type** in the same dialog. [Monitor types](../reference/monitors.md) lists the fields for each.

## Monitor a scheduled job {#push}

You can also be alerted when a scheduled job, such as the nightly backup, did not run. The job tells Beacon each time it succeeds, and the monitor goes down when it has not heard in time.

1. Add a monitor and set **Type** to **Push**. Set **Expect a push every (seconds)** a little longer than the job's schedule: for a daily job, `90000`, which is 25 hours.

2. Click **Add monitor**. The dialog now shows the **Push address**. It is shown only this once, so copy it before you click **Done**.

3. End the job with a command that requests the address on success:

   ```bash
   /usr/local/bin/backup.sh && curl -fsS --retry 5 "PUSH_ADDRESS"
   ```

A job that knows it has failed can say so: add `?status=down&msg=disk+full` to the address and the alert is raised straight away.

## Certificates and domains {#expiry}

Certificates need no monitor of their own. A monitor for an HTTPS site alerts you 14 days before the certificate expires. To change that, edit the monitor and set **Days before expiry** under **Alerts**. To turn the alert off, untick **Warn before the certificate expires**.

A domain needs its own monitor: set **Type** to **Domain expiry** and enter the domain. It alerts you 30 days before the domain expires.

## Next {#next}

- [Get alerts on your phone](notifications.md)
- [Check from several locations](probes.md)
- [Publish a status page](status-pages.md)

# Monitors

## Watch a website {#add-a-monitor}

1. Open **Monitoring › Monitors** and press **Add monitor**.

   ![The list of monitors with their state, uptime and response time](/media/guide/monitor-list-en.webp)

2. Leave the type at **HTTP(s)** and give the address under **URL**.

3. To be sure the page itself is right, choose **Contain a keyword** under **The answer must**, and give a few words from the page.

   ![The Add monitor dialog with an address and a keyword](/media/guide/monitor-add-en.webp)

4. Press **Add monitor**. The monitor's page opens and says **Up** within a minute.

   ![A monitor's page: up, with its uptime and response time](/media/guide/monitor-page-en.webp)

A monitor is **Down**, and raises an alert, once it has failed more times in a row than its **Retries**. With several probe locations, at least two of them, and at least half, must see it fail. One success brings it back up.

For a TCP port, a database, a Docker container and the rest, choose another type in the same dialog. [Monitor types](../reference/monitors.md) lists their fields.

## Watch a scheduled job {#push}

Be told when the nightly backup did not run:

1. Add a monitor of the type **Push**. For a daily job, set **Expect a push every (seconds)** to `90000` (25 hours).

2. Save, and copy the **Push address**. It is shown once.

3. Have the job request that address when it succeeds:

   ```bash
   /usr/local/bin/backup.sh && curl -fsS --retry 5 "PUSH_ADDRESS"
   ```

To report a failure at once, add `?status=down&msg=disk+full` to the address.

## Certificates and domains {#expiry}

A monitor of an HTTPS website alerts 14 days before its certificate expires. **Certificate warning (days)** changes that; left empty, it raises no alert.

For a domain, add a monitor of the type **Domain expiry** and give the domain. It alerts 30 days before the domain expires.

## Next {#next}

- [Get the alerts](notifications.md)
- [Check from other places](probes.md)
- [Publish a status page](status-pages.md)

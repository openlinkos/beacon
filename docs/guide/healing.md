# Self-healing

## Restart a service when it fails {#run-a-job}

Some faults clear when a service is restarted, and need not wait for a person. Save the restart command as a job and add a healing rule: Beacon then runs the job whenever a matching alert fires.

First [save a job](jobs.md#schedule), such as `sudo systemctl restart nginx`, and run it once by hand to make sure it works.

1. Open **Monitoring › Self-healing**, click **Add rule** and enter a **Name**.

2. Choose which alerts trigger the rule: tick the **Severity** levels and the **Services**. With no service ticked, alerts for every service trigger it.

3. Under **Kind**, select **Job**, then choose your job under **Job**.

4. Under **Machines**, choose where the job runs. **The job’s machines** are the ones saved with the job. **The alert’s machine** is the one that failed, and needs **Machine** set on the monitor.

   ![The Add rule dialog with a service, a job and a machine](/media/guide/healing-add-en.webp)

5. Click **Save**.

To avoid restart loops, a rule runs once for each failure, and at most 3 times an hour on one machine. After the job succeeds, the alert ends only when the checks pass again.

## See what a rule did {#runs}

In **Monitoring › Self-healing**, click a rule to expand its runs: which alert triggered each one, which machines it ran on, and whether it succeeded. Each run is also in the **Response record** on the alert's page.

![A rule unfolded to show its runs](/media/guide/healing-runs-en.webp)

If a rule's status is **Cannot run**, expand it to see the reason.

If you would rather decide each time, add no rule. When an alert fires, click **Run job** on its page and choose the job yourself.

## Notify another system {#callback}

A healing rule can also hand the alert to a program of your own. With **Kind** set to **HTTP callback**, the alert is sent to the **URL** you enter. With **GitHub workflow**, it starts a workflow in your repository. [Webhooks](../reference/webhooks.md) describes what is sent.

## Next {#next}

- [Let an agent handle alerts](agent-alerts.md)
- [Save and run jobs](jobs.md)
- [Set up notifications](notifications.md)

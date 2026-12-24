# Self-healing

## Restart a service when it fails {#run-a-job}

Save a restart command as a job, add a healing rule, and the job runs whenever a matching alert fires.

First [save a job](jobs.md#schedule), such as `sudo systemctl restart nginx`, and run it once by hand to make sure it works.

1. Open **Monitoring › Self-healing**, click **Add rule** and enter a **Name**.

2. Choose which alerts trigger the rule: tick the **Severity** levels and the **Services**. With no service ticked, alerts for every service trigger it.

3. Under **Kind**, select **Job**, then choose your job under **Job**.

4. Under **Machines**, choose where the job runs. **The job’s machines** are the ones saved with the job. **The alert’s machine** is the one that failed, and needs **Machine** set on the monitor.

   ![The Add rule dialog with a service, a job and a machine](/media/guide/healing-add-en.webp)

5. Click **Save**.

To avoid restart loops, a rule runs once for each failure, and at most 3 times an hour on one machine. After the job succeeds, the alert ends only when the checks pass again.

## See what a rule did {#runs}

In **Monitoring › Self-healing**, click a rule to expand its runs: which alert triggered each one, which machines it ran on, and whether it succeeded. The same entries appear in the alert's **Timeline**.

![A rule unfolded to show its runs](/media/guide/healing-runs-en.webp)

If a rule's status is **Cannot run**, expand it to see the reason.

To decide each time yourself, add no rule: click **Run job** on the alert's page and choose the job.

## Notify another system {#callback}

A rule can also notify a program of your own or start a GitHub workflow. With **Kind** set to **HTTP callback**, the alert is sent to the **URL** you enter. With **GitHub workflow**, a workflow starts in your repository. [Webhooks](../reference/webhooks.md) describes what is sent.

## Next {#next}

- [Let an agent handle alerts](agent-alerts.md)
- [Save and run jobs](jobs.md)
- [Set up notifications](notifications.md)

# Self-healing

## Restart a service when it fails {#run-a-job}

You need a [saved job](jobs.md#schedule), such as `sudo systemctl restart nginx`, that works when you run it yourself.

1. Open **Monitoring › Self-healing** and press **Add rule**.

2. Choose the **Severity** and the **Services** that set it off. With no service chosen, it acts on all of them.

3. Under **Kind** choose **Job**, then the job to run.

4. Choose where it runs: **The job’s machines**, or **The alert’s machine**. For the second, choose the **Machine** on the monitor first.

   ![The Add rule dialog with a service, a job and a machine](/media/guide/healing-add-en.webp)

5. Press **Save**. The rule runs by itself at the next failure.

It runs once for each failure, and at most 3 times an hour on one machine. After the job, the alert ends only when the checks succeed again.

## See what it did {#runs}

Click a rule to unfold its runs: which alert set it off, on which machines, and whether it worked. The alert's **Timeline** has them too.

![A rule unfolded to show its runs](/media/guide/healing-runs-en.webp)

When a rule says **Cannot run**, unfold it to read why.

To decide each time yourself, press **Run job** on the alert's page and choose the job.

## Tell another system {#callback}

With the kind **HTTP callback**, the alert is sent to a program of yours. **GitHub workflow** starts a workflow in a repository. [Webhooks](../reference/webhooks.md) has the formats.

## Next {#next}

- [Let an agent handle alerts](agent-alerts.md)
- [Jobs](jobs.md)
- [Notifications](notifications.md)

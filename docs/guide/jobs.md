# Jobs

## Run a command on many machines {#run}

1. Open **Bastion › Quick command** and tick the machines on the left.

2. Type the command, for example `df -h`, and press **Run**.

   ![Quick command, two machines ticked and the command beside them](/media/guide/quick-command-en.webp)

3. Under **Result**, read what each machine printed.

   ![The results, a line for each machine with its outcome](/media/guide/job-result-en.webp)

You can choose up to 100 machines at once.

## Run it every night {#schedule}

1. In **Quick command**, press **Save as job** and give it a name.

2. Set **Schedule** to **Cron** and **Cron expression** to `0 3 * * *`, which is 3 o'clock every night. Choose the **Time zone** and save.

   ![The Save as job dialog, set to 3 o'clock every night](/media/guide/job-schedule-en.webp)

What each run did is in **Execution history**. Change the job, switch it off or run it now under **Saved jobs**.

A job runs as the person who saved it. When that person may no longer use a machine, the job does not run there either.

## Send a file {#send-a-file}

Open **Bastion › Send a file** to put one file at the same path on many machines, up to 64 MiB.

## Next {#next}

- [Run a job when an alert fires](healing.md)
- [See what has been run](sessions.md)
- [Limit who may use which machine](access.md)

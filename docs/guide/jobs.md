# Job centre

When the same command has to run on several machines, you need not log in to each one. Select the machines in the job centre, run the command once, and read every machine's result in one list.

## Run a command on many machines {#run}

1. Open **Bastion › Quick command** and tick the machines on the left. Ticking a group selects all of its machines.

2. Enter the command on the right, for example `df -h`, and click **Run**.

   ![Quick command, two machines ticked and the command beside them](/media/guide/quick-command-en.webp)

3. **Result** below shows, for each machine, whether the command succeeded and what it printed.

   ![The results, a line for each machine with its outcome](/media/guide/job-result-en.webp)

You can select up to 100 machines at a time.

## Save a job and run it on a schedule {#schedule}

Save a command you use often as a job, so that you need not enter it again. A saved job runs with one click, on a schedule, or [when something fails](healing.md).

1. In **Quick command**, select the machines, enter the command, click **Save as job** at the top right and enter a **Name**.

2. **Schedule** starts as **By hand**, which only saves the job. To run it every night, select **Cron** and enter `0 3 * * *` (3 o'clock every day) under **Cron expression**. Check the **Time zone** and click **Save**.

   ![The Save as job dialog, set to 3 o'clock every night](/media/guide/job-schedule-en.webp)

Your jobs are under **Saved jobs**, where you can change or disable one, or click **Run now**. Every run is in **Execution history**.

A job runs as the person who saved it. If that person loses access to a machine, the job stops running there.

## Send a file {#send-a-file}

To put one file on several machines, open **Bastion › Send a file**. Tick the machines, choose the file, enter where it goes under **Path on each machine**, for example `/tmp/`, and click **Send file**. The file can be up to 64 MiB.

## Next {#next}

- [Run a job automatically when something fails](healing.md)
- [See the commands that were run](sessions.md)
- [Limit who can use which machines](access.md)

# Session audit

Beacon records who ran which command on which machine and who changed which file. When something goes wrong, look here.

## Find a command and replay it {#replay}

1. Open **Bastion › Command records**. Choose a time range first, then filter by **Done by** or **Machine**. To see only the commands that went wrong, click **Failed only**.

   ![Command records of one machine, with user and exit code](/media/guide/command-records-en.webp)

2. Click a command. Its output at the time unfolds underneath.

3. To see what happened before and after, click **Replay** on that row. The recording plays from that command. Every command of the session is listed on the right, and clicking one jumps to it.

   ![A replay, the terminal on the left and the commands on the right](/media/guide/replay-en.webp)

If you are starting from an alert, open its page and look at the **Timeline**. It lists the sessions and commands on that machine around that time, each with its replay.

## See what changed in a file {#files}

Open **Bastion › File transfers** and click a file to see which lines differ before and after the change.

![The difference in a configuration file, lines removed and lines added](/media/guide/file-diff-en.webp)

A file changed with an editor such as vim in the terminal is not in this list. Watch the replay of that session instead.

## Send a recording to someone {#share}

To show a recording to someone without a Beacon account, create a share link. Only an owner can do this: under **Bastion › Sessions**, open the session, click **Create share link** in its **⋯** menu, then click **Copy link**.

Anyone who has the link can watch the replay and download the recording without signing in, so do not post it anywhere public. The link expires after 30 days. To cancel it sooner, click **Revoke all links** in the same menu.

If the menu has no such item, fill in the **Public address** under **System settings › General** first.

## Watch or end a session in progress {#live}

Open **Bastion › Sessions**. **Online** lists the sessions that are open right now. Click **Watch** to see the terminal live. If something looks wrong, click **End**: the session is closed immediately, and whatever it was running on the machine stops.

## Next {#next}

- [Limit who can log in](access.md)
- [Run a command on many machines](jobs.md)
- [Authorise an agent to take over your work](agents.md)

# Session audit

Beacon records who ran which command on which machine, and who changed which file.

## Find a command and replay it {#replay}

1. Open **Bastion › Command records**. Choose a time range, then filter by **Done by** or **Machine**. To see only the commands that failed, click **Failed only**.

   ![Command records of one machine, with user and exit code](/media/guide/command-records-en.webp)

2. Click a command. Its output unfolds underneath.

3. To see what happened before and after, click **Replay** on that row. The recording plays from that command, with the session's commands listed on the right: click one to jump to it.

   ![A replay, the terminal on the left and the commands on the right](/media/guide/replay-en.webp)

From an alert, open the **Timeline** on its page: the sessions and commands on that machine around that time, each with its replay.

## See what changed in a file {#files}

Open **Bastion › File transfers** and click a file to see which lines changed.

![The difference in a configuration file, lines removed and lines added](/media/guide/file-diff-en.webp)

A file changed in the terminal with an editor such as vim is not in this list. Watch the replay of that session instead.

## Send a recording to someone {#share}

To show a recording to someone without a Beacon account, create a share link. Only an owner can do this: under **Bastion › Sessions**, open the session, click **Create share link** in its **⋯** menu, then click **Copy link**.

Anyone with the link can watch the replay and download the recording without signing in, so do not post it anywhere public. The link expires after 30 days. To end it sooner, click **Revoke all links** in the same menu.

If the menu has no **Create share link**, fill in the **Public address** under **System settings › General** first.

## Watch or end a session in progress {#live}

Open **Bastion › Sessions**. **Online** lists the sessions that are open now. Click **Watch** to see the terminal live. Click **End** to close the session immediately: whatever it was running on the machine stops.

## Next {#next}

- [Limit who can log in](access.md)
- [Run a command on many machines](jobs.md)
- [Authorise an agent to take over your work](agents.md)

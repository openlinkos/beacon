# Session audit

When something breaks in production, the first question is often who did what on the machine beforehand. Beacon keeps the commands that people and agents run through it, and the files they change, in one record, and every session can be replayed.

## Find a command and replay it {#replay}

1. Open **Bastion › Command records**. Choose a time range, then filter by **Done by** or **Machine**. To see only the commands that failed, click **Failed only**.

   ![Command records of one machine, with user and exit code](/media/guide/command-records-en.webp)

2. Click a command. Its output unfolds underneath.

3. To see what happened before and after, click **Replay** on that row. The recording plays from that command, with the session's commands listed on the right: click one to jump to it.

   ![A replay, the terminal on the left and the commands on the right](/media/guide/replay-en.webp)

If you are starting from an alert, open the **Timeline** on its page. It lists the sessions and commands on that machine around that time, and each can be replayed.

## See what changed in a file {#files}

To check what was changed in a file, open **Bastion › File transfers** and click the file to see which lines differ.

![The difference in a configuration file, lines removed and lines added](/media/guide/file-diff-en.webp)

A file changed in the terminal with an editor such as vim is not in this list. Watch the replay of that session instead.

## Send a recording to someone {#share}

To show a recording to someone without a Beacon account, create a share link. Only an owner can do this: under **Bastion › Sessions**, open the session, click **Create share link** in its **⋯** menu, then click **Copy link**.

Anyone with the link can watch the replay and download the recording without signing in, so do not post it anywhere public. The link expires after 30 days. To end it sooner, click **Revoke all links** in the same menu.

If the menu has no **Create share link**, the **Public address** is not set: fill it in under **System settings › General** first.

## Watch or end a session in progress {#live}

Open **Bastion › Sessions**. **Online** lists the sessions that are open now. Click **Watch** to see the terminal live. If something looks wrong, click **End**: the session closes immediately, and whatever it was running on the machine stops.

## Next {#next}

- [Change who can log in](access.md)
- [Run a command on many machines](jobs.md)
- [Authorise an agent to take over your work](agents.md)

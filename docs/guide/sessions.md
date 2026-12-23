# Session audit

## Find a command and replay it {#replay}

1. Open **Bastion › Command records**, choose a time, and filter by **Done by** or **Machine**. Press **Failed only** to see what went wrong.

   ![Command records of one machine, with user and exit code](/media/guide/command-records-en.webp)

2. Click a command to unfold its output.

3. Press **Replay** to play the session from that command. Click another command on the right to jump to it.

   ![A replay, the terminal on the left and the commands on the right](/media/guide/replay-en.webp)

You can also start from an alert: its page has a **Timeline** of the sessions and commands on that machine around that time, each with its replay.

## See what changed in a file {#files}

Open **Bastion › File transfers** and click a file to unfold what it was before and after.

![The difference in a configuration file, lines removed and lines added](/media/guide/file-diff-en.webp)

For a file changed with an editor in the terminal, watch the session's replay.

## Send a recording to someone {#share}

As an owner, open the session, and in its **⋯** menu press **Create share link**, then **Copy link**. Whoever has the link can watch and download without signing in, for 30 days.

To end it sooner, press **Revoke all links** in the same menu.

## Sessions going on now {#live}

Under **Bastion › Sessions**, in **Online**, press **Watch** to follow a session or **End** to close it.

## Next {#next}

- [Limit who may log in](access.md)
- [Run a command on many machines](jobs.md)
- [Authorise an agent](agents.md)

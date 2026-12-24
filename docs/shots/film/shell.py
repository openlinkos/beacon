#!/usr/bin/env python3
# The agent's terminal: one shell on the machine, through Beacon's SSH channel, that stays open between its commands, as
# with tmux.
#
#   shell.py 'COMMAND'      types the command, waits until the prompt is back, prints what the terminal showed
#
# SHELL_TO, SHELL_PORT and SHELL_KEY say where; BEACON_RUN goes with it as the agent's run. The shell is opened with the
# first command and ends with `exit`, or with the process named in SHELL_WHILE.
import fcntl, os, pty, re, select, signal, socket, struct, sys, termios, time

ROWS, COLUMNS = 22, 88
place = os.path.join(os.environ["SHELL_DIR"], "shell.sock")
prompt = re.compile(rb"(^|\n)\w+@[\w-]+:\S*[$#] $")
plain = re.compile(rb"\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b\[[0-9;:?]*[A-Za-z]|\x1b[=>()][A-Z0-9]?|\r")

def serve(listener):
    pid, tty = pty.fork()
    if pid == 0:
        e = os.environ
        e["TERM"] = "xterm-256color"
        fcntl.ioctl(0, termios.TIOCSWINSZ, struct.pack("HHHH", ROWS, COLUMNS, 0, 0))
        os.execvp("ssh", ["ssh", "-tt", "-F", "none", "-p", e["SHELL_PORT"], "-i", e["SHELL_KEY"], "-o", "IdentitiesOnly=yes",
                          "-o", "IdentityAgent=none", "-o", "StrictHostKeyChecking=accept-new", "-o", "LogLevel=ERROR", "-o", "UserKnownHostsFile=" + place + ".hosts",
                          "-o", "SetEnv=BEACON_RUN=" + e.get("BEACON_RUN", ""), e["SHELL_TO"]])

    def read(seconds):
        """What the terminal shows until the prompt is back; None after it once the shell is gone."""
        said, end = b"", time.time() + seconds
        while time.time() < end:
            if select.select([tty], [], [], 0.2)[0]:
                try:
                    piece = os.read(tty, 65536)
                except OSError:
                    piece = b""
                if not piece:
                    return said, False
                said += piece
                if prompt.search(plain.sub(b"", said)):
                    return said, True
        return said + b"\n(still running)", True

    said, there = read(30)
    listener.settimeout(1)
    while there:
        try:
            os.kill(int(os.environ["SHELL_WHILE"]), 0)
        except OSError:
            break
        try:
            c, _ = listener.accept()
        except socket.timeout:
            continue
        for key in c.recv(65536).decode() + "\r":  # key by key, so that who watches the recording can read along
            os.write(tty, key.encode())
            time.sleep(0.04)
        said, there = read(90)
        c.sendall(plain.sub(b"", said))
        c.close()
    os.unlink(place)
    os.kill(pid, signal.SIGHUP)

def ask(command):
    for _ in range(300):
        try:
            s = socket.socket(socket.AF_UNIX)
            s.connect(place)
            break
        except OSError:
            time.sleep(0.1)
    s.sendall(command.encode())
    while piece := s.recv(65536):
        sys.stdout.buffer.write(piece)
    print()

if not os.path.exists(place):
    listener = socket.socket(socket.AF_UNIX)
    listener.bind(place)
    listener.listen(4)
    if os.fork() == 0:
        os.setsid()
        for f in (0, 1, 2):
            os.dup2(os.open(os.devnull, os.O_RDWR), f)
        serve(listener)
        os._exit(0)
    listener.close()
ask(" ".join(sys.argv[1:]))

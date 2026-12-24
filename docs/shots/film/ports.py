# On the machine: says which ports are listened on, over the virtio socket's port 1, a line each time they change, and
# passes a connection to any other port on to the same one of 127.0.0.1 (machine.swift is the other end).
import socket, threading, time

def listening():
    up = set()
    for f in ("/proc/net/tcp", "/proc/net/tcp6"):
        for line in open(f).readlines()[1:]:
            local, state = line.split()[1], line.split()[3]
            if state == "0A":
                up.add(int(local.split(":")[1], 16))
    return up

def tell(c):
    last = None
    try:
        while True:
            up = listening()
            if up != last:
                c.sendall((" ".join(map(str, sorted(up))) + "\n").encode())
                last = up
            time.sleep(0.05)
    except OSError:
        c.close()

def move(a, b):
    try:
        while data := a.recv(65536):
            b.sendall(data)
    except OSError:
        pass
    try:
        b.shutdown(socket.SHUT_WR)
    except OSError:
        pass

def join(c, port):
    try:
        s = socket.create_connection(("127.0.0.1", port))
    except OSError:
        return c.close()
    t = threading.Thread(target=move, args=(c, s), daemon=True)
    t.start()
    move(s, c)
    t.join()
    c.close()
    s.close()

def serve(port):
    s = socket.socket(socket.AF_VSOCK, socket.SOCK_STREAM)
    s.bind((socket.VMADDR_CID_ANY, port))
    s.listen(64)
    while True:
        c, _ = s.accept()
        threading.Thread(target=tell if port == 1 else join, args=(c,) if port == 1 else (c, port), daemon=True).start()

for p in (22, 443):
    threading.Thread(target=serve, args=(p,), daemon=True).start()
serve(1)

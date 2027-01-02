#!/usr/bin/env python3
"""The address a healing rule calls in the collector's trial: it keeps each call as one JSON line, with when it came.

  python3 -I collector-trial-listener.py ADDRESS PORT FILE
"""
import http.server
import json
import sys
import time


class Handler(http.server.BaseHTTPRequestHandler):
    def do_POST(self):
        body = self.rfile.read(int(self.headers.get("Content-Length") or 0))
        try:
            payload = json.loads(body)
        except ValueError:
            payload = None
        with open(sys.argv[3], "a", encoding="utf-8") as out:
            out.write(json.dumps({"arrived": time.time(), "signed": bool(self.headers.get("X-Beacon-Signature")), "payload": payload}) + "\n")
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(b"{}")

    def do_GET(self):
        self.send_response(200)
        self.end_headers()

    def log_message(self, *args):
        pass


http.server.ThreadingHTTPServer((sys.argv[1], int(sys.argv[2])), Handler).serve_forever()

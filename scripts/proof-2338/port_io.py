"""Private TCP fixture and authenticated chat transport for port measurements."""

import base64
import inspect
import json
import os
import shlex
import socket
import socketserver
import threading
import time

from port_stdio import probe

PYTHON = "/usr/local/share/omnipus/documents/bin/python3"
HOST = "host.docker.internal"
WORD = b"PORTREADY2338\n"

# The URL stays visible to the real network preflight. This client uses raw
# TCP, not an HTTP proxy; a successful read must come from the fixture itself.
CLIENT = ("import socket, sys, urllib.parse\n" + inspect.getsource(probe)
          + "\nu = urllib.parse.urlsplit(sys.argv[1])\nprint(probe(u.hostname, u.port))\n")


def command(port, label, executable=PYTHON, host=HOST):
    url = f"http://{host}:{int(port)}/{label}"
    return shlex.join([executable, "-I", "-c", CLIENT, url])


class Services:
    """A fixed answer and independent accepted-connection count per listener."""
    def __init__(self, ports=(5433, 443), host="0.0.0.0", word=WORD):
        self.requested, self.host, self.word = ports, host, word
        self.servers, self.threads, self.ports, self.hits = [], [], [], {}
        self.lock = threading.Lock()

    def __enter__(self):
        fixture = self
        class Handler(socketserver.BaseRequestHandler):
            def handle(self):
                port = self.server.server_address[1]
                with fixture.lock:
                    fixture.hits[port] += 1
                try:
                    self.request.sendall(fixture.word)
                except OSError:
                    return
        try:
            for port in self.requested:
                server = socketserver.TCPServer((self.host, port), Handler)
                actual = server.server_address[1]
                self.servers.append(server)
                self.ports.append(actual)
                self.hits[actual] = 0
                thread = threading.Thread(target=server.serve_forever, daemon=True)
                thread.start()
                self.threads.append(thread)
        except OSError:
            self.__exit__(None, None, None)
            raise
        return self

    def count(self, port):
        with self.lock:
            return self.hits[port]

    def __exit__(self, *args):
        for server in self.servers:
            server.shutdown()
            server.server_close()
        for thread in self.threads:
            thread.join()
        return False


class Chat:
    """Only frames needed for one real turn; no frame or credential is logged."""
    def __init__(self, port, token, send):
        self.port, self.token, self.send = port, token, send
        self.sock, self.pending = None, b""

    def __enter__(self):
        self.sock = socket.create_connection(("127.0.0.1", self.port), timeout=10)
        try:
            key = base64.b64encode(os.urandom(16)).decode("ascii")
            self.sock.sendall((f"GET /api/v1/chat/ws HTTP/1.1\r\nHost: 127.0.0.1:{self.port}\r\n"
                "Upgrade: websocket\r\nConnection: Upgrade\r\n"
                f"Sec-WebSocket-Key: {key}\r\nSec-WebSocket-Version: 13\r\n\r\n").encode("ascii"))
            buf = b""
            while b"\r\n\r\n" not in buf:
                chunk = self.sock.recv(4096)
                if not chunk or len(buf) > 65536:
                    raise OSError("chat upgrade failed")
                buf += chunk
            header, self.pending = buf.split(b"\r\n\r\n", 1)
            if b" 101 " not in header.split(b"\r\n", 1)[0]:
                raise OSError("chat upgrade failed")
            self.send(self.sock, json.dumps({"type": "auth", "token": self.token}))
            deadline = time.monotonic() + 15
            while time.monotonic() < deadline:
                frame = self.receive()
                if frame.get("type") == "session_state":
                    return self
                if frame.get("type") == "error":
                    raise OSError("chat authentication failed")
            raise OSError("chat authentication timed out")
        except (OSError, ValueError):
            self.__exit__(None, None, None)
            raise

    def take(self, size):
        while len(self.pending) < size:
            chunk = self.sock.recv(max(4096, size - len(self.pending)))
            if not chunk:
                raise OSError("chat closed")
            self.pending += chunk
        value, self.pending = self.pending[:size], self.pending[size:]
        return value

    def receive(self):
        data = bytearray()
        while True:
            head = self.take(2)
            op, size = head[0] & 15, head[1] & 127
            if size == 126:
                size = int.from_bytes(self.take(2), "big")
            elif size == 127:
                size = int.from_bytes(self.take(8), "big")
            if size > 1 << 24 or head[1] & 128:
                raise OSError("invalid chat frame")
            body = self.take(size)
            if op == 8:
                raise OSError("chat closed")
            if op in (9, 10):
                if op == 9:
                    # Server ping needs a masked client pong, not a JSON frame.
                    mask = b"\x01\x02\x03\x04"
                    self.sock.sendall(bytes([0x8a, 0x80 | size]) + mask
                        + bytes(v ^ mask[i % 4] for i, v in enumerate(body)))
                continue
            if op not in (0, 1):
                raise OSError("unexpected chat frame")
            data.extend(body)
            if len(data) > 1 << 24:
                raise OSError("chat frame too large")
            if head[0] & 128:
                value = json.loads(data)
                if not isinstance(value, dict):
                    raise ValueError("invalid chat message")
                return value

    def turn(self, session, agent, prompt, answer):
        self.send(self.sock, json.dumps({"type": "message", "session_id": session,
            "agent_id": agent, "content": prompt, "origin": {"kind": "chat", "session_id": session}}))
        deadline = time.monotonic() + 90
        while time.monotonic() < deadline:
            self.sock.settimeout(min(10, max(0.1, deadline - time.monotonic())))
            try:
                frame = self.receive()
            except socket.timeout:
                continue
            if frame.get("type") == "tool_approval_required":
                if not answer(frame):
                    return False
            if frame.get("type") == "done" and frame.get("session_id") == session:
                return True
            if frame.get("type") in ("error", "send_refused"):
                return False
        return False

    def __exit__(self, *args):
        if self.sock is not None:
            self.sock.close()
        return False

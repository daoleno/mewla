# A stand-in for the model behind a Codex Brain on the release gate (release-flows.sh BRAIN=reply): an OpenAI
# Responses API on loopback, set as Codex's custom model provider, so the release's own daemon runs a real Codex
# Brain host whose turns answer without a sign-in or a token. Every POST .../responses is answered with one
# assistant message, streamed as Codex reads it (created, item added, text delta, item done, completed). A message
# that carries "ping-<word>" is answered "pong-<word> …", so the gate knows the reply on the screen is the one to
# what it typed; anything else (Brain's own first turn) gets a reply of its own. Each reply's text is new: Codex's
# reader drops an assistant message equal to the one before it.
#   python3 -I mock-responses.py PORT LOG
import json
import re
import sys
import uuid
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PORT = int(sys.argv[1])
LOG = sys.argv[2]
PING = re.compile(r"ping-([a-z0-9]{4,32})")
# "wide-<word>": a reply with what scrolls sideways inside it (a long code line, a wide table) and enough lines to
# scroll the thread, for the gesture proof (side-swipe-proof.sh).
WIDE = re.compile(r"wide-([a-z0-9]{4,32})")


def wide_reply(word):
    code = "\n".join("step_%02d = run_the_long_command(--with-a-flag, --and-another-flag, --and-a-third-one, --until-it-runs-off-the-screen)  # %d" % (i, i) for i in range(6))
    head = "| " + " | ".join("Column %d" % i for i in range(10)) + " |"
    rule = "|" + "---|" * 10
    rows = "\n".join("| " + " | ".join("cell %d.%d" % (r, c) for c in range(10)) + " |" for r in range(4))
    lines = "\n\n".join("Line %d of a long reply about %s, so the thread has a history to read back through." % (i, word) for i in range(14))
    return "wider-%s\n\n```python\n%s\n```\n\n%s\n%s\n%s\n\n%s" % (word, code, head, rule, rows, lines)


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *args):
        pass

    def note(self, line):
        with open(LOG, "a", encoding="utf-8") as f:
            f.write(line + "\n")

    def send_json(self, body):
        data = json.dumps(body).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self):
        self.note("GET %s" % self.path)
        self.send_json({"object": "list", "data": [], "models": []})

    def do_POST(self):
        length = int(self.headers.get("Content-Length") or 0)
        raw = self.rfile.read(length) if length else b""
        if not self.path.rstrip("/").endswith("/responses"):
            self.note("POST %s (not served)" % self.path)
            self.send_response(404)
            self.send_header("Content-Length", "0")
            self.end_headers()
            return
        pings = PING.findall(raw.decode("utf-8", "replace"))
        wides = WIDE.findall(raw.decode("utf-8", "replace"))
        mid = "msg_" + uuid.uuid4().hex
        if wides and (not pings or raw.decode("utf-8", "replace").rfind("wide-") > raw.decode("utf-8", "replace").rfind("ping-")):
            text = wide_reply(wides[-1])
        elif pings:
            text = "pong-%s from the release's Brain." % pings[-1]
        else:
            text = "Brain is here (%s)." % mid[-6:]
        self.note("POST %s -> %s" % (self.path, text))
        rid = "resp_" + uuid.uuid4().hex
        item = {"type": "message", "id": mid, "role": "assistant", "status": "completed",
                "content": [{"type": "output_text", "text": text, "annotations": []}]}
        usage = {"input_tokens": 10, "input_tokens_details": {"cached_tokens": 0}, "output_tokens": 10,
                 "output_tokens_details": {"reasoning_tokens": 0}, "total_tokens": 20}
        events = [
            ("response.created", {"type": "response.created", "response": {"id": rid, "status": "in_progress"}}),
            ("response.output_item.added", {"type": "response.output_item.added", "output_index": 0,
                                            "item": dict(item, status="in_progress", content=[])}),
            ("response.output_text.delta", {"type": "response.output_text.delta", "item_id": mid, "output_index": 0,
                                            "content_index": 0, "delta": text}),
            ("response.output_item.done", {"type": "response.output_item.done", "output_index": 0, "item": item}),
            ("response.completed", {"type": "response.completed",
                                    "response": {"id": rid, "status": "completed", "output": [item], "usage": usage}}),
        ]
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Cache-Control", "no-cache")
        self.send_header("Connection", "close")
        self.end_headers()
        for name, data in events:
            self.wfile.write(("event: %s\ndata: %s\n\n" % (name, json.dumps(data))).encode())
            self.wfile.flush()
        self.close_connection = True


ThreadingHTTPServer(("127.0.0.1", PORT), Handler).serve_forever()

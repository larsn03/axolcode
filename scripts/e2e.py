#!/usr/bin/env python3
"""Drive the AxolCode TUI in a pty and assert a full round-trip works.

Usage: e2e.py [binary] [--prompt TEXT] [--expect-file PATH]
"""
import os, pty, re, select, sys, time, termios, struct, fcntl

CMD = sys.argv[1] if len(sys.argv) > 1 else "./bin/axol"
PROMPT = os.environ.get("E2E_PROMPT", "write the exact text hi axol into hello.txt")
LOG = "/tmp/axol-e2e.log"
ANSI = re.compile(r"\x1b\[[0-9;?]*[A-Za-z]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b[()][A-Za-z0-9]|\x1b[=<>]|[\x00-\x08\x0b-\x1f\x7f]")

def clean(s):
    return ANSI.sub("", s)

pid, fd = pty.fork()
if pid == 0:
    os.environ["TERM"] = "xterm-256color"
    os.execvp(CMD.split()[0], CMD.split())

fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", 36, 130, 0, 0))
attrs = termios.tcgetattr(fd)
attrs[3] &= ~(termios.ICANON | termios.ECHO | termios.ISIG | termios.IEXTEN)
attrs[6][termios.VMIN] = 1
attrs[6][termios.VTIME] = 0
termios.tcsetattr(fd, termios.TCSANOW, attrs)

logf = open(LOG, "w")
seen = []

def chunk(secs=1.0):
    """Return freshly-read bytes as a cleaned string."""
    out = []
    end = time.time() + secs
    while time.time() < end:
        r, _, _ = select.select([fd], [], [], 0.15)
        if fd in r:
            try:
                data = os.read(fd, 65536)
            except OSError:
                data = b""
            if not data:
                return "".join(out)
            text = data.decode("utf-8", "replace")
            logf.write(text); logf.flush()
            if "\x1b]11;?" in text:
                os.write(fd, b"\x1b]11;rgb:2020/2020/2020\x1b\\")
            if "\x1b[6n" in text:
                os.write(fd, b"\x1b[1;1R")
            out.append(text)
    return clean("".join(out))

def send(s):
    os.write(fd, s.encode())

results = []
def check(name, ok):
    results.append((name, ok))

def wait_until(marker, secs=60):
    end = time.time() + secs
    while time.time() < end:
        c = chunk(0.5)
        if marker in c:
            return True
    return False

in_perm = False
saw_ok = False
deadline = time.time() + 240
started = False
turn_done = False

try:
    # boot: termenv queries, then splash + idle status line
    check("splash", wait_until("gills out", 15) or wait_until("AxolCode", 5))
    # wait for the input line before typing
    wait_until("type · /help", 20)
    send(PROMPT + "\r")
    while time.time() < deadline and not turn_done:
        c = chunk(0.7)
        if "✓" in c:
            saw_ok = True
        # permission prompts appear in the live frame; answer with y
        if "permission ·" in c:
            if not in_perm:
                in_perm = True
                send("y")
        elif in_perm and "permission ·" not in c and c.strip():
            in_perm = False
        # turn finished when the idle status line reappears
        if not started and "working…" in c:
            started = True
        if started and "type · /help" in c:
            turn_done = True
    check("agent turn started", started)
    check("turn finished", turn_done)
    check("tool success shown", saw_ok or wait_until("✓ ", 3))
    send("/context\r")
    check("/context", wait_until("Context window", 5))
    send("/model\r")
    check("/model list", wait_until("Models", 5))
    send("/exit\r")
    chunk(2)
except Exception as e:
    check("exception", str(e))
finally:
    try: os.close(fd)
    except OSError: pass

print("--- checks ---")
for name, ok in results:
    print(("PASS " if ok is True else "FAIL  "), name, "" if ok is True else ok)
if os.environ.get("E2E_EXPECT_FILE"):
    f = os.environ["E2E_EXPECT_FILE"]
    ok = os.path.exists(f) and open(f).read().strip() == "hi axol"
    print(("PASS " if ok else "FAIL  "), f, "content")
print("log:", LOG)
sys.exit(0 if all(o is True for _, o in results) else 1)

import os
import pty
import select
import sys
import time

LOG_LINE_THEN_CLEAR = b"\x07\x15"


class Terminal:
    def __init__(self, command):
        self.child, self.fd = pty.fork()
        if self.child == 0:
            os.execvp(command[0], command)
        self.seen = b""

    def until(self, done):
        deadline = time.monotonic() + 20
        while not done(self.seen):
            if time.monotonic() > deadline:
                sys.exit(f"timed out; the terminal shows {self.seen[-600:]!r}")
            if select.select([self.fd], [], [], 0.05)[0]:
                chunk = os.read(self.fd, 65536)
                if b"\x1b[c" in chunk or b"\x1b[0c" in chunk:
                    os.write(self.fd, b"\x1b[?62c")
                self.seen += chunk


def logged(path):
    with open(path, encoding="utf-8") as log:
        return log.read().count("\n")


def main():
    path, *command = sys.argv[1:]
    shell = Terminal(command)
    shell.until(lambda seen: b"READY>" in seen)
    for typed in sys.stdin.read().splitlines():
        before = logged(path)
        os.write(shell.fd, typed.encode() + b"\t" + LOG_LINE_THEN_CLEAR)
        shell.until(lambda _, before=before: logged(path) > before)
    os.write(shell.fd, b"exit\n")


main()

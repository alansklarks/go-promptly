#!/usr/bin/env python3
"""Regenerate the go-promptly README screenshots.

How it works
------------
The app is spawned under a PTY sized to a 120x41 terminal and driven with
canned key bytes (enter, shift+tab, ctrl+p, "/").  A small ANSI/VT screen
emulator collects the app's output into a character-cell grid, and the grid
is rendered to a PNG with Pillow.

The output geometry matches the committed screenshots exactly: 120x41
cells, 14x29 px cells, 20 px margins -> 1720x1229 PNG, drawn with DejaVu
Sans Mono 24 px (bold face for SGR 1), black background, standard
xterm-256 palette.

Each capture waits out the app's boot (the terminal queries it sends time
out after ~5 s), feeds the scenario's keys, then waits until the screen
stops changing before taking the shot -- so the captured state is
deterministic (e.g. the footer shows the idle workspace label, never a
mid-stream spinner).  One cell may still differ between runs: the
composer's blinking text cursor is an app animation whose phase depends on
capture timing (on or off are both valid captures).

Requirements
------------
* python3 with Pillow            (pip install pillow)
* DejaVu Sans Mono + Bold TTFs  (Debian/Ubuntu: fonts-dejavu-core,
                                 Fedora: dejavu-sans-mono-fonts)
* the go toolchain, to build the app binary (override with --app)

Usage
-----
    python3 scripts/gen_screenshots.py                   # regenerate all
    python3 scripts/gen_screenshots.py landing main-chat  # regenerate some
    python3 scripts/gen_screenshots.py --out /tmp/shots  # write elsewhere
    python3 scripts/gen_screenshots.py --app ./go-promptly --boot 8
"""
import argparse
import fcntl
import glob
import os
import pty
import select
import shutil
import struct
import subprocess
import sys
import tempfile
import termios
import time
from pathlib import Path

try:
    from PIL import Image, ImageDraw, ImageFont
except ImportError:
    sys.exit("error: Pillow is required (pip install pillow)")

# --------------------------------------------------------------------------
# geometry (matches the committed screenshots)
# --------------------------------------------------------------------------
COLS, ROWS = 120, 41          # terminal grid
CW, CH = 14, 29               # cell size in px
MX = MY = 20                  # margin around the grid
IMG_W, IMG_H = 1720, 1229     # PNG size: MX*2 + COLS*CW, MY*2 + ROWS*CH

_FONT_SIZE = 24
_BASELINE = 23                # glyph baseline offset within a cell
_FONT_ROOT = "/usr/share/fonts"

# standard xterm-256 cube levels
_LEVELS = (0, 95, 135, 175, 215, 255)

# the app runs against its built-in mock backend for the screenshots
APP_ARGS = ["-mock-delay", "25ms"]

# key bytes
ENTER = b"\r"
SHIFT_TAB = b"\x1b[Z"         # xterm reverse tabulation
CTRL_P = b"\x10"              # ctrl+p arrives as DLE

DEFAULT_FG = (235, 235, 235)  # observed default foreground in the shots
DEFAULT_BG = (0, 0, 0)


def xterm256(n):
    """Standard xterm-256 palette color for index n (0-255)."""
    if n < 8:
        base = ((0, 0, 0), (170, 0, 0), (0, 170, 0), (170, 170, 0),
                (0, 0, 170), (170, 0, 170), (0, 170, 170), (170, 170, 170))
        return base[n]
    if n < 16:
        base = ((85, 85, 85), (255, 85, 85), (85, 255, 85), (255, 255, 85),
                (85, 85, 255), (255, 85, 255), (85, 255, 255), (255, 255, 255))
        return base[n - 8]
    if n < 232:
        n -= 16
        r, g, b = n // 36, (n % 36) // 6, n % 6
        return (_LEVELS[r], _LEVELS[g], _LEVELS[b])
    v = 8 + 10 * (n - 232)
    return (v, v, v)


# --------------------------------------------------------------------------
# minimal terminal screen emulator
# --------------------------------------------------------------------------
class Grid:
    """Tracks a grid of (char, fg, bg, bold) cells from terminal output."""

    def __init__(self, cols=COLS, rows=ROWS):
        self.cols, self.rows = cols, rows
        self.cells = [[(" ", None, None, False) for _ in range(cols)]
                      for _ in range(rows)]
        self.cx = self.cy = 0
        self.fg = None
        self.bg = None
        self.bold = False
        self._wrap_pending = False
        self._esc = ""          # accumulating escape sequence payload
        self._in_esc = False
        self._osc = False
        self._pending = b""     # incomplete UTF-8 tail carried between feeds

    @staticmethod
    def _utf8_tail(data):
        """Length of an incomplete UTF-8 sequence at the end of data (0 if none)."""
        i = len(data) - 1
        while i >= 0 and 0x80 <= data[i] < 0xC0:
            i -= 1
        if i < 0:
            return 0
        lead = data[i]
        if lead < 0x80:
            return 0
        if lead < 0xE0:
            need = 2
        elif lead < 0xF0:
            need = 3
        else:
            need = 4
        have = len(data) - i
        return have if have < need else 0

    def feed(self, data):
        if isinstance(data, str):
            data = data.encode("utf-8", "surrogateescape")
        # Hold back an incomplete UTF-8 sequence split across chunk boundaries.
        if self._pending:
            data = self._pending + data
            self._pending = b""
        tail = self._utf8_tail(data)
        if tail:
            self._pending = data[-tail:]
            data = data[:-tail]
        i = 0
        n = len(data)
        while i < n:
            b = data[i]
            if self._in_esc:
                i = self._feed_escape_byte(b, i)
                continue
            if b == 0x1B:
                self._in_esc = True
                self._esc = ""
                self._osc = False
                i += 1
                continue
            if b == 0x0D:      # CR
                self.cx = 0
                self._wrap_pending = False
                i += 1
                continue
            if b == 0x0A:      # LF
                self._lf()
                i += 1
                continue
            if b == 0x08:      # BS
                if self.cx > 0:
                    self.cx -= 1
                i += 1
                continue
            if b == 0x09:      # HT
                self.cx = min(self.cols - 1, (self.cx // 8 + 1) * 8)
                i += 1
                continue
            if b < 0x20 or b == 0x7F:
                i += 1
                continue
            # printable: gather the full UTF-8 rune starting at i
            j = i + 1
            while j < n and 0x80 <= data[j] < 0xC0:
                j += 1
            try:
                ch = data[i:j].decode("utf-8")
            except UnicodeDecodeError:
                ch = data[i:i + 1].decode("latin-1")
            self._put_char(ch)
            i = j
        return self

    def _put_char(self, ch):
        if self._wrap_pending:
            self._wrap_pending = False
            self.cy += 1
            self.cx = 0
            if self.cy >= self.rows:
                self.cy = self.rows - 1
        if self.cx >= self.cols:
            return  # clipped
        self.cells[self.cy][self.cx] = (ch, self.fg, self.bg, self.bold)
        self.cx += 1
        if self.cx >= self.cols:
            self._wrap_pending = True

    def _lf(self):
        self.cy += 1
        if self.cy >= self.rows:
            self.cy = self.rows - 1

    def _feed_escape_byte(self, b, i):
        if self._osc:
            if b == 0x07 or b == 0x1B:  # BEL ends OSC; ESC precedes ST
                self._osc = False
                self._in_esc = False
                i += 1
            elif b == 0x5C:  # ST (\) after ESC
                self._osc = False
                self._in_esc = False
                i += 1
            else:
                self._esc += chr(b)
                i += 1
            return i
        c = chr(b)
        if c in "@#()*+- ./0123456789:;<=>?":
            # intermediate/parameter bytes of a CSI or a 2-byte esc seq
            self._esc += c
            i += 1
            return i
        if c == "[":
            self._esc += c
            i += 1
            return i
        if c == "]":
            self._osc = True
            self._esc = ""
            i += 1
            return i
        if c == "M":
            # reverse index: move up one row (no scroll in our fixed view)
            self._in_esc = False
            self._esc = ""
            if self.cy > 0:
                self.cy -= 1
            i += 1
            return i
        if c in "c78=>":
            self._in_esc = False
            self._esc = ""
            i += 1
            return i
        # final byte of a sequence: dispatch
        self._in_esc = False
        self._dispatch(c, self._esc)
        self._esc = ""
        i += 1
        return i

    def _dispatch(self, final, params):
        # params: raw parameter string; for CSI it begins with the "["
        # introducer, which must be stripped before parsing.
        if params.startswith("["):
            params = params[1:]
        p = params.lstrip("?<>").split(";")
        try:
            nums = [int(x) for x in p if x.strip().lstrip("-").isdigit()]
        except ValueError:
            nums = []
        if final == "m":
            self._sgr(nums if nums else [0])
        elif final in ("H", "f"):
            row = nums[0] - 1 if len(nums) >= 1 and nums[0] >= 1 else 0
            col = nums[1] - 1 if len(nums) >= 2 and nums[1] >= 1 else 0
            self.cy = max(0, min(self.rows - 1, row))
            self.cx = max(0, min(self.cols - 1, col))
            self._wrap_pending = False
        elif final == "A":
            self.cy = max(0, self.cy - (nums[0] if nums else 1))
        elif final == "B":
            self.cy = min(self.rows - 1, self.cy + (nums[0] if nums else 1))
        elif final == "C":
            self.cx = min(self.cols - 1, self.cx + (nums[0] if nums else 1))
        elif final == "D":
            self.cx = max(0, self.cx - (nums[0] if nums else 1))
        elif final == "G":
            self.cx = max(0, min(self.cols - 1, (nums[0] if nums else 1) - 1))
        elif final == "J":
            self._erase_display(nums[0] if nums else 0)
        elif final == "K":
            self._erase_line(nums[0] if nums else 0)
        # everything else (h/l modes, n, etc.): ignored

    def _sgr(self, nums):
        i = 0
        while i < len(nums):
            n = nums[i]
            if n == 0:
                self.fg = self.bg = None
                self.bold = False
            elif n == 1:
                self.bold = True
            elif n == 22:
                self.bold = False
            elif n in (7, 27):
                # inverse / reverse video
                self.fg, self.bg = self.bg, self.fg
            elif n == 38 and i + 2 < len(nums) and nums[i + 1] == 5:
                self.fg = xterm256(nums[i + 2])
                i += 2
            elif n == 48 and i + 2 < len(nums) and nums[i + 1] == 5:
                self.bg = xterm256(nums[i + 2])
                i += 2
            elif n == 38 and i + 4 < len(nums) and nums[i + 1] == 2:
                self.fg = (nums[i + 2], nums[i + 3], nums[i + 4])
                i += 4
            elif n == 48 and i + 4 < len(nums) and nums[i + 1] == 2:
                self.bg = (nums[i + 2], nums[i + 3], nums[i + 4])
                i += 4
            elif 30 <= n <= 37:
                self.fg = xterm256(n - 30)  # basic foreground -> palette 0-7
            elif 40 <= n <= 47:
                self.bg = xterm256(n - 40)  # basic background -> palette 0-7
            elif n == 39:
                self.fg = None
            elif n == 49:
                self.bg = None
            elif 90 <= n <= 97:
                self.fg = xterm256(n - 90 + 8)
            elif 100 <= n <= 107:
                self.bg = xterm256(n - 100 + 8)
            i += 1

    def _erase_display(self, mode):
        blank = (" ", None, None, False)
        if mode == 0:  # cursor to end
            for x in range(self.cx, self.cols):
                self.cells[self.cy][x] = blank
            for y in range(self.cy + 1, self.rows):
                for x in range(self.cols):
                    self.cells[y][x] = blank
        elif mode == 1:  # start to cursor
            for x in range(0, self.cx + 1):
                self.cells[self.cy][x] = blank
            for y in range(0, self.cy):
                for x in range(self.cols):
                    self.cells[y][x] = blank
        elif mode in (2, 3):
            for y in range(self.rows):
                for x in range(self.cols):
                    self.cells[y][x] = blank

    def _erase_line(self, mode):
        blank = (" ", None, None, False)
        if mode == 0:
            for x in range(self.cx, self.cols):
                self.cells[self.cy][x] = blank
        elif mode == 1:
            for x in range(0, self.cx + 1):
                self.cells[self.cy][x] = blank
        elif mode == 2:
            for x in range(self.cols):
                self.cells[self.cy][x] = blank

    def text_grid(self):
        return ["".join(ch for ch, _, _, _ in row) for row in self.cells]


# --------------------------------------------------------------------------
# PTY runner
# --------------------------------------------------------------------------
def spawn_app(app, args, env=None, cols=COLS, rows=ROWS):
    """Spawn app under a PTY sized cols x rows. Returns (pid, master_fd)."""
    pid, fd = pty.fork()
    if pid == 0:
        # child
        e = dict(os.environ)
        e.update(env or {})
        e["TERM"] = "xterm-256color"
        e.pop("COLORTERM", None)
        ws = struct.pack("HHHH", rows, cols, 0, 0)
        try:
            fcntl.ioctl(0, termios.TIOCSWINSZ, ws)
        except OSError:
            pass
        try:
            os.execvpe(app, [app] + list(args), e)
        except Exception:
            os._exit(127)
    # parent: also ensure the window size is set
    ws = struct.pack("HHHH", rows, cols, 0, 0)
    try:
        fcntl.ioctl(fd, termios.TIOCSWINSZ, ws)
    except OSError:
        pass
    return pid, fd


def drain(grid, fd, timeout=0.05):
    """Read whatever is available from fd into grid."""
    ends = time.time() + timeout
    while True:
        remain = ends - time.time()
        if remain <= 0:
            break
        r, _, _ = select.select([fd], [], [], remain)
        if not r:
            break
        try:
            data = os.read(fd, 65536)
        except OSError:
            break
        if not data:
            break
        grid.feed(data)


def wait_until_quiet(grid, fd, quiet=0.6, max_wait=30.0):
    """Drain until the screen text stops changing for `quiet` seconds."""
    end = time.time() + max_wait
    last = None
    changed_at = time.time()
    while time.time() < end:
        drain(grid, fd, timeout=0.05)
        snap = grid.text_grid()
        if snap != last:
            last = snap
            changed_at = time.time()
        elif time.time() - changed_at >= quiet:
            return True
    return False


def capture(app, args, acts, boot=7.0, quiet=0.6, max_wait=30.0):
    """Run the app and capture the screens described by `acts`.

    `acts` is a list of acts; each act is a list of (delay_before, bytes)
    key payloads fed to the PTY.  After every act the capture waits until
    the screen goes quiet, so the final grid always shows a settled frame.
    """
    pid, fd = spawn_app(app, args)
    grid = Grid()
    try:
        time.sleep(boot)  # boot: the app's terminal queries time out after ~5 s
        drain(grid, fd, timeout=0.5)
        for act in acts:
            for wait, payload in act:
                if wait:
                    time.sleep(wait)
                drain(grid, fd, timeout=0.1)
                if payload:
                    os.write(fd, payload)
            wait_until_quiet(grid, fd, quiet=quiet, max_wait=max_wait)
    finally:
        try:
            os.write(fd, b"\x03")  # ctrl+c
        except OSError:
            pass
        time.sleep(0.15)
        try:
            os.close(fd)
        except OSError:
            pass
        try:
            os.waitpid(pid, os.WNOHANG)
        except ChildProcessError:
            pass
    return grid


# --------------------------------------------------------------------------
# PNG renderer
# --------------------------------------------------------------------------
_fonts = {}


def _find_font(bold):
    name = "DejaVuSansMono-Bold.ttf" if bold else "DejaVuSansMono.ttf"
    hits = sorted(glob.glob(os.path.join(_FONT_ROOT, "**", name), recursive=True))
    if not hits:
        sys.exit(f"error: {name} not found under {_FONT_ROOT} "
                 "(install the DejaVu fonts package)")
    return hits[0]


def _font(bold):
    if bold not in _fonts:
        _fonts[bold] = ImageFont.truetype(_find_font(bold), _FONT_SIZE)
    return _fonts[bold]


def render_grid(grid, path):
    """Render a Grid to a 1720x1229 README-screenshot PNG."""
    img = Image.new("RGB", (IMG_W, IMG_H), DEFAULT_BG)
    d = ImageDraw.Draw(img)
    for y in range(grid.rows):
        for x in range(grid.cols):
            ch, fg, bg, bold = grid.cells[y][x]
            px, py = MX + x * CW, MY + y * CH
            if bg is not None:
                d.rectangle([px, py, px + CW - 1, py + CH - 1], fill=bg)
            if ch and ch != " ":
                font = _font(bold)
                ascent, _ = font.getmetrics()
                d.text((px, py + _BASELINE - ascent), ch, font=font,
                       fill=fg if fg is not None else DEFAULT_FG)
    img.save(path)
    return path


# --------------------------------------------------------------------------
# scenarios
# --------------------------------------------------------------------------
# Each scenario: description, list of acts (each act = [(delay, bytes), ...])
# and a substring that must appear in the captured screen (sanity check).
SCENARIOS = {
    "landing": {
        "desc": "landing screen (banner, composer, legend, version stamp)",
        "acts": [[]],
        "expect": "shift+tab",
    },
    "main-chat": {
        "desc": "chat screen: one exchanged message with a tool call",
        "acts": [[(0.4, b"hello! what can you do?"), (0.2, ENTER)]],
        "expect": "You said",
    },
    "slash-command-menu": {
        "desc": "slash-command menu opened from the composer with /",
        "acts": [
            [(0.4, b"hello! what can you do?"), (0.2, ENTER)],  # chat first
            [(0.4, b"/")],                                        # then open the menu
        ],
        "expect": "/clear",
    },
    "command-palette": {
        "desc": "command palette opened with ctrl+p",
        "acts": [
            [(0.4, b"hello! what can you do?"), (0.2, ENTER)],  # chat first
            [(0.4, CTRL_P)],                                       # then open the palette
        ],
        "expect": "new tab",
    },
    "shift-tab-accent": {
        "desc": "chat after shift+tab switched to the coder agent (green accent)",
        "acts": [
            [(0.4, b"hello! what can you do?"), (0.2, ENTER)],  # send a message
            [(0.0, SHIFT_TAB)],                                    # switch agent once
        ],
        "expect": "You said",
    },
}


def main(argv=None):
    ap = argparse.ArgumentParser(
        description="Regenerate the go-promptly README screenshots.",
        formatter_class=argparse.RawDescriptionHelpFormatter,
        epilog="available screenshots: " + ", ".join(SCENARIOS))
    ap.add_argument("names", nargs="*",
                    help="screenshots to regenerate (default: all)")
    ap.add_argument("--out", default=None,
                    help="output directory (default: <repo>/screenshots)")
    ap.add_argument("--boot", type=float, default=7.0,
                    help="seconds to wait for the app to boot (default: 7)")
    ap.add_argument("--quiet", type=float, default=0.6,
                    help="seconds of screen stability that marks a capture "
                         "(default: 0.6)")
    ap.add_argument("--app", default=None,
                    help="use this binary instead of building from source")
    args = ap.parse_args(argv)

    repo = Path(__file__).resolve().parents[1]
    out = Path(args.out).resolve() if args.out else repo / "screenshots"
    out.mkdir(parents=True, exist_ok=True)
    names = args.names or list(SCENARIOS)
    unknown = [n for n in names if n not in SCENARIOS]
    if unknown:
        ap.error("unknown screenshot(s): " + ", ".join(unknown)
                 + " (available: " + ", ".join(SCENARIOS) + ")")

    app = args.app
    tmp = None
    if app is None:
        if not shutil.which("go"):
            sys.exit("error: the go toolchain is required to build the app "
                     "(install go, or pass --app /path/to/binary)")
        tmp = tempfile.TemporaryDirectory(prefix="go-promptly-shots-")
        app = os.path.join(tmp.name, "go-promptly")
        print("building app ...", flush=True)
        subprocess.run(["go", "build", "-o", app, "."], cwd=repo, check=True)

    os.chdir(repo)  # the app labels its workspace from its cwd (git branch)
    failures = []
    try:
        for name in names:
            sc = SCENARIOS[name]
            print(f"[{name}] {sc['desc']}", flush=True)
            grid = capture(app, APP_ARGS, sc["acts"],
                           boot=args.boot, quiet=args.quiet)
            text = "\n".join(grid.text_grid())
            if sc["expect"] not in text:
                failures.append(name)
                print(f"  ERROR: expected {sc['expect']!r} in the captured "
                      "screen -- not writing a PNG", flush=True)
                continue
            path = out / f"{name}.png"
            render_grid(grid, str(path))
            print(f"  wrote {path}", flush=True)
    finally:
        if tmp is not None:
            tmp.cleanup()
    if failures:
        sys.exit("error: sanity check failed for: " + ", ".join(failures))


if __name__ == "__main__":
    main()

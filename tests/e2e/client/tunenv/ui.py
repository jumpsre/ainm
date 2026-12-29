#!/usr/bin/env python3
"""Operates the installed desktop program in the GNOME session, as a person does.

    python3 ui.py OUT COMMAND [ARGS...]

Runs on the client test machine as the signed-in desktop user (tun.py
copies it there). It finds the program's controls in the accessibility
tree the program publishes for screen readers (AT-SPI; MyGo bridges its
native UI to ATK), by role and name, and acts on them only with simulated
mouse and keyboard input (xdotool): it never calls an accessibility
action. Every command prints one JSON line, {"ok": ...}, and exits 0, or
prints {"error": ...} and exits 1.

Commands (NAME is the accessible name; ROLE an AT-SPI role name):

  place                     waits for the window, then puts it at 64,32 in 960x690
                            (the screen is 1024x768; the program's minimum is 960x640)
  tree                      the program's nodes: role, name, box and states
  wait NAME [ROLE] [SECS]   until a node with this name (prefix "~" = contains) shows
  gone NAME [ROLE] [SECS]   until no such node shows
  present NAME [ROLE] [SECS] until such a node is in the window, in view or scrolled out of it
  show NAME [ROLE] [SECS]   until it is in view, turning the mouse wheel over the page when it is scrolled out
  click NAME [ROLE] [SECS]  as show, and enabled; then clicks its centre
  fill NAME [ROLE]          clicks the field, selects all, types stdin (never argv)
  shot NAME                 a screenshot of the whole screen, OUT/NN-NAME.png

The display, the session bus and the X authority come from the GNOME
session (gnome-shell's environment), so it works from an SSH login.
"""
from __future__ import annotations

import json
import os
import subprocess
import sys
import time
from pathlib import Path

APP = "ai-network-manager"


def session_env() -> None:
    """Takes DISPLAY, XAUTHORITY and the session bus from the user's gnome-shell."""
    uid = os.getuid()
    shell = subprocess.run(["pgrep", "-u", str(uid), "-x", "gnome-shell"], capture_output=True, text=True).stdout.split()
    if not shell:
        fail("no gnome-shell of this user runs: nobody is signed in to the desktop")
    environ = Path(f"/proc/{shell[0]}/environ").read_bytes().split(b"\0")
    found = dict(e.decode(errors="replace").split("=", 1) for e in environ if b"=" in e)
    for name in ("DISPLAY", "XAUTHORITY", "DBUS_SESSION_BUS_ADDRESS"):
        if found.get(name):
            os.environ[name] = found[name]
    os.environ.setdefault("XDG_RUNTIME_DIR", f"/run/user/{uid}")
    if not os.environ.get("DISPLAY"):
        fail("the GNOME session has no X display (a Wayland session cannot be operated with xdotool)")


def fail(message: str) -> None:
    print(json.dumps({"error": message}), flush=True)
    sys.exit(1)


def done(value) -> None:
    print(json.dumps({"ok": value}), flush=True)
    sys.exit(0)


def xdotool(*args: str, stdin: bytes | None = None) -> str:
    run = subprocess.run(["xdotool", *args], input=stdin, capture_output=True, timeout=30)
    if run.returncode != 0:
        fail(f"xdotool {args[0]}: {run.stderr.decode(errors='replace').strip()[:200]}")
    return run.stdout.decode(errors="replace").strip()


# -- the accessibility tree ----------------------------------------------------

def atspi():
    import gi

    gi.require_version("Atspi", "2.0")
    from gi.repository import Atspi

    return Atspi


STATES = ("enabled", "sensitive", "showing", "visible", "checked", "pressed", "selected", "focused", "expanded", "editable")


def nodes() -> list[dict]:
    """Every node of the program's windows, depth first."""
    Atspi = atspi()
    desktop = Atspi.get_desktop(0)
    out: list[dict] = []

    def walk(obj, depth: int) -> None:
        if obj is None or depth > 40:
            return
        try:
            role = obj.get_role_name()
            name = obj.get_name() or ""
            box = None
            if obj.get_component_iface() is not None:
                e = obj.get_extents(Atspi.CoordType.SCREEN)
                box = [e.x, e.y, e.width, e.height]
            states = obj.get_state_set()
            have = [s for s in STATES if states.contains(getattr(Atspi.StateType, s.upper()))]
            node = {"role": role, "name": name, "box": box, "states": have}
            if "editable" in have and obj.get_text_iface() is not None:
                value = Atspi.Text.get_text(obj, 0, -1) or ""
                # Never a password's text, only its length (a field may expose it).
                node["text"] = value if role != "password text" else "•" * len(value)
            out.append(node)
            for i in range(obj.get_child_count()):
                walk(obj.get_child_at_index(i), depth + 1)
        except Exception:  # noqa: BLE001 - a node that went away while it was read
            return

    for i in range(desktop.get_child_count()):
        app = desktop.get_child_at_index(i)
        if app is not None and (app.get_name() or "") == APP:
            walk(app, 0)
    return out


def matches(node: dict, name: str, role: str) -> bool:
    if role and node["role"] != role:
        return False
    if name.startswith("~"):
        return name[1:] in node["name"]
    return node["name"] == name


def visible(node: dict) -> bool:
    box = node["box"]
    return bool(box) and box[2] > 0 and box[3] > 0 and box[0] >= 0 and box[1] >= 0 and "showing" in node["states"]


def find(name: str, role: str, seconds: float, *, enabled: bool = False, editable: bool = False) -> dict:
    deadline = time.monotonic() + seconds
    last: list[dict] = []
    while True:
        last = nodes()
        for node in last:
            if matches(node, name, role) and visible(node) and (not enabled or "enabled" in node["states"] or "sensitive" in node["states"]) and (not editable or "editable" in node["states"]):
                return node
        if time.monotonic() > deadline:
            names = sorted({f"[{n['role']}] {n['name']}" for n in last if n["name"]})[:80]
            fail(f"no {'enabled ' if enabled else ''}{role or 'node'} named {name!r} within {seconds:.0f}s; the window shows: {names}")
        time.sleep(0.5)


def in_view(node: dict, frame: dict | None) -> bool:
    """Whether the node's centre is where a click reaches it: inside the window, and for the pages' content
    (right of the navigation column) below the top bar and above the lower edge, where a scrolled page is cut."""
    if not visible(node):
        return False
    if not frame or not frame["box"]:
        return True
    x, y, w, h = node["box"]
    fx, fy, fw, fh = frame["box"]
    cx, cy = x + w // 2, y + h // 2
    if not (fx <= cx < fx + fw and fy <= cy < fy + fh):
        return False
    return cx < fx + 70 or fy + 100 <= cy < fy + fh - 25


def reveal(name: str, role: str, seconds: float, *, enabled: bool = False, editable: bool = False) -> dict:
    """Like find, for a node that may be scrolled out of view: turns the mouse wheel over the page until it shows."""
    deadline = time.monotonic() + seconds
    turns = 0
    while True:
        last = nodes()
        frame = next((n for n in last if n["role"] == "frame" and n["box"]), None)
        found = [n for n in last if matches(n, name, role) and (not enabled or "enabled" in n["states"] or "sensitive" in n["states"]) and (not editable or "editable" in n["states"])]
        for node in found:
            if in_view(node, frame):
                return node
        # A node that shows outside the page's part of the window (a page that does not scroll) is taken after a few turns.
        limit = 5 if any(visible(n) for n in found) else 30
        if found and frame and turns < limit:
            fx, fy, fw, fh = frame["box"]
            box = found[0]["box"]
            # Where the node says it is tells the direction; a node that does not say: down first, then up.
            if box and box[2] > 0 and box[3] > 0 and box[1] + box[3] // 2 < fy + 100:
                button = "4"
            elif box and box[2] > 0 and box[3] > 0 and box[1] + box[3] // 2 >= fy + fh - 25:
                button = "5"
            else:
                button = "5" if turns < 10 else "4"
            activate()
            xdotool("mousemove", "--sync", str(fx + fw * 2 // 3), str(fy + fh * 3 // 5))
            xdotool("click", "--repeat", "3", "--delay", "60", button)
            turns += 1
            time.sleep(0.4)
            continue
        # Not a page that scrolls: as it shows.
        for node in found:
            if visible(node):
                return node
        if time.monotonic() > deadline:
            names = sorted({f"[{n['role']}] {n['name']}" for n in last if n["name"]})[:80]
            fail(f"no {'enabled ' if enabled else ''}{role or 'node'} named {name!r} in view within {seconds:.0f}s ({'it is in the window but not in view' if found else 'not in the window'}); the window shows: {names}")
        time.sleep(0.5)


def window() -> str:
    for _ in range(60):
        found = subprocess.run(["xdotool", "search", "--onlyvisible", "--class", f"^{APP}$"], capture_output=True, text=True).stdout.split()
        if found:
            return found[0]
        time.sleep(0.5)
    fail("the program's window did not appear within 30 s")
    return ""


def activate() -> None:
    xdotool("windowactivate", "--sync", window())


def click(node: dict) -> None:
    x, y, w, h = node["box"]
    activate()
    xdotool("mousemove", "--sync", str(x + w // 2), str(y + h // 2))
    time.sleep(0.2)
    xdotool("click", "1")
    time.sleep(0.4)


# -- commands -----------------------------------------------------------------

def main() -> None:
    if len(sys.argv) < 3:
        fail("usage: ui.py OUT COMMAND [ARGS...]")
    out, command, args = Path(sys.argv[1]), sys.argv[2], sys.argv[3:]
    session_env()
    name = args[0] if args else ""
    role = args[1] if len(args) > 1 else ""
    seconds = float(args[2]) if len(args) > 2 else 30.0

    if command == "place":
        w = window()
        state = subprocess.run(["xprop", "-id", w, "_NET_WM_STATE"], capture_output=True, text=True).stdout
        xdotool("windowactivate", "--sync", w)
        if "MAXIMIZED" in state:
            xdotool("key", "super+Down")
            time.sleep(1)
        xdotool("windowsize", w, "960", "690")
        xdotool("windowmove", w, "64", "32")
        time.sleep(1)
        frame = next((n for n in nodes() if n["role"] == "frame"), None)
        if not frame or frame["box"][0] != 64 or frame["box"][2] != 960:
            fail(f"the window was not placed: {frame}")
        done(frame["box"])
    elif command == "tree":
        done(nodes())
    elif command == "wait":
        done(find(name, role, seconds))
    elif command == "gone":
        deadline = time.monotonic() + seconds
        while any(matches(n, name, role) and visible(n) for n in nodes()):
            if time.monotonic() > deadline:
                fail(f"{role or 'node'} {name!r} still shows after {seconds:.0f}s")
            time.sleep(0.5)
        done(True)
    elif command == "present":
        deadline = time.monotonic() + seconds
        while True:
            found = [n for n in nodes() if matches(n, name, role)]
            if found:
                done(found[0])
            if time.monotonic() > deadline:
                fail(f"no {role or 'node'} named {name!r} in the window within {seconds:.0f}s")
            time.sleep(0.5)
    elif command == "show":
        done(reveal(name, role, seconds))
    elif command == "click":
        node = reveal(name, role, seconds, enabled=True)
        click(node)
        done(node)
    elif command == "fill":
        text = sys.stdin.buffer.read()
        for attempt in range(3):
            node = reveal(name, role, seconds, enabled=True, editable=True)
            click(node)
            xdotool("key", "--clearmodifiers", "ctrl+a")
            xdotool("key", "--clearmodifiers", "BackSpace")
            # The text comes from stdin, so that no password is ever on a command line.
            xdotool("type", "--clearmodifiers", "--delay", "20", "--file", "-", stdin=text)
            time.sleep(0.5)
            now = find(name, role, seconds, editable=True)
            # A field shows what was typed; the layout may have moved under the first click. A password
            # field does not expose its text (it reads as empty): there the next screen tells.
            typed = now.get("text")
            if typed is None or typed == text.decode() or (node["role"] == "password text" and len(typed) in (0, len(text.decode()))):
                done({"role": node["role"], "name": node["name"], "checked": typed is not None, "attempt": attempt + 1})
            time.sleep(1)
        fail(f"{role or 'field'} {name!r} does not hold the typed text after three attempts")
    elif command == "shot":
        out.mkdir(parents=True, exist_ok=True)
        index = len(list(out.glob("*.png"))) + 1
        path = out / f"{index:02d}-{name}.png"
        run = subprocess.run(["import", "-window", "root", str(path)], capture_output=True, timeout=30)
        if run.returncode != 0 or not path.is_file():
            fail(f"import: {run.stderr.decode(errors='replace').strip()[:200]}")
        done(path.name)
    else:
        fail(f"unknown command {command}")


if __name__ == "__main__":
    main()

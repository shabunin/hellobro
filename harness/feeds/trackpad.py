# An Apple Magic Trackpad's fingers (FAKE_SNAP_AREA=1000 for the
# pointer's small updates): one moves the pointer, to the launcher's
# Books, and its click opens them; a shell on workspace 2; two fingers
# scroll what's under the pointer, whichever way they go: the shell's
# lines that scrolled off, a program's wheel across once it asked for
# the mouse (cat shows what it's sent), the settings' list; three swiped
# right the workspace before, left the next, up the workspaces, down
# those away.
# app: hellobro
import os, sys
sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
from feedlib import *

units = lambda px: int(px / 0.66) + (8 if px > 0 else -8)   # for the pointer to go px
start(); time.sleep(4)
pad_swipe(1, units(80), 0); time.sleep(1.5)            # there it is, mid-screen
bx, by = (190, 450)                                   # Books, among the launcher's tiles
pad_swipe(1, units(bx - (W // 2 + 80)), units(by - H // 2)); time.sleep(1.5)
pad_click(); time.sleep(3)                            # a click: a tap where it points
mod(3); time.sleep(2)                                 # workspace 2: empty
mod(ENTER); time.sleep(2)
keys("2"); time.sleep(2)                              # the Kobo's shell
keys("echo hello from 2\n"); time.sleep(2)
keys("seq 1 120\n"); time.sleep(2.5)                  # more than the screen holds
pad_swipe(2, 0, 1600); time.sleep(3)                  # two fingers down over it: the lines that scrolled off, back
pad_swipe(2, 0, -600); time.sleep(3)                  # up: some of the way on
keys("\n"); time.sleep(2)                             # a key: the screen as it is
pad_swipe(2, 900, 30); time.sleep(2)                  # two fingers right: a finger dragged across, nothing here
keys("printf '\\033[?1000h\\033[?1006h'; cat -v\n"); time.sleep(2)  # a program that asks for the mouse
pad_swipe(2, -900, 30); time.sleep(3)                 # two left: its wheel, to the right
pad_swipe(2, 600, 0); time.sleep(3)                   # two right: to the left
pad_swipe(3, 900, 30); time.sleep(3)                  # three fingers right: the workspace before, the books
pad_swipe(3, -900, -30); time.sleep(3)                # left: the next, the shell
pad_swipe(3, 200, 0); time.sleep(1.5)                 # not far: nothing
pad_swipe(3, 20, -900); time.sleep(3)                 # three up: the workspaces
pad_swipe(3, 0, 900); time.sleep(2.5)                 # three down: away
gui("settings"); time.sleep(1)                        # beside the shell, or under it
pad_swipe(1, units(W * 3 // 4 - bx), units(H * 3 // 4 - by)); time.sleep(1.5)  # the pointer over its list
pad_swipe(2, 10, -1600); time.sleep(3)                # two fingers up: a finger dragged up there, the list scrolled
pad_swipe(2, 0, 800); time.sleep(3)                   # and down: back some
pad_swipe(2, 0, 90); time.sleep(1.5)                  # too short: nothing, no tap
exit_app()

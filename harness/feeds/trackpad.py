# An Apple Magic Trackpad's fingers (FAKE_SNAP_AREA=1000 for the
# pointer's small updates): one moves the pointer, to the launcher's
# Books, and its click opens them; a shell on workspace 2; two fingers
# swiped right the workspace before, left the next; three up the
# workspaces, three down those away.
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
pad_swipe(2, 900, 30); time.sleep(3)                  # two fingers right: the one before, the books
pad_swipe(2, -900, -30); time.sleep(3)                # left: the next, the shell
pad_swipe(2, 200, 0); time.sleep(1.5)                 # not far: nothing
pad_swipe(3, 20, -900); time.sleep(3)                 # three up: the workspaces
pad_swipe(3, 0, 900); time.sleep(2.5)                 # three down: away
exit_app()

# A mouse (a Bluetooth trackpad): the pointer where it's moved, its
# button a finger there (FAKE_SNAP_AREA=1000 for its small updates).
# It shows mid-screen at its first move, goes to the launcher's Books
# and clicks it (the shelf), then the button held and moved is a swipe;
# in the corner it stops; gone, the pointer goes too.
# app: hellobro
import os, sys
sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
from feedlib import *

start(); time.sleep(4)
mouse_move(40, 0); time.sleep(1.5)                    # there it is, mid-screen
bx, by = (190, 450)                                   # Books, among the launcher's tiles (portrait; landscape: the same row)
mouse_move((bx - (W // 2 + 80)) // 2, (by - H // 2) // 2); time.sleep(1.5)  # to it, in steps: 2 px a count
mouse_click(); time.sleep(3)                          # a click: a tap where it points
mouse_move(100, 150); time.sleep(1)
mouse_button(True); mouse_move(0, -120, n=20); mouse_button(False); time.sleep(2)  # held and moved: a stroke
mouse_move(3000, 3000); time.sleep(1.5)               # the corner: it stops there
mouse_gone(); time.sleep(1)                           # no mouse, no pointer
exit_app()

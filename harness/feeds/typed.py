# Typing along a line (FAKE_SNAP_AREA=300 for a letter's update): the
# letters go on screen without the cursor, each a cell of its own; the
# cursor comes once the keys have rested a second.
# app: hellobro
import os, sys
sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
from feedlib import *

start(); time.sleep(4)
keys("2"); time.sleep(3)                  # the Kobo's shell
keys("echo hello"); time.sleep(0.35)      # typed: no cursor yet
keys(" bro"); time.sleep(2.5)             # at rest: the cursor after it
keys("\n"); time.sleep(2)
exit_app()

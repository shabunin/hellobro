# A computer's mouse and keyboard here, through Deskflow's own server
# (harness/deskflow.sh runs it, and this): which computer is typed in,
# its certificate trusted on the screen, the Kobo's there; then its
# pointer comes over the edge, clicks, scrolls, types in a shell, goes
# back with Ctrl held (let up here), and comes again.
# FAKE_SNAP_AREA=1000 for the pointer's small updates.
# app: hellobro
import os, sys
sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
from feedlib import *

cmd = open(os.environ["DESK_CMD"], "w", buffering=1)
def pc(line, wait=0.5): cmd.write(line + "\n"); time.sleep(wait)
out = os.path.dirname(os.path.abspath(d))

start(); time.sleep(2)
mod(32); time.sleep(1.2); keys("which computer"); time.sleep(1); key(ENTER); time.sleep(2)  # the switcher's: the question
keys("127.0.0.1:" + os.environ["DESK_PORT"]); time.sleep(1); key(ENTER); time.sleep(5)       # on; the certificate's question
key(LEFT); key(ENTER); time.sleep(3)                  # trusted. The computer doesn't know the Kobo yet
mod(32); time.sleep(1.2); keys("which computer"); time.sleep(2); key(ESC); time.sleep(1)  # how it is, beside the command
gui("settings"); mod(KEY_F); time.sleep(1)            # and in Settings, Sharing's
for i in range(5 if land else 4): stroke([(W // 2, H - 200 - 60 * j) for j in range(16 if land else 24)]); time.sleep(0.5)
time.sleep(2)
pc("trust " + os.path.join(out, "app", "deskflow.pem"), 14)
time.sleep(2); mod(KEY_F); mod(16, shift=True); time.sleep(2)  # connected; Settings closed: the launcher
pc("at 640 400"); pc("by 900 0", 2)                   # over the right edge, and in
pc("by 300 200", 2)
pc("down Super_L", 0.05); pc("down Return", 0.05); pc("up Return", 0.05); pc("up Super_L", 2)  # Mod+Enter, from there: a launcher
pc("type 2", 4)                                       # and the Kobo's sh
pc("type echo Typed from the PC", 1); pc("down Return", 0.05); pc("up Return", 2)
pc("type ls -d /usr/share/a", 0.3)
pc("down BackSpace", 1.2); pc("up BackSpace", 1)      # held: it repeats
pc("down Control_L", 0.3); pc("by -2500 0", 2)        # back, Ctrl held
pc("up Control_L", 0.5)
pc("by 1500 0", 2)                                    # and here again: Ctrl is up
pc("type ; seq 60", 0.5); pc("down Return", 0.05); pc("up Return", 2)
for i in range(3): pc("button 4 1", 0.02); pc("button 4 0", 0.1)  # the wheel, up
time.sleep(2)
pc("by -2500 0", 2)                                   # gone: no pointer
pc("quit", 3)                                         # the server gone
exit_app()

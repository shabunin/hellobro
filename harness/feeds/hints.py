# Links by their letters (hints.go), in the browser, on harness/web, which
# the feed serves itself on WEB_PORT (8091). f: labels on the page's links;
# the first one's letter: page two; H, back. f, then Esc: the page as it
# was. F and the first: page two in a tab beside; gT, gt: the tab before,
# the next. The tab closed. F on the summary: opened where it is, as it
# leads nowhere. Y: an address copied. G, gg: the end, the start. v, the
# page as its site has it: f there, F from full screen (the tab's full
# screen too), the tab closed. Then links.html, with more links than
# letters: f and the first letter of those with two, Backspace; the keys.
# app: hellobro
import functools, http.server, os, sys, threading
here = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, here)
from feedlib import *

class Quiet(http.server.SimpleHTTPRequestHandler):
    def log_message(self, *a): pass
port = int(os.environ.get('WEB_PORT', 8091))
srv = http.server.ThreadingHTTPServer(('127.0.0.1', port), functools.partial(Quiet, directory=os.path.join(here, 'web')))
threading.Thread(target=srv.serve_forever, daemon=True).start()

start(); time.sleep(3)
gui("browser"); time.sleep(4)
keys("o127.0.0.1:%d" % port); time.sleep(1)
key(ENTER); time.sleep(8)
keys("f"); time.sleep(3); keys("s"); time.sleep(5)     # labels; the first: page two
keys("H"); time.sleep(4)
keys("f"); time.sleep(3); key(ESC); time.sleep(3)      # and off again
keys("F"); time.sleep(3); keys("s"); time.sleep(7)     # page two, in a tab
keys("gT"); time.sleep(4); keys("gt"); time.sleep(4)
mod(16, shift=True); time.sleep(4)                     # Mod+Shift+Q: the tab closed
keys("F"); time.sleep(3); keys("d"); time.sleep(5)     # the summary
keys("Y"); time.sleep(3); keys("s"); time.sleep(3)     # page two's address
keys("G"); time.sleep(3); keys("gg"); time.sleep(3)
keys("v"); time.sleep(14)                              # as the site has it
keys("f"); time.sleep(4); key(ESC); time.sleep(3)
fullscreen(); time.sleep(6)
keys("F"); time.sleep(4); keys("s"); time.sleep(12)    # in a tab, full screen
mod(16, shift=True); time.sleep(8)                     # closed: full screen still
keys("v"); time.sleep(5)
keys("o127.0.0.1:%d/links.html" % port); key(ENTER); time.sleep(6)
keys("f"); time.sleep(4); keys("s"); time.sleep(3); key(BACKSPACE); time.sleep(3); key(ESC); time.sleep(3)
keys("?"); time.sleep(4); key(ESC); time.sleep(3)
exit_app()

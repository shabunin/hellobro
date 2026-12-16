# A page as its site has it (weblook.go), on harness/web/styled.html,
# which the feed serves as the web feed does. "v" on the page: its own
# look; a screenful on; a tap on the first card's link (portrait), then
# back; "#far" by the side's link, with Tab and Enter; "/third"; zoomed in
# and out; "v": as a book, at the same place.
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
gui("browser"); time.sleep(5)
keys("o"); time.sleep(2); keys("127.0.0.1:%d/styled.html" % port); time.sleep(1)
key(ENTER); time.sleep(8)                              # as a book
keys("v"); time.sleep(15)                              # as the site has it
key(SPACE); time.sleep(8)                              # a screenful on
key(HOME); time.sleep(8)
for _ in range(6): key(TAB); time.sleep(1)             # the side's "Far below": the bar's 3, then 3
key(ENTER); time.sleep(8)
key(BACKSPACE); time.sleep(8)
keys("/summary"); time.sleep(1); key(ENTER); time.sleep(8)
keys("+"); time.sleep(12); keys("--"); time.sleep(12)
fullscreen(); time.sleep(12)
keys("v"); time.sleep(8)                               # as a book
keys("q"); time.sleep(4)
exit_app()

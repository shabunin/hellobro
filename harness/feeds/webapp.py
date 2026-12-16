# A page its scripts make (webjs.go): harness/web/app.html, served as the web
# feed does. Without them; "s": with them, the books got by fetch; "m", its
# menu too; "To do": a box ticked, a thing typed in; "Count": two more; back
# twice, as its scripts have it; :console; "v": as the site has it, and "To
# do" there.
# app: hellobro
import functools, http.server, os, sys, threading
here = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, here)
from feedlib import *

class Quiet(http.server.SimpleHTTPRequestHandler):
    def log_message(self, *a): pass
port = int(os.environ.get('WEB_PORT', 8091))
srv = http.server.ThreadingHTTPServer(('127.0.0.1', port), functools.partial(Quiet, directory=os.path.join(here, 'web')))
TODO, COUNT, BOX, FIELD, MORE, SITETODO, SITEBOX = (200, 100), (300, 100), (110, 280), (200, 360), (150, 250), (165, 100), (45, 300)
if int(sys.argv[2]) % 2:                   # a wider margin, for a book's way
    TODO, COUNT, BOX, FIELD, MORE = [(x + 40, y) for x, y in (TODO, COUNT, BOX, FIELD, MORE)]
threading.Thread(target=srv.serve_forever, daemon=True).start()

start(); time.sleep(3)
gui("browser"); time.sleep(5)
fullscreen(); time.sleep(3)
keys("o"); time.sleep(2); keys("127.0.0.1:%d/app.html" % port); time.sleep(1)
key(ENTER); time.sleep(8)                              # made by its scripts, it says
keys("s"); time.sleep(12)                              # Books
keys("m"); time.sleep(5)                               # its menu too
tap(*TODO); time.sleep(6)
tap(*BOX); time.sleep(5)                               # ticked
tap(*FIELD); time.sleep(3); keys("see it work"); time.sleep(2)
key(ENTER); time.sleep(6)                              # added
tap(*COUNT); time.sleep(6)
tap(*MORE); time.sleep(5); tap(*MORE); time.sleep(5)   # Count: 2
key(BACKSPACE); time.sleep(5); key(BACKSPACE); time.sleep(6)   # Books
keys(":console"); time.sleep(1); key(ENTER); time.sleep(4)
keys("v"); time.sleep(15)                              # as the site has it
tap(*SITETODO); time.sleep(12)
tap(*SITEBOX); time.sleep(12)                          # and back as it was
exit_app()

# The browser, on harness/web, which the feed serves itself on WEB_PORT
# (8091). Opened through the switcher: its start page; "o" and the
# address: the page, its picture a moment after; a tap on "a link to page
# two", Backspace; Tab to it, Enter, Alt+←; the summary opened by a tap;
# "m": the menus too, "m" again; a screenful on, "/code"; an address
# there's nothing at; then fullscreen, "q": the start page, the pages seen.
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
gui("browser"); time.sleep(4)                          # its start page
keys("o"); time.sleep(2); keys("127.0.0.1:%d" % port); time.sleep(1)
key(ENTER); time.sleep(8)                              # the page, its pictures
key(TAB); time.sleep(2); key(ENTER); time.sleep(5)     # its first link: page two
key(BACKSPACE); time.sleep(4)
key(TAB); key(TAB); key(TAB); time.sleep(2)            # the summary
key(ENTER); time.sleep(4)                              # open
keys("m"); time.sleep(4); keys("m"); time.sleep(4)     # the menus too, and not
key(SPACE); time.sleep(4)                              # a screenful on
keys("/fmt"); time.sleep(1); key(ENTER); time.sleep(4)
keys("o127.0.0.1:1"); key(ENTER); time.sleep(5)        # nothing there
fullscreen(); time.sleep(5)
keys("q"); time.sleep(5)                               # the start page: what was seen
exit_app()

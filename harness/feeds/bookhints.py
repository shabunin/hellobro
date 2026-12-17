# Links by their letters (hints.go) in the readers. HELLOBRO_BOOKS has an
# EPUB, whose first page links to two notes and then the next chapter
# (booknote's), and a PDF after it by name, whose first page has links to
# its other pages and the web. The EPUB: f and the first: the note in its
# box, Esc; f and the third: the next chapter, H: back; F and the third: it
# in a tab, gT, gt, the tab closed; G, H; a: the next font. The PDF: f and
# the second, H; F and the second, in a tab; side by side, f.
# app: hellobro
import os, sys
sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
from feedlib import *

def close(): mod(16, shift=True); time.sleep(4)        # Mod+Shift+Q

start(); time.sleep(3)
gui("books"); time.sleep(5)
key(ENTER); time.sleep(8)                              # the EPUB
keys("f"); time.sleep(3); keys("s"); time.sleep(4)     # a note
key(ESC); time.sleep(3)
keys("f"); time.sleep(2); keys("d"); time.sleep(5)     # the chapter
keys("H"); time.sleep(4)
keys("F"); time.sleep(2); keys("d"); time.sleep(7)     # in a tab
keys("gT"); time.sleep(4); keys("gt"); time.sleep(4)
close()
keys("G"); time.sleep(5); keys("H"); time.sleep(4)
keys("a"); time.sleep(5)
keys("q"); time.sleep(5)                               # the shelf
key(DOWN); key(ENTER); time.sleep(8)                   # the PDF
keys("f"); time.sleep(4); keys("a"); time.sleep(6)
keys("H"); time.sleep(5)
keys("F"); time.sleep(4); keys("a"); time.sleep(8)
close()
keys(":z 200"); key(ENTER); time.sleep(6)              # in screenfuls
keys("f"); time.sleep(4); key(ESC); time.sleep(3)
exit_app()

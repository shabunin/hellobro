# The computer of the deskflow feed: an Xvfb, Deskflow's own server
# (deskflow-core) on it with the Kobo to the right of it, and hands on
# its mouse and keyboard (XTest), told what to do line by line through
# DIR/cmd. harness/deskflow.sh runs it, in a sandbox of its own.
#   usage: deskpc.py DIR PORT
import os, subprocess, sys, time
from Xlib import X, XK, display
from Xlib.ext import xtest

d, port = sys.argv[1], sys.argv[2]
tls = os.path.join(os.environ["XDG_CONFIG_HOME"], "Deskflow", "tls")
os.makedirs(tls)
conf = os.path.join(os.path.dirname(tls), "Deskflow.conf")
subprocess.run(["openssl", "req", "-x509", "-nodes", "-days", "30", "-subj", "/CN=pc", "-newkey", "rsa:2048",
                "-keyout", tls + "/key", "-out", tls + "/crt"], check=True, capture_output=True)
with open(tls + "/Deskflow.pem", "w") as f:
    f.write(open(tls + "/key").read() + open(tls + "/crt").read())
with open(conf, "w") as f:
    f.write("[core]\ncomputerName=pc\nport=%s\n[log]\nlevel=DEBUG\n[security]\ntlsEnabled=true\ncheckPeerFingerprints=true\ncertificate=%s\n"
            "[server]\nexternalConfig=true\nexternalConfigFile=%s\n[computer_pc]\nname=pc\n[computer_kobo]\nname=kobo\n" % (port, tls + "/Deskflow.pem", d + "/server.conf"))
with open(d + "/server.conf", "w") as f:
    f.write("section: links\n\tpc:\n\t\tright = kobo\n\tkobo:\n\t\tleft = pc\nend\n")

def fingerprint(pem):
    out = subprocess.run(["openssl", "x509", "-in", pem, "-noout", "-fingerprint", "-sha256"], capture_output=True, text=True).stdout
    return out.strip().split("=")[1]

log = open(d + "/server.log", "w")
xv = subprocess.Popen(["Xvfb", ":97", "-screen", "0", "1280x800x24"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
time.sleep(1.5)
os.environ["DISPLAY"] = ":97"
core = subprocess.Popen(["deskflow-core", "server", "-s", conf], stdout=log, stderr=subprocess.STDOUT)
print("the server's fingerprint:", fingerprint(tls + "/Deskflow.pem"), flush=True)
dpy = display.Display(":97")

def fake(kind, detail=0, x=0, y=0):
    xtest.fake_input(dpy, kind, detail, x=x, y=y); dpy.sync()
def by(dx, dy, n=20):  # the mouse moved, in n steps
    for i in range(1, n + 1):
        xtest.fake_input(dpy, X.MotionNotify, 1, x=dx * i // n - dx * (i - 1) // n, y=dy * i // n - dy * (i - 1) // n); dpy.sync()
        time.sleep(0.01)
def code(sym): return dpy.keysym_to_keycode(XK.string_to_keysym(sym))
NAMES = {" ": "space", "-": "minus", "/": "slash", ".": "period", ";": "semicolon"}
def press(sym, down): fake(X.KeyPress if down else X.KeyRelease, code(sym))

for line in open(d + "/cmd"):
    w = line.rstrip("\n").split(" ", 1)
    a = w[1] if len(w) > 1 else ""
    print(line.rstrip("\n"), flush=True)
    if w[0] == "at": fake(X.MotionNotify, 0, *map(int, a.split()))
    elif w[0] == "by": by(*map(int, a.split()))
    elif w[0] == "button": b, v = map(int, a.split()); fake(X.ButtonPress if v else X.ButtonRelease, b)
    elif w[0] == "down": press(a, True)
    elif w[0] == "up": press(a, False)
    elif w[0] == "type":
        for ch in a:
            s = NAMES.get(ch, ch); up = ch.isupper()
            if up: press("Shift_L", True)
            press(s, True); time.sleep(0.02); press(s, False)
            if up: press("Shift_L", False)
            time.sleep(0.03)
    elif w[0] == "trust":                 # the question Deskflow's window asks, answered: the Kobo may
        fp = fingerprint(a)
        print("the Kobo's fingerprint:", fp, flush=True)
        with open(tls + "/trusted-clients", "a") as f:
            f.write("v2:sha256:%s\n" % fp.replace(":", "").lower())
    elif w[0] == "quit": break
core.terminate(); core.wait(); dpy.close(); xv.terminate()

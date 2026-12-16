#!/bin/sh
# Runs the deskflow feed with Deskflow's own server playing the computer:
# deskflow-core on an Xvfb, its mouse and keyboard moved by deskpc.py. It
# wants deskflow, Xvfb, openssl, python3-xlib and bwrap here. They run in
# a sandbox with a /tmp and a home of their own: a second deskflow-core
# takes the socket of the one you may have running from under it.
#
# usage: harness/deskflow.sh OUT [ROTA]
set -eu
H=$(cd "$(dirname "$0")" && pwd); OUT=$1; ROTA=${2:-0}
PORT=${DESK_PORT:-24899}
rm -rf "$OUT-pc" "$OUT-extra"; mkdir -p "$OUT-pc/home" "$OUT-extra"
PC=$(cd "$OUT-pc" && pwd); mkfifo "$PC/cmd"
mkdir -p "$OUT"; KOBO=$(cd "$OUT" && pwd)
bwrap --ro-bind / / --dev /dev --proc /proc --tmpfs /tmp --tmpfs /run --tmpfs "$HOME" --bind "$PC" "$PC" \
	--ro-bind "$H" "$H" --ro-bind "$(dirname "$KOBO")" "$(dirname "$KOBO")" --bind "$PC" "$PC" \
	--unshare-ipc --unshare-pid --die-with-parent --clearenv --setenv PATH /usr/bin:/bin \
	--setenv HOME "$PC/home" --setenv XDG_CONFIG_HOME "$PC/home/config" --setenv XDG_STATE_HOME "$PC/home/state" --setenv XDG_RUNTIME_DIR /run \
	python3 -I "$H/deskpc.py" "$PC" "$PORT" >"$PC/pc.log" 2>&1 &
BW=$!
trap 'kill $BW 2>/dev/null || true' EXIT
APP_EXTRA=$OUT-extra DESK_CMD=$PC/cmd DESK_PORT=$PORT TIMEOUT=${TIMEOUT:-150} SHARE_PORT=${SHARE_PORT:-2296} \
	"$H/run.sh" "$OUT" "$ROTA" deskflow
grep -i "deskflow" "$OUT/stdout.txt" || true

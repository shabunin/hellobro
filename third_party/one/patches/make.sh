#!/bin/sh
# Writes what's changed here of the modules as they're published, for the
# next version of them: patches/MODULE.patch. Files left out aren't told.
set -eu
cd "$(dirname "$0")/.."
MC=$(go env GOMODCACHE)/recursiveai.org/go
for m in onehtml@v1.6.1 oneimage@v1.1.0 onerender@v1.5.0; do
	d=${m%@*}
	diff -ruN -x go.mod -x go.sum -x NOTICE.md -x MANIFEST.tsv "$MC/$m" "$d" | awk '
		/^diff / { if (keep) printf "%s", buf; buf = ""; keep = 1 }
		/^\+\+\+ .*\t1970-01-01/ { keep = 0 } # left out
		{ sub(/\t[0-9-]* [0-9:.]* [+-][0-9]*$/, ""); buf = buf $0 "\n" }
		END { if (keep) printf "%s", buf }' | sed "s|$MC/$m|a|; s|^+++ $d|+++ b|" > "patches/$d.patch"
done
wc -l patches/*.patch

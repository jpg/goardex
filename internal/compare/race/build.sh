#!/bin/sh
# Builds the four indexes of a work directory: build.sh work-directory
set -e
W=$1
J=$W/tools/jdk/bin/java
[ -x "$J" ] || J=$W/tools/jdk/Contents/Home/bin/java
rm -rf "$W/index"
mkdir -p "$W/index" "$W/tmp"
# Legacy moves its files from here, so it has to be on the index's disk.
export TMPDIR="$W/tmp"
if [ "$(uname)" = Darwin ]; then T="/usr/bin/time -l"; else T="/usr/bin/time -v"; fi
one() {
	name=$1
	shift
	built=$($T env GOMAXPROCS=1 "$@" 2>"$W/index/$name.log")
	echo "$name: $built"
	grep -iE 'maximum resident' "$W/index/$name.log" || tail -5 "$W/index/$name.log"
	du -sk "$W/index/$name" | awk '{printf "%.0f MB\n", $1 * 1024 / 1e6}'
}
D=$W/data/docs.tsv
one goardex "$W/bin/goengines" goardex build "$D" "$W/index/goardex"
one legacy "$W/bin/goengines" legacy build "$D" "$W/index/legacy"
one tantivy "$W/target/release/race" build "$D" "$W/index/tantivy"
one lucene "$J" -Xmx6g -XX:+UseSerialGC -cp "$W/lib/*:$W/bin/java" Race build "$D" "$W/index/lucene"

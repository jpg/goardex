#!/bin/sh
# Merges coverage profiles and fails if any statement ran in none of them:
#
#	.github/coverage.sh arm64/*.cov x86-64/*.cov
#
# One machine cannot run everything, because each processor has code of its own. Go does
# not measure assembly. The tests compare it with plain Go instead.
set -eu
awk '
	/^mode:/ { next }
	/\/analysis\/internal\/snowball\/[a-z]+\// { next } # generated; TestLists compares it with whole lists of words
	{ statements[$1] = $2; runs[$1] += $3 }
	END {
		for (block in statements) {
			total += statements[block]
			if (runs[block] || !statements[block]) continue
			path = block; sub(/:.*/, "", path); sub(/^github.com\/[^\/]*\/[^\/]*\//, "", path)
			line = block; sub(/.*:/, "", line); sub(/\..*/, "", line)
			missed += statements[block]
			printf "::error file=%s,line=%s::no test runs this\n", path, line
		}
		if (!total) { print "::error::the profiles are empty"; exit 1 }
		printf "%.2f%% of %d statements ran\n", 100 * (total - missed) / total, total
		exit missed > 0
	}' "$@"

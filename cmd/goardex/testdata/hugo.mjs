// Asks Hugo's search client and goardex's the same, and compares the answers.
// TestHugo runs it. "texts" also compares titles and extracts, which goardex takes
// from what a page shows and Hugo from its front matter. index is where Hugo's index is. The words to search for follow the arguments.
import assert from 'node:assert/strict';
import { pathToFileURL } from 'node:url';

const [, , theirs, ours, server, index, texts, at, language, facet, one, two, ...words] = process.argv;
const hugo = (await import(pathToFileURL(theirs))).createSearch({ base: index });
const goardex = (await import(pathToFileURL(ours))).createSearch({ base: `${server}/api/`, language });

const kind = v => v === null ? 'null' : Array.isArray(v) ? 'array' : typeof v;
const fields = r => r && Object.fromEntries(Object.entries(r).map(([k, v]) => [k, k === 'hits' ? fields(v[0]) : kind(v)]).sort());
const sorted = counts => counts && Object.fromEntries(Object.entries(counts).sort().map(([k, v]) => [k, Object.fromEntries(Object.entries(v).sort())]));
const byAddress = (a, b) => (a.url < b.url ? -1 : 1);

// What must be the same. The order and the scores need not be.
const same = a => ({
	total: a.total,
	facets: sorted(a.facets),
	fields: fields(a.results[0]),
	results: a.results.toSorted(byAddress).map(r => [r.url, ...(texts ? [r.title, r.snippet, r.hierarchy] : []), r.facets && Object.fromEntries(Object.entries(r.facets).map(([k, v]) => [k, v.toSorted()]).sort()), r.meta]),
});

const all = 10_000, calls = {
	'every page': c => c.list({ limit: all }),
	'a list by page': c => c.list({ limit: all, groupByPage: true }),
	'no words': c => c.search(''),
	'nothing given': c => c.search(),
	'a page that is not there': c => c.search('xyzzyplugh'),
	'no words, but a filter': c => c.search('', { limit: all, filters: { [facet]: one } }),
	'either value': c => c.list({ limit: all, filters: { [facet]: [one, two] } }),
	'both values': c => c.list({ limit: all, filters: { [facet]: [[one], [two]] } }),
	'values and a list': c => c.list({ limit: all, filters: { [facet]: [[one, two], one] } }),
	'another case': c => c.list({ limit: all, filters: { [facet.toUpperCase()]: one } }),
	'an empty filter': c => c.search(words[0], { limit: all, filters: { [facet]: [], other: null } }),
	'an empty group': c => c.list({ limit: all, filters: { [facet]: [[]] } }),
	'an unknown facet': c => c.search(words[0], { filters: { nowhere: one } }),
	'an unknown value': c => c.search(words[0], { filters: { [facet]: 'nowhere' } }),
	'no results wanted': c => c.search(words[0], { limit: 0 }),
	'after the end': c => c.search(words[0], { offset: all }),
};
for (const w of words) {
	calls[`"${w}"`] = c => c.search(w, { limit: all });
	calls[`"${w}" with a filter`] = c => c.search(w, { limit: all, filters: { [facet]: one } });
	calls[`"${w}" by page`] = c => c.search(w, { limit: all, groupByPage: true });
}

let different = 0;
const check = (name, a, b) => {
	try {
		assert.deepEqual(b, a);
	} catch (e) {
		different++;
		console.log(`${language}, ${name}: ${e.message}`);
	}
};
await hugo.init();
await goardex.init();
for (const f of Object.keys(goardex)) check(`the function ${f}`, typeof hugo[f], 'function');
for (const [name, call] of Object.entries(calls)) check(name, same(await call(hugo)), same(await call(goardex)));
check('filters', sorted(await hugo.filters()), sorted(await goardex.filters()));
const pages = async c => [(await c.list({ limit: 2 })).results.length, (await c.list({ limit: 2, offset: 1 })).results.length];
check('parts of a list', await pages(hugo), await pages(goardex));
console.log(`${Object.keys(calls).length + 2} calls, ${different} different`);
process.exitCode = different ? 1 : 0;

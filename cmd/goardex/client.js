// Searches a goardex server, with the functions of Hugo 0.173's own search client.
// So a search box made for site.SearchClient can load this instead.
//
// The server is where this file came from. If you put the file somewhere else, say
// where the server is: createSearch({ base: 'https://search.example.com/api/' }).
// Add ?language=fr to the address of this file to find only pages in French, or ?site=/v1/
// to find only those of the site that begins there.

const here = new URL(import.meta.url);
const most = 100; // results that the server gives at once

export function createSearch(opts = {}) {
	let base = opts.base ?? new URL('.', here).href;
	if (base && !base.endsWith('/')) base += '/';
	const language = opts.language ?? here.searchParams.get('language');
	const site = opts.site ?? here.searchParams.get('site');

	async function ask(query, { filters, limit, offset }) {
		const params = new URLSearchParams({ limit, offset });
		if (query != null) params.set('query', query);
		if (language) params.set('language', language);
		if (site) params.set('site', site);
		if (filters) {
			params.set('filters', JSON.stringify(filters, (_, v) => (typeof v === 'number' || typeof v === 'boolean' ? `${v}` : v)));
		}
		const res = await fetch(`${base}search?${params}`);
		if (!res.ok) {
			const { error } = await res.json().catch(() => ({}));
			throw new Error(`search: ${error ?? res.status}`);
		}
		return res.json();
	}

	async function find(query, opts = {}) {
		const { filters, groupByPage } = opts;
		const limit = opts.limit ?? 20;
		const offset = opts.offset ?? 0;
		let found = [], before;
		for (;;) {
			const { index, ...answer } = await ask(query, { filters, limit: Math.min(limit - found.length, most), offset: offset + found.length });
			if (found.length && index !== before) {
				found = []; // there is a new index, which can have them in another order
				continue;
			}
			before = index;
			// goardex's own search page has marked extracts, and a live server does not.
			for (const { heading, extract, ...result } of answer.results) found.push(result);
			if (answer.results.length < most || found.length >= limit || offset + found.length >= answer.total) {
				return { ...answer, results: found.map(groupByPage ? group : record) };
			}
		}
	}

	return {
		init: async () => {}, // the server is ready
		search: (query, opts) => find(query ?? '', opts),
		list: (opts) => find(null, opts),
		filters: async () => (await ask(null, { limit: 0, offset: 0 })).facets ?? {},
	};
}

// A record is a page. goardex does not find the sections of one.
function record({ id, url, hierarchy, title, snippet, score, ...rest }) {
	return {
		id,
		pageId: id,
		url,
		pageUrl: url,
		anchor: '',
		hierarchy,
		pageCrumbs: [...hierarchy],
		localCrumbs: [],
		title,
		snippet,
		score,
		...rest, // meta and facets, if the page has them
	};
}

function group(page) {
	const { id, url, hierarchy, title, snippet, score, ...rest } = page;
	return { pageId: id, url, hierarchy, score, hits: [record(page)], ...rest };
}

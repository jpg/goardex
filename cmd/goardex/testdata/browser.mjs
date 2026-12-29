// Uses the search page as a visitor would. TestBrowsers runs it.
import assert from 'node:assert/strict';
import { writeFile } from 'node:fs/promises';
import { createRequire } from 'node:module';

const [, , playwright, engine, address, folder] = process.argv;
const browser = await createRequire(import.meta.url)(playwright)[engine].launch();
const problems = [];

async function open(path, options) {
	const page = await browser.newPage(options);
	page.setDefaultTimeout(10_000);
	// WebKit reports a request that ends because the visitor leaves, though the page catches it.
	const left = /\/api\/\w+ due to access control checks\.$/;
	page.on('pageerror', e => engine === 'webkit' && left.test(e.message) || problems.push(e.message));
	page.on('console', m => m.type() === 'error' && problems.push(m.text()));
	await page.goto(address + path);
	const see = async (selector, want) => {
		await page.waitForFunction(([s, w]) => [...document.querySelectorAll(s)].map(e => e.textContent).join('|') === w, [selector, want])
			.catch(async () => assert.equal((await page.locator(selector).allTextContents()).join('|'), want, selector));
	};
	const focused = () => page.evaluate(() => document.activeElement.id || document.activeElement.getAttribute('href'));
	return { page, see, focused };
}

try {
	const { page, see, focused } = await open('/');
	await see('#count', '4 pages in shop');
	await see('#facets button', 'Rolex 2|Omega 1|steel 2|a: <b> & "c" 1');
	assert.equal(await page.title(), 'Search shop');
	assert.equal(await focused(), 'box');

	// It answers while someone types, and marks the words.
	await page.keyboard.type('div');
	await see('#results b', 'Diver');
	await see('#count', '1 found');
	await see('#results mark', 'Diver|diving');
	assert.match(await page.textContent('#time'), /^[\d.]+ ms$/);
	assert.equal(new URL(page.url()).search, '?q=div');

	// Escape starts again. A page's words are not HTML.
	await page.keyboard.press('Escape');
	await see('#count', '4 pages in shop');
	assert.equal(new URL(page.url()).search, '');
	await page.keyboard.type('zebra');
	await see('#count', 'Nothing found');
	await page.fill('#box', 'wacth');
	await see('#count', '3 found with words like “wacth”');
	assert.equal(await page.textContent('#results mark'), 'watch');
	await page.fill('#box', 'watch -moon -"for diving"');
	await see('#results b', 'Été');
	await page.fill('#box', 'script');
	await see('#results b', '<img src=x onerror=alert(1)>');

	// Filters keep the keyboard where it is, and are in the address.
	await page.fill('#box', '');
	await page.click('button:has-text("Rolex")');
	await see('#results b', 'Diver|Moon');
	assert.equal(await focused(), 'brand:Rolex');
	assert.equal(await page.getAttribute('[id="brand:Rolex"]', 'aria-pressed'), 'true');
	await page.focus('[id="tags:steel"]');
	await page.keyboard.press('Enter');
	await see('#results b', 'Diver');
	assert.equal(await focused(), 'tags:steel');
	await page.reload();
	await see('#results b', 'Diver');
	await see('button[aria-pressed=true]', 'Rolex 1|steel 1');
	await page.keyboard.type('zebra'); // what is chosen stays, to undo it
	await see('#facets button', 'Rolex 0|steel 0');
	await page.click('button:has-text("steel")');
	await page.click('button:has-text("Rolex")');
	await see('#facets button', '');
	await page.fill('#box', '');
	await page.click('button:has-text("a: <b>")');
	await see('#results b', 'Été');
	await see('#results small', '/été/');

	// The arrows go through the results.
	await page.keyboard.press('Escape');
	const last = page.waitForResponse(r => r.url().includes('query=watch&')); // the letters before it find 3 too
	await page.keyboard.type('watch');
	await (await last).finished();
	await see('#count', '3 found');
	await page.keyboard.press('ArrowDown');
	const first = await focused();
	await page.keyboard.press('ArrowDown');
	assert.notEqual(await focused(), first);
	await page.keyboard.press('ArrowUp');
	assert.equal(await focused(), first);
	const again = page.waitForResponse(r => r.url().includes('query=watch&'));
	await page.evaluate(() => { search() }); // a late answer does not take the focus away
	await (await again).finished();
	await page.waitForTimeout(50);
	assert.equal(await focused(), first);
	await page.keyboard.press('ArrowUp');
	assert.equal(await focused(), 'box');
	await page.keyboard.press('ArrowDown');
	await page.keyboard.press('/');
	assert.equal(await focused(), 'box');

	// A page can be found as soon as it is saved, and the focus stays.
	await page.fill('#box', '');
	await see('#count', '4 pages in shop');
	await page.focus('[id="tags:steel"]');
	await writeFile(folder + '/new.html', '<title>New</title><p>A zebra watch');
	await see('#count', '5 pages in shop');
	assert.equal(await focused(), 'tags:steel');
	await page.fill('#box', 'zebra');
	await see('#results b', 'New');

	// Enter opens the first result, and going back returns to the search.
	await page.focus('#box');
	await page.keyboard.press('Enter');
	await page.waitForURL('**/new.html');
	await page.goBack();
	await see('#results b', 'New');

	// Enter waits for the answer to what someone typed.
	await page.focus('#box');
	let slow = true;
	await page.route('**/api/search?*', async route => { if (slow) await new Promise(r => setTimeout(r, 300)); await route.continue() });
	await page.fill('#box', 'moon');
	await page.keyboard.press('Enter');
	await page.waitForURL('**/moon/');
	await page.goBack();
	slow = false;

	// There can be more than fit.
	await see('#count', '1 found');
	await page.fill('#box', '');
	for (let i = 0; i < 70; i++) await writeFile(`${folder}/many${i}.html`, `<meta name="goardex:made:in" content="Bern"><title>Clock ${i}</title>`);
	await see('#count', '75 pages in shop');
	await page.fill('#box', 'clock');
	await see('#count', '70 found');
	assert.equal(await page.locator('#results li').count(), 30);
	await page.click('#more');
	await page.waitForFunction(() => document.querySelectorAll('#results li').length === 60);
	await page.click('#more');
	await page.waitForFunction(() => document.querySelectorAll('#results li').length === 70);
	assert.equal(await page.locator('#more').isVisible(), false);
	const all = await page.locator('#results a').evaluateAll(list => list.map(a => a.href));
	assert.equal(new Set(all).size, 70);
	assert.equal(await page.evaluate(() => [...document.links].indexOf(document.activeElement)), 60);

	// The name of a facet can have a colon.
	await page.click('button:has-text("Bern")');
	await see('#facets button[aria-pressed=true]', 'Bern 70');
	await see('#facets i', 'made:in');

	// It says so if goardex has stopped.
	page.removeAllListeners('console'); // a browser reports that itself
	await page.route('**/api/search?*', route => route.abort());
	await page.fill('#box', 'clocks');
	await see('#count', 'The search has stopped');
	assert.equal(await page.locator('#results li').count(), 0);

	// It fits a phone, in the dark.
	const phone = await open('/?q=watch', { viewport: { width: 320, height: 600 }, colorScheme: 'dark' });
	await phone.see('#count', '4 found');
	const [wide, dark] = await phone.page.evaluate(() => [document.documentElement.scrollWidth, getComputedStyle(document.body).backgroundColor]);
	assert.ok(wide <= 320, `${wide} pixels wide`);
	assert.equal(dark, 'rgb(23, 22, 20)');
	assert.deepEqual(problems, []);
} finally {
	await browser.close();
}

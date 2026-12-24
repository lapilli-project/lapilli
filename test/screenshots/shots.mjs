// Takes the docs' screenshots of lapilli serve from the demo ledger
// TestDemoServe serves: the overview, the noisy rules and a noisy rule's
// page, 1240×980 (the rules, 1240×1600: their filters are above the table
// on a screen of that width), and a proposal's change and backtest, 624 wide
// at twice the pixels, in English, light and dark. Run by shots.sh.
//
// BASE is where the demo is served; OUT, the directory the PNGs are
// written to.
import { chromium } from 'playwright';

const base = process.env.BASE;
const out = process.env.OUT ?? '.';
const shots = [
  ['/', 'serve-dashboard', 980],
  ['/rules?perf=noisy&weeks=4', 'serve-rules', 1600],
  ['/rules/CheckoutLatencyP99?weeks=4', 'serve-rule', 980],
];

const browser = await chromium.launch();
for (const scheme of ['light', 'dark']) {
  const context = await browser.newContext({
    viewport: { width: 1240, height: 980 }, deviceScaleFactor: 1, colorScheme: scheme,
    // The pebbles fall when the overview loads: with less motion asked for
    // they are where they land, and so is each shot.
    reducedMotion: 'reduce',
    locale: 'en-US', timezoneId: 'UTC', extraHTTPHeaders: { 'Accept-Language': 'en' },
  });
  const page = await context.newPage();
  for (const [path, name, height] of shots) {
    await page.setViewportSize({ width: 1240, height });
    const res = await page.goto(base + path, { waitUntil: 'networkidle' });
    if (!res.ok()) {
      throw new Error(`${path}: ${res.status()}`);
    }
    await page.evaluate(() => document.fonts.ready);
    const file = `${out}/${name}${scheme === 'dark' ? '-dark' : ''}.png`;
    await page.screenshot({ path: file });
    console.log(file);
  }
  await context.close();

  const narrow = await browser.newContext({
    viewport: { width: 640, height: 980 }, deviceScaleFactor: 2, colorScheme: scheme, reducedMotion: 'reduce',
    locale: 'en-US', timezoneId: 'UTC', extraHTTPHeaders: { 'Accept-Language': 'en' },
  });
  const proposal = await narrow.newPage();
  const res = await proposal.goto(`${base}/proposals/1`, { waitUntil: 'networkidle' });
  if (!res.ok()) {
    throw new Error(`/proposals/1: ${res.status()}`);
  }
  await proposal.evaluate(() => document.fonts.ready);
  const change = await proposal.locator('#change').boundingBox();
  const backtest = await proposal.locator('#backtest').boundingBox();
  const file = `${out}/serve-proposal${scheme === 'dark' ? '-dark' : ''}.png`;
  await proposal.screenshot({ path: file, fullPage: true,
    clip: { x: 8, y: change.y - 8, width: 624, height: Math.round(backtest.y + backtest.height - change.y) + 16 } });
  console.log(file);
  await narrow.close();
}
await browser.close();

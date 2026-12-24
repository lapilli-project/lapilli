// Checks every page lapilli serve gives TestA11yServe with axe-core, against
// WCAG 2.2 AA, in each language, in light and in dark; that no page
// scrolls sideways at 320 CSS px (WCAG 1.4.10); that the rules list's
// table, with rules named as long as a real set's (longNamed), and the
// overview's table of the weeks fit their boxes on a laptop's screen, 1280
// CSS px and wider, and the rules list's "What to do next" has room for its
// words from 960 (next-col); that a checkbox is on the line of its words, at 320,
// 1280, 1440 and 1920 CSS px; and that a disabled field looks it, in light
// and in dark; that on a phone (390 by 844) the page's title is within 160
// CSS px of the top (fold-390), and every control to press is 24 CSS px each
// way (target-24, WCAG 2.5.8); and that at 320 by 844 the bar's team and
// period share one row, the period shown, and "All teams" not cut
// (bar-row-320); and that a heat map's row under the pointer keeps every
// week's shade (heat-hover), and any other table's row its bar (row-bar); and that a list that opens is over the page and
// inside the window (layers). Run by axe.sh.
//
// BASE is where the pages are served. Prints the violations by rule, and
// writes them all as JSON to OUT when it is set. Exits 1 when there are any.
import { writeFileSync } from 'node:fs';
import * as axe from '@axe-core/playwright';
import { chromium } from 'playwright';

const AxeBuilder = axe.AxeBuilder ?? axe.default?.default ?? axe.default;
const base = process.env.BASE;
const langs = ['en', 'es', 'ja', 'ko'];
const schemes = ['light', 'dark'];
const tags = ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'];

const paths = (await (await fetch(`${base}/a11y-paths`)).text()).trim().split('\n');
const browser = await chromium.launch();
const found = []; // one per rule, page, language and scheme

// The overview's parts behind More are closed until asked for; they are
// measured open, and wholly: what is still unfolding is cut short, and its
// controls measure less than they are.
const openMore = (page) => page.evaluate(() => {
  const still = new CSSStyleSheet();
  still.replaceSync('details::details-content { transition: none !important; }');
  document.adoptedStyleSheets.push(still);
  document.querySelectorAll('.deeper > details').forEach((d) => { d.open = true; });
});

async function check(lang, scheme) {
  const context = await browser.newContext({ colorScheme: scheme, extraHTTPHeaders: { 'Accept-Language': lang } });
  const page = await context.newPage();
  for (const path of paths) {
    await page.goto(base + path);
    await openMore(page);
    const { violations } = await new AxeBuilder({ page }).withTags(tags).analyze();
    for (const v of violations) {
      found.push({ rule: v.id, impact: v.impact, path, lang, scheme, nodes: v.nodes.length,
        targets: v.nodes.slice(0, 3).map((n) => n.target.join(' ')), help: v.help });
    }
    // A disabled field is drawn as a disabled button is, whatever rule
    // is more specific: dim words on the panel, a dashed edge.
    const plain = await page.evaluate(() => {
      const probe = document.createElement('div');
      probe.style.color = 'var(--dim)';
      probe.style.backgroundColor = 'var(--panel)';
      document.body.append(probe);
      const { color, backgroundColor } = getComputedStyle(probe);
      probe.remove();
      return [...document.querySelectorAll('input:disabled, select:disabled, textarea:disabled')]
        .filter((x) => x.offsetParent && !['checkbox', 'radio', 'hidden'].includes(x.type))
        .filter((x) => {
          const s = getComputedStyle(x);
          return s.borderTopStyle !== 'dashed' || s.backgroundColor !== backgroundColor || s.color !== color;
        })
        .map((x) => x.name || x.id || x.tagName);
    });
    if (plain.length) {
      found.push({ rule: 'disabled-look', impact: 'moderate', path, lang, scheme, nodes: plain.length, targets: plain.slice(0, 3),
        help: 'A disabled field is drawn as one to fill' });
    }
  }
  await context.close();
}

// reflow is what scrolls sideways at 320 CSS px, a page at a time.
async function reflow(lang) {
  const context = await browser.newContext({ viewport: { width: 320, height: 640 }, extraHTTPHeaders: { 'Accept-Language': lang } });
  const page = await context.newPage();
  for (const path of paths) {
    await page.goto(base + path);
    await openMore(page);
    const wide = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
    if (wide > 0) {
      found.push({ rule: 'reflow-320', impact: 'serious', path, lang, scheme: 'light', nodes: 1, targets: [`${wide}px too wide`],
        help: 'The page scrolls sideways at 320 CSS px' });
    }
  }
  await context.close();
}

// fits are the tables that fit the box they scroll in on a laptop's
// screen and wider: the rules list's (at 1280 and 1440 CSS px the page is
// the table's, at 1600 and 1920 the facets are beside it), and the
// overview's table of the weeks. Narrower, or zoomed in, a table scrolls
// in its box, as a wide table may.
const fits = [
  { pages: (p) => p === '/rules' || p.startsWith('/rules?'), boxes: '.rules-main .scroll', what: 'The rules table' },
  { pages: (p) => p === '/' || p.startsWith('/?'), boxes: '.scroll[aria-labelledby="by-week"]', what: 'The overview\'s table of the weeks' },
];

// fit is a table of fits wider than its box, at the widths of a laptop's
// screen and wider.
async function fit(lang) {
  for (const width of [960, 1024, 1200, 1280, 1440, 1600, 1920]) {
    const context = await browser.newContext({ viewport: { width, height: 900 }, extraHTTPHeaders: { 'Accept-Language': lang } });
    const page = await context.newPage();
    for (const f of fits) {
      for (const path of paths.filter(f.pages)) {
        await page.goto(base + path);
        await openMore(page);
        // The overview's weeks fold is closed until asked for; its table is measured open.
        await page.evaluate(() => document.querySelectorAll('details.weeks-fold').forEach((d) => { d.open = true; }));
        const over = await page.evaluate((sel) => [...document.querySelectorAll(sel)]
          .filter((box) => box.offsetParent && box.querySelector('table'))
          .map((box) => box.querySelector('table').scrollWidth - box.clientWidth)
          .filter((x) => x > 0), f.boxes);
        if (width >= 1280 && over.length) {
          found.push({ rule: 'table-fit', impact: 'serious', path, lang, scheme: `${width}px`, nodes: over.length,
            targets: over.map((x) => `${x}px wider than its box`), help: `${f.what} is wider than its box on a laptop's screen` });
        }
        // From 960 px, where the sidebar comes beside the list. The plain list
        // has the column: finding none there is a finding too.
        const nexts = await page.evaluate(() => [...document.querySelectorAll('.panel table.rules-list th.next')]
          .filter((th) => th.getClientRects().length).map((th) => Math.round(th.getBoundingClientRect().width)));
        const next = nexts.filter((w) => w < 120).map((w) => `${w}px wide`);
        if (path === '/rules' && !nexts.length) {
          next.push('the list has no such column');
        }
        if (next.length) {
          found.push({ rule: 'next-col', impact: 'moderate', path, lang, scheme: `${width}px`, nodes: next.length,
            targets: next, help: 'The rules list\'s "What to do next" is narrower than 120px, and its words break' });
        }
      }
    }
    await context.close();
  }
}

// boxed is what has a checkbox apart from its words: a label holding one
// draws it on the line of its words, before them (the stylesheet's
// label:has(> input[type=checkbox])), at a phone's width and a laptop's
// and wider. As a field's label it stood on a line of its own, centred.
async function boxed(lang) {
  for (const width of [320, 1280, 1440, 1920]) {
    const context = await browser.newContext({ viewport: { width, height: 900 }, extraHTTPHeaders: { 'Accept-Language': lang } });
    const page = await context.newPage();
    for (const path of paths) {
      await page.goto(base + path);
      const apart = await page.evaluate(() => [...document.querySelectorAll('label')]
        .filter((l) => l.offsetParent && l.querySelector(':scope > input[type=checkbox]'))
        .filter((l) => {
          const box = l.querySelector(':scope > input[type=checkbox]').getBoundingClientRect();
          const words = [...l.childNodes].filter((n) => n.nodeName !== 'INPUT' && n.textContent.trim());
          if (!words.length) {
            return false;
          }
          const r = document.createRange();
          r.setStartBefore(words[0]);
          r.setEndAfter(words[words.length - 1]);
          const first = [...r.getClientRects()].find((x) => x.width > 0);
          return !first || box.right > first.left + 1 || box.bottom <= first.top || box.top >= first.bottom;
        })
        .map((l) => l.textContent.trim().slice(0, 40)));
      if (apart.length) {
        found.push({ rule: 'checkbox-line', impact: 'moderate', path, lang, scheme: `${width}px`, nodes: apart.length,
          targets: apart, help: 'A checkbox stands apart from its words' });
      }
    }
    await context.close();
  }
}

// phone is the full axe rule set on a phone (390 by 844), where a table
// scrolls in its box and the box has to be reached by a keyboard.
async function phone(lang) {
  const context = await browser.newContext({ viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true, colorScheme: 'light', extraHTTPHeaders: { 'Accept-Language': lang } });
  const page = await context.newPage();
  for (const path of paths) {
    await page.goto(base + path);
    const { violations } = await new AxeBuilder({ page }).withTags(tags).analyze();
    for (const v of violations) {
      found.push({ rule: v.id, impact: v.impact, path, lang, scheme: '390px', nodes: v.nodes.length,
        targets: v.nodes.slice(0, 3).map((n) => n.target.join(' ')), help: v.help });
    }
  }
  await context.close();
}

// fold is the page's title in the first screen of a phone: its header is
// one row, not a stack that leaves a screen of controls before the page.
async function fold(lang) {
  const context = await browser.newContext({ viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true, extraHTTPHeaders: { 'Accept-Language': lang } });
  const page = await context.newPage();
  for (const path of paths) {
    await page.goto(base + path);
    // A notice of the page's own before the title (an agent's proposal) is
    // what the page has to say first: it isn't counted. The frame's are:
    // on a phone they are one chip in the header's row, and what the server
    // is doing is a row or beside the breadcrumb.
    const top = await page.evaluate(() => {
      const h1 = document.querySelector('main h1');
      const notices = [...document.querySelectorAll('main .notice')]
        .filter((n) => h1.compareDocumentPosition(n) & Node.DOCUMENT_POSITION_PRECEDING && !n.closest('.statuses, .statuses-fold'));
      return h1.getBoundingClientRect().top - notices.reduce((a, n) => a + n.getBoundingClientRect().height, 0);
    });
    if (top > 160) {
      found.push({ rule: 'fold-390', impact: 'moderate', path, lang, scheme: 'light', nodes: 1, targets: [`the title is ${Math.round(top)}px down`],
        help: 'The page\'s title is below the first 160 CSS px of a phone\'s screen' });
    }
  }
  await context.close();
}

// barRow is the bar under the breadcrumb on the narrowest phone: what it
// holds is on one row, a period it has is shown (as its links or as a
// picker), and the team's name, where no team is chosen in the URL ("All
// teams" for the pages' reader), is whole, not cut to a few letters.
async function barRow(lang) {
  const context = await browser.newContext({ viewport: { width: 320, height: 844 }, isMobile: true, hasTouch: true, extraHTTPHeaders: { 'Accept-Language': lang } });
  const page = await context.newPage();
  for (const path of paths) {
    await page.goto(base + path);
    const bad = await page.evaluate((hasTeam) => {
      const ctx = document.querySelector('.bar .ctx');
      if (!ctx || ctx.getBoundingClientRect().width === 0) return [];
      const out = [];
      const vis = [...ctx.children].filter((e) => { const r = e.getBoundingClientRect(); return r.width > 1 && r.height > 1; });
      const rows = new Set(vis.map((e) => Math.round(e.getBoundingClientRect().top)));
      if (rows.size > 1) out.push(`the bar's team and period are on ${rows.size} rows`);
      if (ctx.querySelector('ul.seg') && !vis.some((e) => e.matches('ul.seg, details.picker.period'))) out.push('the bar\'s period is not shown');
      const picked = ctx.querySelector('details.picker:not(.period) .picked');
      if (!hasTeam && picked && picked.scrollWidth > picked.clientWidth + 1) out.push(`the team "${picked.textContent}" is cut to ${picked.clientWidth}px`);
      return out;
    }, /[?&]team=/.test(path));
    for (const b of bad) {
      found.push({ rule: 'bar-row-320', impact: 'moderate', path, lang, scheme: 'light', nodes: 1, targets: [b],
        help: 'On a phone 320 CSS px wide the bar\'s team and period are on one row, the period shown and "All teams" whole' });
    }
  }
  await context.close();
}

// targets are the controls to press on a phone, each 24 CSS px both ways
// (WCAG 2.5.8). A box to check is 20 px: it is a target by the spacing
// exception only, so it has no other control within the 24 px circle round
// its centre, or its label is the target.
async function targets(lang) {
  const context = await browser.newContext({ viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true, extraHTTPHeaders: { 'Accept-Language': lang } });
  const page = await context.newPage();
  for (const path of paths) {
    await page.goto(base + path);
    const measure = () => page.evaluate(() => {
      const sel = 'button, a.button, summary, input:not([type=hidden]), select, ul.seg a, .nav-menu a, .menu-end a, a.chip, a.find-link';
      const seen = [...document.querySelectorAll(sel)].filter((e) => {
        const s = getComputedStyle(e);
        const b = e.getBoundingClientRect();
        return s.visibility !== 'hidden' && s.display !== 'none' && b.width > 0 && b.height > 0 && getComputedStyle(e).display !== 'inline'
          && e.getBoundingClientRect().width > 1 && !e.closest('details:not([open]) > :not(summary)');
      });
      const out = [];
      for (const e of seen) {
        const b = e.getBoundingClientRect();
        const label = e.closest('label');
        if (e.matches('input[type=checkbox], input[type=radio]')) {
          const l = label ? label.getBoundingClientRect() : b;
          if (Math.min(l.width, l.height) >= 24) {
            continue;
          }
          const cx = b.left + b.width / 2, cy = b.top + b.height / 2;
          const near = seen.some((o) => o !== e && (() => {
            const r = o.getBoundingClientRect();
            const dx = Math.max(r.left - cx, 0, cx - r.right), dy = Math.max(r.top - cy, 0, cy - r.bottom);
            return Math.hypot(dx, dy) < 12;
          })());
          if (!near) {
            continue;
          }
        }
        if (Math.min(b.width, b.height) < 24) {
          out.push(`${e.tagName.toLowerCase()} ${(e.textContent || e.getAttribute('aria-label') || e.name || '').trim().replace(/\s+/g, ' ').slice(0, 30)} ${Math.round(b.width)}x${Math.round(b.height)}`);
        }
      }
      return out;
    });
    // Once as the page is, once with the menu open, which holds links of its own.
    const small = await measure();
    await page.click('details.menu > summary');
    small.push(...await measure());
    if (small.length) {
      found.push({ rule: 'target-24', impact: 'serious', path, lang, scheme: 'light', nodes: small.length, targets: small.slice(0, 5),
        help: 'A control to press is under 24 CSS px a side on a phone' });
    }
  }
  await context.close();
}

// layers is every list and panel that opens over the page (a picker, the
// menu, the notices): opened, a team's name in it long, it is inside the window's width and nothing of
// the page is drawn over it, at a grid of points on it. An element with a
// view-transition-name is a stacking context, so a z-index inside it says
// nothing of what is outside. The rows of quick filters, too: one under
// another, their choices start on one line.
async function layers(lang) {
  for (const [width, height] of [[1280, 900], [390, 844]]) {
    const context = await browser.newContext({ viewport: { width, height }, extraHTTPHeaders: { 'Accept-Language': lang } });
    const page = await context.newPage();
    for (const path of paths) {
      await page.goto(base + path);
      const bad = await page.evaluate(() => {
        const out = [];
        // A team's name as long as a real one's can be.
        const team = document.querySelector('.bar details.picker:not(.period) li:last-child a');
        if (team) team.textContent = 'payments and checkout platform reliability engineering, Asia Pacific';
        for (const d of document.querySelectorAll('details.picker, details.menu, details.statuses-fold')) {
          if (!d.getClientRects().length) continue;
          d.open = true;
          d.querySelectorAll('details').forEach((x) => { x.open = true; });
          const panel = d.querySelector(':scope > :not(summary)');
          panel.getAnimations().forEach((a) => a.finish());
          const r = panel.getBoundingClientRect();
          if (r.left < 0 || r.right > document.documentElement.clientWidth + 1) out.push(`${d.className}: from ${Math.round(r.left)} to ${Math.round(r.right)}px`);
          const over = new Set();
          for (let i = 1; i < 20; i++) {
            for (let j = 1; j < 20; j++) {
              const e = document.elementFromPoint(r.left + r.width * i / 20, r.top + r.height * j / 20);
              if (e && !panel.contains(e)) over.add(`${e.tagName.toLowerCase()}.${e.getAttribute('class') ?? ''}`);
            }
          }
          if (over.size) out.push(`${d.className}: under ${[...over].slice(0, 3).join(', ')}`);
          d.open = false;
        }
        // Rows one under the other; two beside each other are one row.
        const rows = new Map();
        for (const u of document.querySelectorAll('.instant:has(+ .instant) > ul, .instant + .instant > ul')) {
          const { left, top } = u.getBoundingClientRect();
          rows.set(Math.round(top), Math.min(rows.get(Math.round(top)) ?? Infinity, Math.round(left)));
        }
        const starts = new Set(rows.values());
        if (starts.size > 1) out.push(`the quick filters start at ${[...starts].join(', ')}px`);
        return out;
      });
      if (bad.length) {
        found.push({ rule: 'layers', impact: 'serious', path, lang, scheme: `${width}px`, nodes: bad.length, targets: bad.slice(0, 3),
          help: 'A list that opens is over the page and inside the window, and rows of quick filters share a left edge' });
      }
    }
    await context.close();
  }
}

// heatHover is a row of a heat map (table.heat) under the pointer: every week
// of it (td.hc) keeps the colour it has with the pointer elsewhere, so the
// row is followed without losing its shades or its numbers. On a laptop's
// screen in light and in dark, and on a phone.
async function heatHover(lang) {
  for (const [scheme, width, height, mobile] of [['light', 1440, 900, false], ['dark', 1440, 900, false], ['light', 390, 844, true]]) {
    const context = await browser.newContext({ viewport: { width, height }, isMobile: mobile, hasTouch: mobile, colorScheme: scheme, extraHTTPHeaders: { 'Accept-Language': lang } });
    const page = await context.newPage();
    for (const path of paths) {
      await page.goto(base + path);
      await openMore(page);
      // A split diff's removed and added cells keep their wash under the
      // pointer, as a heat map's cells keep their shades.
      const split = page.locator('table.diff-split tbody tr:has(td.del, td.ins)').first();
      if (await split.count()) {
        const washes = () => split.evaluate((tr) => [...tr.querySelectorAll('td.del, td.ins')].map((td) => getComputedStyle(td).backgroundColor));
        await split.scrollIntoViewIfNeeded();
        await page.mouse.move(0, 0);
        const was = await washes();
        await split.locator('td').first().hover();
        const now = await washes();
        const lost = was.map((c, i) => [c, now[i], i]).filter(([a, b]) => a !== b).map(([a, b, i]) => `cell ${i + 1}: ${a} became ${b}`);
        if (lost.length) {
          found.push({ rule: 'diff-hover', impact: 'moderate', path, lang, scheme: `${width}px ${scheme}`, nodes: lost.length,
            targets: lost.slice(0, 3), help: 'A split diff\'s removed and added cells under the pointer keep their colours' });
        }
      }
      // A row under the pointer has its bar, whatever ground it is given
      // (docs/design/pointer.md); a phone has no pointer.
      const barred = page.locator('.scroll:not(.panel) > table:not(.heat, .timeline, .look-table, .diff-split) > tbody > tr:has(> :first-child:not([colspan])):visible').first();
      if (!mobile && await barred.count()) {
        await barred.hover();
        const image = await barred.evaluate((tr) => getComputedStyle(tr.firstElementChild).backgroundImage);
        if (image === 'none') {
          found.push({ rule: 'row-bar', impact: 'moderate', path, lang, scheme: `${width}px ${scheme}`, nodes: 1,
            targets: [await barred.evaluate((tr) => tr.textContent.trim().slice(0, 40))], help: 'A table\'s row under the pointer has no bar at its start' });
        }
      }
      const rows = await page.locator('table.heat tbody tr').count();
      if (!rows) {
        continue;
      }
      const shades = () => page.evaluate((i) => [...document.querySelectorAll('table.heat tbody tr')[i].querySelectorAll('td.hc')]
        .map((td) => getComputedStyle(td).backgroundColor), 0);
      const row = page.locator('table.heat tbody tr').first();
      await row.scrollIntoViewIfNeeded();
      await page.mouse.move(0, 0);
      const before = await shades();
      // On the row's last cell: the pointer is on the row, not on its name,
      // which a name's own hover could answer for.
      await row.locator('td.hc:visible').last().hover();
      const during = await shades();
      const lost = before.map((c, i) => [c, during[i], i]).filter(([a, b]) => a !== b).map(([a, b, i]) => `week ${i + 1}: ${a} became ${b}`);
      if (!before.length || lost.length) {
        found.push({ rule: 'heat-hover', impact: 'moderate', path, lang, scheme: `${width}px ${scheme}`, nodes: lost.length || 1,
          targets: lost.length ? lost.slice(0, 3) : ['the row has no week cells'], help: 'A heat map\'s row under the pointer keeps each week\'s shade' });
      }
    }
    await context.close();
  }
}

await Promise.all(langs.flatMap((l) => [...schemes.map((s) => check(l, s)), reflow(l), fit(l), heatHover(l), layers(l), boxed(l), fold(l), barRow(l), targets(l), ...(l === 'en' || l === 'ko' ? [phone(l)] : [])]));
await browser.close();

const rules = new Map();
for (const f of found) {
  const r = rules.get(f.rule) ?? { impact: f.impact, nodes: 0, pages: new Set(), runs: 0, help: f.help, example: f };
  r.nodes += f.nodes;
  r.runs += 1;
  r.pages.add(f.path);
  rules.set(f.rule, r);
}
console.log(`${paths.length} pages, ${langs.length} languages, ${schemes.join(' and ')}: ${found.length} violations`);
for (const [id, r] of [...rules].sort((a, b) => b[1].nodes - a[1].nodes)) {
  console.log(`${id}\t${r.impact}\t${r.nodes} nodes in ${r.runs} page runs\t${[...r.pages].join(' ')}`);
  console.log(`\t${r.help}; e.g. ${r.example.lang} ${r.example.scheme} ${r.example.path}: ${r.example.targets.join(' | ')}`);
}
if (process.env.OUT) {
  writeFileSync(process.env.OUT, JSON.stringify(found, null, 1));
}
process.exitCode = found.length ? 1 : 0;

// Captures the panel of the end-to-end stack, with a week of demo backups.
//
//   KEEP_RUNNING=1 sh e2e/run.sh
//   node .github/screenshots/capture.mjs /tmp/shots
//   docker compose -f e2e/compose.yaml down -v
//
// Needs Playwright installed where you run it. Frame the result with actuallyreadme.
import { execFileSync } from 'node:child_process';
import { randomBytes } from 'node:crypto';
import { mkdirSync, writeFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const { chromium } = createRequire(join(process.cwd(), 'noop.js'))('playwright');
const out = resolve(process.argv[2]);
const compose = join(dirname(fileURLToPath(import.meta.url)), '../../e2e/compose.yaml');
const run = (script) =>
    execFileSync('docker', ['compose', '-f', compose, 'exec', '-T', 'backup', 'sh', '-ec', script], {
        env: { ...process.env, MSYS_NO_PATHCONV: '1' },
    });

// Filler archives from earlier nights, so the list shows normal sizes.
run('rm -f /data/backups/*');
for (let day = 4; day >= 1; day--) {
    const date = new Date(Date.now() - day * 86400e3).toISOString().slice(0, 10).replaceAll('-', '');
    run(`head -c ${148_000_000 - day * 1_700_000} /dev/zero > /data/backups/penpot-${date}T080000Z.tar.gz.age`);
}

// Random bytes, because they do not compress.
writeFileSync(join(dirname(compose), 'tmp/assets/ab/demo'), randomBytes(147_000_000));

mkdirSync(out, { recursive: true });
const browser = await chromium.launch();
let ran = false;
for (const theme of ['light', 'dark']) {
    const page = await browser.newPage({ viewport: { width: 720, height: 600 }, deviceScaleFactor: 4, colorScheme: theme });
    await page.goto(`http://localhost:18090/?theme=${theme}`);
    await page.fill('#password', 'e2e panel password');
    await page.click('#sign-in button');
    await page.waitForSelector('#items li');
    if (!ran) {
        await page.fill('#message', 'Before the checkout redesign');
        await page.click('#action');
        await page.waitForSelector('#state .ok', { timeout: 60000 });
        ran = true;
    }
    await page.waitForSelector('#state .ok');
    await page.evaluate(() => document.fonts.ready);
    await page.screenshot({ path: join(out, `panel-${theme}.png`), animations: 'disabled', caret: 'hide' });
    await page.close();
}
await browser.close();

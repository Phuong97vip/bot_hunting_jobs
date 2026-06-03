/**
 * LinkedIn Job Scraper - Guest Mode (Public Search)
 *
 * Navigates directly to the public LinkedIn Jobs guest search URL,
 * scrapes the job card list, then clicks each card to reveal the
 * side-pane detail and expand the full job description.
 *
 * No login / cookies required.
 */

const {
    randomDelay,
    mouseJiggle,
    applyStealthSettings
} = require('./lib/stealth');
const { calculateMatchScore } = require('./lib/filters');

// Public guest search: Golang jobs in Ho Chi Minh City, 25km. No f_E filter so all levels can reach Groq.
const JOB_SEARCH_URL =
    'https://www.linkedin.com/jobs/search?keywords=Golang&location=Ho%20Chi%20Minh%20City' +
    '&geoId=102267004&distance=25&f_TPR=&position=1&pageNum=0';

const MAX_JOBS_TO_PROCESS = 15;

/**
 * Extract the canonical job URL from a card element, stripping tracking params.
 * @param {import('playwright').Locator} card
 * @returns {Promise<string>}
 */
async function extractCardURL(card) {
    const anchor = card.locator('a.base-card__full-link').first();
    let href = await anchor.getAttribute('href').catch(() => '');
    if (!href) return '';
    // Strip tracking query params to get a stable dedup key
    href = href.split('?')[0];
    if (!href.startsWith('http')) {
        href = 'https://www.linkedin.com' + href;
    }
    return normalizeLinkedInURL(href);
}

function normalizeLinkedInURL(rawURL) {
    try {
        const parsed = new URL(String(rawURL || '').trim());
        if (parsed.hostname === 'linkedin.com' || parsed.hostname.endsWith('.linkedin.com')) {
            parsed.protocol = 'https:';
            parsed.hostname = 'www.linkedin.com';
        }
        return parsed.toString();
    } catch (_) {
        return String(rawURL || '').trim();
    }
}

/**
 * Extract the posted date from a card's <time> element.
 * Prefers the machine-readable datetime attribute, falls back to inner text.
 * @param {import('playwright').Locator} card
 * @returns {Promise<string>}
 */
async function extractPostedDate(card) {
    const timeEl = card.locator('time.job-search-card__listdate, time.job-search-card__listdate--new').first();
    const datetime = await timeEl.getAttribute('datetime').catch(() => '');
    if (datetime) return datetime;
    const text = await timeEl.innerText().catch(() => '');
    return text.trim() || 'Recent';
}

/**
 * After clicking a card, wait for the side-pane to appear, optionally click
 * "Show more" to expand the full description, then return the full text.
 * @param {import('playwright').Page} page
 * @returns {Promise<string>}
 */
async function fetchSidePaneDescription(page) {
    // Wait for the description container in the side pane
    const DESCRIPTION_SELECTOR = '.show-more-less-html__markup, .description__text';
    try {
        await page.waitForSelector(DESCRIPTION_SELECTOR, { timeout: 8000, state: 'visible' });
    } catch (_) {
        return '';
    }

    await randomDelay(400, 800);

    // Click "Show more" button if visible
    try {
        const showMoreBtn = page.locator(
            "button.show-more-less-html__button--more[data-tracking-control-name='public_jobs_show-more-html-btn']"
        ).first();
        if (await showMoreBtn.isVisible()) {
            await showMoreBtn.click({ force: true });
            await page.waitForTimeout(600);
        }
    } catch (_) {
        // Non-critical — description may already be expanded
    }

    const descEl = page.locator('.show-more-less-html__markup, .description__text').first();
    const description = await descEl.innerText().catch(() => '');
    return description.trim();
}

async function extractDetailHeaderLocation(page) {
    const location = await page.evaluate(() => {
        const clean = (value) => (value || '').replace(/\s+/g, ' ').trim();
        const candidates = Array.from(document.querySelectorAll('main p, section p, div[class*="top-card"] p, p'))
            .map((element) => clean(element.innerText || element.textContent || ''))
            .filter(Boolean);

        for (const text of candidates) {
            if (!text.includes('·')) continue;
            if (!/(ago|applicant|candidate|ngày trước|ứng viên)/i.test(text)) continue;
            const location = clean(text.split('·')[0]);
            if (location && !/(ago|applicant|candidate|ngày trước|ứng viên)/i.test(location)) {
                return location;
            }
        }
        return '';
    }).catch(() => '');
    return location.trim();
}

function isBlankLinkedInLocation(location) {
    const clean = `${location || ''}`.trim();
    return !clean || /^unknown$/i.test(clean) || /^n\/a$/i.test(clean);
}

/**
 * Main LinkedIn guest-mode scraper function.
 * @param {import('playwright').Page} page
 * @param {object|null} reporter  - optional Telegram reporter (not used here, kept for API parity)
 * @returns {Promise<{jobs: object[], status: string, warnings: string[], metrics: object}>}
 */
async function scrapeLinkedIn(page, reporter) {
    console.log('💼 Searching LinkedIn Jobs (Guest Mode)...');

    await applyStealthSettings(page);

    const jobs = [];
    const warnings = [];

    // --- WARM UP PHASE (mirrors Facebook scraper) ---
    try {
        console.log('🏠 Navigating to LinkedIn home for warm-up...');
        await page.goto('https://www.linkedin.com', { waitUntil: 'domcontentloaded', timeout: 30000 });

        console.log('⏳ Warming up for ~4s with random behaviors...');
        for (let i = 0; i < 4; i++) {
            await mouseJiggle(page);
            await randomDelay(800, 1500);
        }
        console.log('✅ Warm-up complete.');
    } catch (e) {
        console.log(`⚠️ Warm-up failed (non-critical): ${e.message}`);
        warnings.push(`LinkedIn warm-up failed: ${e.message}`);
    }
    // --- END WARM UP ---

    try {
        // Navigate directly to the public guest job search URL
        console.log(`  🌐 Visiting LinkedIn Guest Jobs: ${JOB_SEARCH_URL}`);
        await page.goto(JOB_SEARCH_URL, { waitUntil: 'domcontentloaded', timeout: 30000 });

        // Wait for the public job result list to render
        console.log('  ⏳ Waiting for job list to render...');
        try {
            await page.waitForSelector('ul.jobs-search__results-list li', { timeout: 20000 });
        } catch (e) {
            const msg = `LinkedIn guest job list not visible (possible bot-check or empty results): ${e.message}`;
            warnings.push(msg);
            throw new Error(msg);
        }

        // Small random scroll to trigger lazy-loaded images / content
        for (let i = 0; i < 3; i++) {
            await page.evaluate(() => window.scrollBy(0, Math.floor(Math.random() * 500) + 300));
            await randomDelay(600, 1200);
        }

        // Collect all job cards
        const cardSelector = 'ul.jobs-search__results-list li .base-card';
        const allCards = await page.locator(cardSelector).all();
        if (!allCards.length) {
            const msg = 'No LinkedIn job cards found on the public search page.';
            warnings.push(msg);
            throw new Error(msg);
        }

        const limit = Math.min(allCards.length, MAX_JOBS_TO_PROCESS);
        console.log(`  📄 Found ${allCards.length} job cards. Processing up to ${limit}...`);

        for (let i = 0; i < limit; i++) {
            const card = allCards[i];

            // --- Extract list-level metadata ---
            const title   = (await card.locator('h3.base-search-card__title').innerText().catch(() => '')).trim();
            const company = (await card.locator('h4.base-search-card__subtitle').innerText().catch(() => '')).trim();
            let location = (await card.locator('span.job-search-card__location').innerText().catch(() => '')).trim();
            const postedDate = await extractPostedDate(card);
            const jobURL = await extractCardURL(card);

            if (!title || !jobURL) {
                console.log(`  ⚠️ Card ${i + 1}: missing title or URL, skipping.`);
                continue;
            }

            console.log(`  🔍 [${i + 1}/${limit}] ${title} @ ${company} | ${location}`);

            // --- Simulate click to open side-pane ---
            let description = '';
            try {
                await card.click({ force: true });
                description = await fetchSidePaneDescription(page);
                const detailLocation = await extractDetailHeaderLocation(page);
                if (isBlankLinkedInLocation(location) && detailLocation) {
                    location = detailLocation;
                    console.log(`      📍 Detail header location: ${location}`);
                }
            } catch (e) {
                console.log(`      ⚠️ Could not fetch side-pane description: ${e.message}`);
            }

            const job = {
                title,
                company,
                url: jobURL,
                location,
                description: description.slice(0, 5000),
                source: 'LinkedIn',
                techStack: 'Golang',
                postedDate,
                matchScore: 0
            };

            // --- Score job ---
            job.matchScore = calculateMatchScore(job);
            if (job.matchScore < 1) {
                console.log(`      ⚠️ Low score (${job.matchScore}), skipping: ${title}`);
                continue;
            }

            console.log(`      ✅ Valid job! Score: ${job.matchScore} — ${title}`);
            jobs.push(job);

            await randomDelay(800, 1800);
        }

    } catch (error) {
        console.error(`  ❌ LinkedIn Guest Scrape Error: ${error.message}`);
        return {
            jobs: [],
            status: 'failed',
            warnings: [`LinkedIn scrape error: ${error.message}`, ...warnings],
            error: error.message,
            metrics: { scannedCount: 0 }
        };
    }

    // Deduplicate by URL
    const uniqueJobs = [...new Map(jobs.map(j => [j.url, j])).values()];
    console.log(`  ✅ LinkedIn scraped ${uniqueJobs.length} valid unique jobs.`);

    return {
        jobs: uniqueJobs,
        status: warnings.length > 0 ? 'partial' : 'success',
        warnings,
        metrics: { scannedCount: uniqueJobs.length }
    };
}

module.exports = { scrapeLinkedIn };

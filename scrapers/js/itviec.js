/**
 * ITViec Scraper
 */

const CONFIG = require('./config');
const { calculateMatchScore } = require('./lib/filters');
const ScreenshotDebugger = require('./lib/screenshot');

function cleanText(value, fallback = '') {
    const cleaned = `${value || ''}`.replace(/\s+/g, ' ').trim();
    return cleaned || fallback;
}

function formatLocalDate(date) {
    const local = new Date(date.toLocaleString('en-US', { timeZone: 'Asia/Ho_Chi_Minh' }));
    const yyyy = local.getFullYear();
    const mm = `${local.getMonth() + 1}`.padStart(2, '0');
    const dd = `${local.getDate()}`.padStart(2, '0');
    return `${yyyy}-${mm}-${dd}`;
}

function parseITViecPostedDate(raw, baseDate = new Date()) {
    let text = cleanText(raw).toLowerCase();
    if (!text) return '';
    text = cleanText(text.replace(/posted|cập nhật|cap nhat/gi, ' ')).toLowerCase();
    if (!text) return '';
    if (/today|hôm nay|hom nay|recent/.test(text)) {
        return formatLocalDate(baseDate);
    }
    const isoMatch = text.match(/\b(\d{4})-(\d{1,2})-(\d{1,2})\b/);
    if (isoMatch) {
        const [, y, m, d] = isoMatch;
        return `${y}-${m.padStart(2, '0')}-${d.padStart(2, '0')}`;
    }
    const dmyMatch = text.match(/\b(\d{1,2})[/-](\d{1,2})[/-](\d{4})\b/);
    if (dmyMatch) {
        const [, d, m, y] = dmyMatch;
        return `${y}-${m.padStart(2, '0')}-${d.padStart(2, '0')}`;
    }
    const relative = text.match(/(\d+)\s*(minutes?|mins?|phút|phut|hours?|hrs?|giờ|gio|days?|ngày|ngay)\s*(ago|trước|truoc)?/i);
    if (!relative) return '';
    const amount = Number(relative[1]);
    const unit = relative[2].toLowerCase();
    const date = new Date(baseDate.getTime());
    if (/minute|min|phút|phut/.test(unit)) {
        date.setMinutes(date.getMinutes() - amount);
    } else if (/hour|hr|giờ|gio/.test(unit)) {
        date.setHours(date.getHours() - amount);
    } else if (/day|ngày|ngay/.test(unit)) {
        date.setDate(date.getDate() - amount);
    }
    return formatLocalDate(date);
}

async function extractITViecDetailFields(page) {
    const detail = await page.evaluate(() => {
        const clean = (value) => (value || '').replace(/\s+/g, ' ').trim();
        const root = document.querySelector('div.preview-job-content, div.job-details') || document;
        const company = clean(root.querySelector('.employer-name')?.textContent);
        const blocks = Array.from(root.querySelectorAll('div.d-inline-block.text-dark-grey, div.preview-header-item'));
        const locationBlock = blocks.find((el) => el.querySelector('use[href*="#map-pin"]'));
        const postedBlock = blocks.find((el) => el.querySelector('use[href*="#clock"]'));
        const location = clean(locationBlock?.querySelector('.normal-text.text-rich-grey')?.textContent || locationBlock?.textContent);
        const postedRaw = clean(postedBlock?.querySelector('.normal-text.text-rich-grey')?.textContent || postedBlock?.textContent);
        return { company, location, postedRaw };
    }).catch(() => ({}));

    return {
        company: cleanText(detail.company),
        location: cleanText(detail.location),
        postedRaw: cleanText(detail.postedRaw),
        postedDate: parseITViecPostedDate(detail.postedRaw)
    };
}

/**
 * Scrape jobs from ITViec
 * @param {import('playwright').Page} page 
 * @param {import('./lib/telegram')} reporter 
 */
async function scrapeITViec(page, reporter) {
    console.log('📋 Searching ITViec...');

    const screenshotDebugger = new ScreenshotDebugger(reporter);
    let isBlocked = false;
    const warnings = [];

    const jobs = [];
    // User requested keyword 'golang' in the URL examples, but we should respect CONFIG if possible.
    // However, the user provided specific URLs: /it-jobs/golang/ho-chi-minh-hcm
    // We will use the CONFIG.keywords to construct these URLs dynamically.
    const keywords = CONFIG.keywords || ['golang'];

    // Configurable Locations based on user prompt (Ho Chi Minh, Can Tho)
    // We will map them to ITViec URL filtering structure if possible, 
    // but the user gave rigid URLs:
    // 1. https://itviec.com/it-jobs/golang/ho-chi-minh-hcm
    // 2. https://itviec.com/it-jobs/golang/can-tho
    // The structure seems to be /it-jobs/{keyword}/{location-slug}

    const locations = [
        { slug: 'ho-chi-minh-hcm', name: 'Ho Chi Minh' },
        { slug: 'can-tho', name: 'Can Tho' }
    ];

    for (const keyword of keywords) {
        if (isBlocked) break;
        // ITViec uses hyphens for keywords in URL usually (e.g. business-analyst)
        // For 'golang', it's just 'golang'.
        const keywordSlug = keyword.trim().toLowerCase().replace(/\s+/g, '-');

        for (const location of locations) {
            if (isBlocked) break;
            try {
                // Construct URL
                // Format: https://itviec.com/it-jobs/{keyword}/{location}?{params}
                const searchUrl = `https://itviec.com/it-jobs/${keywordSlug}/${location.slug}`;

                console.log(`  🔍 Searching: ${keyword} - ${location.name} (all levels)`);

                await page.goto(searchUrl, { waitUntil: 'domcontentloaded', timeout: 30000 });

                console.log('    ⏳ Waiting 5s before reading results...');
                await page.waitForTimeout(5000);

                // ANTI-BOT: Check for Cloudflare challenge
                // Try to solve Turnstile automatically
                const pageTitle = await page.title().catch(() => '');
                if (pageTitle.includes('Attention Required') || pageTitle.includes('Just a moment') || pageTitle.includes('Cloudflare') || pageTitle.includes('bảo mật')) {
                    console.log('    🛡️ Cloudflare challenge detected on ITViec...');

                    try {
                        // Wait briefly for potential automated check
                        await page.waitForTimeout(3000);

                        // Attempt to locate Turnstile Widget
                        // Often inside an iframe with title "Widget containing a cloudflare security challenge"
                        // or just try to click the box if visible in main layout
                        const turnstileFrame = page.frames().find(f => f.url().includes('cloudflare') || f.name().includes('turnstile'));

                        if (turnstileFrame) {
                            console.log('    🤖 Found Cloudflare/Turnstile Frame, checking for checkbox...');
                            const checkbox = await turnstileFrame.locator('input[type="checkbox"], .ctp-checkbox-label, #challenge-stage').first();
                            if (await checkbox.isVisible()) {
                                await mouseJiggle(page); // Move mouse naturally towards it
                                await checkbox.click({ delay: Math.floor(Math.random() * 200) + 50 });
                                console.log('    🖱️ Clicked Turnstile checkbox!');
                                await page.waitForTimeout(5000); // Wait for reload
                            }
                        } else {
                            // Try clicking coordinate (center of screen often works for simple challenges)
                            // or looking for shadow root
                            console.log('    ⚠️ No specific iframe found, waiting...');
                        }

                        // Final Check
                        const finalTitle = await page.title();
                        if (finalTitle.includes('Attention Required') || finalTitle.includes('bảo mật') || finalTitle.includes('Cloudflare')) {
                            console.warn('    🚫 Cloudflare challenge persist after attempt. Skipping...');
                            await screenshotDebugger.captureAndSend(page, 'itviec-cloudflare-blocked', '🚨 ITViec: Blocked by Cloudflare (Challenge Failed)');
                            warnings.push('ITViec blocked by Cloudflare challenge');
                            isBlocked = true;
                            break;
                        } else {
                            console.log('    ✅ Cloudflare challenge passed!');
                        }

                    } catch (e) {
                        console.warn(`    ⚠️ Error attempting Cloudflare solve: ${e.message}`);
                        // Don't break immediately, let the natural flow fail or succeed
                    }
                }

                // No level UI filter here. Groq extracts level later and notification
                // routing applies user preferences.

                // 1. Check for Empty State (Robust)
                // Selector provided by user: div[data-jobs--filter-target="searchNoInfo"] (has d-none class if results exist)
                const emptyState = page.locator('div[data-jobs--filter-target="searchNoInfo"]:not(.d-none)');
                const noResultText = page.locator('h2[data-jobs--filter-target="textNoResult"]');

                if (await emptyState.count() > 0 && await emptyState.isVisible()) {
                    console.log(`    ⚠️ No jobs found for "${keyword}" in ${location.name} (Empty State Detected)`);
                    continue;
                }
                if (await noResultText.count() > 0 && await noResultText.isVisible()) {
                    console.log(`    ⚠️ No jobs found - Text "${await noResultText.textContent()}" detected.`);
                    continue;
                }

                // 2. Check Job Count Header
                // Selector: h1.headline-total-jobs
                const header = page.locator('h1.headline-total-jobs');
                if (await header.isVisible()) {
                    const countText = await header.textContent();
                    console.log(`    📊 Found: ${countText.trim().replace(/\s+/g, ' ')}`);
                }

                // Wait for job cards
                await page.waitForTimeout(2000);

                // 3. Select Job Cards
                // Selector: div.job-card
                // Ensure we are selecting from the list, not potentially the details pane (though details usually isn't a 'job-card')
                const jobCards = await page.locator('div.job-card').all();

                if (jobCards.length === 0) {
                    console.log(`    ⚠️ No job cards found (Selector Check)`);
                    continue;
                } else {
                    console.log(`    📦 Found ${jobCards.length} job cards`);
                }

                for (const item of jobCards.slice(0, 15)) {
                    try {
                        // CRITICAL FIX: Wrap entire card processing in timeout to prevent hanging
                        await Promise.race([
                            (async () => {
                                let card = item;

                                // Extract Basic Info from Card
                                // Title: <h3 ...>Title</h3>
                                const titleEl = card.locator('h3').first();
                                const title = await titleEl.textContent().catch(() => 'Unknown Title');

                                const company = await card.locator('a.text-rich-grey, span.text-rich-grey').first().textContent().catch(() => 'Unknown Company');

                                // Salary
                                const salary = await card.locator('div.salary span.ips-2').first().textContent().catch(() => 'Negotiable');

                                // Location (from card)
                                const locationText = await card.locator('div.text-rich-grey[title]').last().textContent().catch(() => location.name);
                                const cardPostedText = await card.locator('span.small-text.text-dark-grey').first().textContent().catch(() => '');

                                // Click to load details (Right Panel)
                                // Ensure we click the card container or the title to trigger selection
                                await card.scrollIntoViewIfNeeded();
                                await card.click({ force: true });

                                // Reduced wait time for faster processing
                                await page.waitForTimeout(300);

                                // Capture Dynamic URL (Clean query params for caching)
                                const fullLink = page.url().split('?')[0];

                                // Wait for Detail Panel (should be visible quickly)
                                const detailPanel = page.locator('div.preview-job-content');

                                // Extract Details
                                let description = '';
                                // Fast check if visible with short timeout
                                const isPanelVisible = await detailPanel.isVisible({ timeout: 2000 }).catch(() => false);
                                if (isPanelVisible) {
                                    // CRITICAL: Reduced timeout to 1.5s to fail fast
                                    const jobDesc = await detailPanel.locator('.job-description').innerText({ timeout: 1500 }).catch(() => '');
                                    const jobSkills = await detailPanel.locator('.job-experiences').innerText({ timeout: 1500 }).catch(() => '');
                                    description = `${jobDesc}\n\n${jobSkills}`;
                                }
                                const detail = await extractITViecDetailFields(page);
                                const finalLocation = detail.location || cleanText(locationText, location.name);
                                const finalPostedDate = detail.postedDate || parseITViecPostedDate(cardPostedText) || cleanText(cardPostedText, 'Recent');
                                const finalCompany = detail.company || cleanText(company, 'Unknown Company');
                                const descriptionParts = [
                                    finalLocation ? `Location: ${finalLocation}` : '',
                                    finalPostedDate ? `Posted: ${finalPostedDate}` : '',
                                    description
                                ].filter(Boolean);

                                // Cleanup
                                const job = {
                                    title: cleanText(title, 'Unknown Title'),
                                    company: finalCompany,
                                    url: fullLink,
                                    salary: cleanText(salary, 'Negotiable'),
                                    location: finalLocation,
                                    source: 'ITViec',
                                    description: descriptionParts.join('\n\n').trim().slice(0, 5000),
                                    postedDate: finalPostedDate,
                                    techStack: 'Golang' // Placeholder
                                };

                                job.matchScore = calculateMatchScore(job);

                                // Config Keyword Check
                                const kLower = keyword.toLowerCase();
                                if (!job.title.toLowerCase().includes(kLower) && !job.description.toLowerCase().includes(kLower)) {
                                    return;
                                }

                                jobs.push(job);
                                console.log(`      ✅ ${job.title} - ${job.company}`);
                            })(),
                            // Timeout promise: 3 seconds max per card
                            new Promise((_, reject) => setTimeout(() => reject(new Error('Card processing timeout')), 3000))
                        ]);

                    } catch (e) {
                        if (e.message === 'Card processing timeout') {
                            console.warn('      ⏱️ Card processing timed out (3s), skipping...');
                        }
                        // Silent fail for other errors
                    }
                }

            } catch (error) {
                console.error(`  ⚠️ ITViec Error for ${keyword} in ${location.name}: ${error.message}`);
                warnings.push(`ITViec error for ${keyword} in ${location.name}: ${error.message}`);
            }
        }
    }

    return {
        jobs,
        status: isBlocked ? 'blocked' : (warnings.length > 0 ? 'partial' : 'success'),
        warnings,
        metrics: {
            scannedCount: jobs.length
        }
    };
}

module.exports = { scrapeITViec };

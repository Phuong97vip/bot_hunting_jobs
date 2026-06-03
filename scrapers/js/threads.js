/**
 * Threads Scraper (Authenticated Search)
 * Uses visible DOM post containers.
 */

const CONFIG = require('./config');
const { randomDelay, humanScroll, mouseJiggle, idleBehavior } = require('./lib/stealth');
const {
    analyzeLocation,
    hasRoleSignal,
    looksLikeSocialHiringPost
} = require('./lib/filters');
const { classifySocialHiringPost } = require('./lib/local-social-classifier');
const ScreenshotDebugger = require('./lib/screenshot');

/**
 * Helper: Normalize text to handle fancy fonts and accents
 * e.g. "𝐆𝐨𝐥𝐚𝐧𝐠" -> "golang", "Hà Nội" -> "ha noi"
 */
const normalizeText = (text) => (text || '').normalize("NFD").replace(/[\u0300-\u036f]/g, "").toLowerCase();
const THREADS_PAGE_MARKER_REGEX = /\b(\d{1,2})\s*\/\s*(\d{1,2})\b/gs;

function cleanExtractedValue(value) {
    return (value || '')
        .replace(/^[\s:,-]+|[\s:,-]+$/g, '')
        .replace(/\s+/g, ' ')
        .trim();
}

function threadsPageMarker(text) {
    THREADS_PAGE_MARKER_REGEX.lastIndex = 0;
    let match;
    while ((match = THREADS_PAGE_MARKER_REGEX.exec(text || ''))) {
        const page = Number(match[1]);
        const total = Number(match[2]);
        if (page >= 1 && total > 1 && page <= total && total <= 20) {
            return { page, total };
        }
    }
    return { page: 0, total: 0 };
}

function hasThreadsMultiPageMarker(text) {
    return threadsPageMarker(text).total > 1;
}

function cleanThreadsPageText(text) {
    THREADS_PAGE_MARKER_REGEX.lastIndex = 0;
    return `${text || ''}`.replace(THREADS_PAGE_MARKER_REGEX, '')
        .split('\n')
        .map(line => line.trim())
        .filter(line => line && !/^translate$/i.test(line) && !/^more$/i.test(line))
        .filter(line => !hasThreadsMultiPageMarker(line))
        .join('\n')
        .trim();
}

async function enrichThreadsMultiPagePost(detailPage, job) {
    if (!detailPage || !job?.url || !hasThreadsMultiPageMarker(job.description)) return job;

    try {
        await detailPage.goto(job.url, { waitUntil: 'domcontentloaded', timeout: 30000 });
        await detailPage.waitForTimeout(1500);
        for (let i = 0; i < 2; i++) {
            await detailPage.evaluate(() => window.scrollBy(0, Math.floor(window.innerHeight * 0.8)));
            await detailPage.waitForTimeout(700);
        }

        const rawPages = await detailPage.$$eval('div[data-pressable-container="true"]', (containers) => {
            const markerRegex = /\b(\d{1,2})\s*\/\s*(\d{1,2})\b/gs;
            const marker = (text) => {
                markerRegex.lastIndex = 0;
                let match;
                while ((match = markerRegex.exec(text || ''))) {
                    const page = Number(match[1]);
                    const total = Number(match[2]);
                    if (page >= 1 && total > 1 && page <= total && total <= 20) {
                        return { page, total };
                    }
                }
                return { page: 0, total: 0 };
            };
            return containers
                .map(container => container.innerText || '')
                .map(text => ({ text, ...marker(text) }))
                .filter(item => item.page > 0);
        });

        const pages = new Map();
        let totalPages = 0;
        for (const item of rawPages) {
            totalPages = Math.max(totalPages, item.total || 0);
            const cleaned = cleanThreadsPageText(item.text);
            if (cleaned) pages.set(item.page, cleaned);
        }
        if (totalPages <= 1 || pages.size <= 1) return job;

        const joined = [...pages.entries()]
            .sort(([a], [b]) => a - b)
            .map(([, text]) => text)
            .join('\n\n---\n\n')
            .trim();

        if (joined && joined.length > (job.description || '').length) {
            job.description = joined.slice(0, 5000);
            job.preview = joined.slice(0, 200).trim();
            console.log(`      🧵 Expanded Threads multi-page post: ${pages.size}/${totalPages} pages`);
        }
    } catch (error) {
        console.log(`      ⚠️ Threads detail enrichment failed: ${error.message}`);
    }
    return job;
}

/**
 * Helper: Format Unix timestamp to an ISO date for DB consistency.
 */
function formatExactDate(timestamp) {
    if (!timestamp) return 'Unknown';
    // Threads/Instagram timestamps are in seconds
    const date = new Date(timestamp * 1000);
    if (Number.isNaN(date.getTime())) return 'Unknown';
    return date.toISOString().slice(0, 10);
}

/**
 * Helper: Extract Salary from text
 */
function extractSalary(text) {
    const textRaw = `${text || ''}`;
    const textNorm = normalizeText(textRaw);

    if (/\b(negotiable|thoa thuan|thu nhap hap dan|luong hap dan|competitive|open salary)\b/i.test(textNorm)) {
        return 'Negotiable';
    }

    const moneyPatterns = [
        /((?:USD|usd|\$)\s?\d{1,3}(?:[.,]\d{3})*(?:\s?-\s?(?:USD|usd|\$)?\s?\d{1,3}(?:[.,]\d{3})*)?)/,
        /(\d{1,3}(?:[.,]\d{1,3})?\s?(?:tr|triệu|trieu|m)(?:\s?-\s?\d{1,3}(?:[.,]\d{1,3})?\s?(?:tr|triệu|trieu|m))?)/i,
        /(\d{1,3}(?:[.,]\d{3})+\s?(?:vnd|vnđ|đ))/i
    ];

    for (const pattern of moneyPatterns) {
        const match = textRaw.match(pattern);
        if (match?.[1]) {
            return cleanExtractedValue(match[1]);
        }
    }

    return 'Negotiable';
}

/**
 * Helper: Extract tech stack from text instead of hardcoding it.
 */
function extractTechStack(text) {
    const normalized = normalizeText(text);
    const techSignals = [
        ['Go/Golang', /\b(golang|go\s?lang|go\s?dev|go\s?engineer|backend\s?go)\b/i],
        ['Docker', /\bdocker\b/i],
        ['Kubernetes', /\bkubernetes|k8s\b/i],
        ['AWS', /\baws\b/i],
        ['GCP', /\bgcp|google cloud\b/i],
        ['Azure', /\bazure\b/i],
        ['PostgreSQL', /\bpostgres(?:ql)?\b/i],
        ['MySQL', /\bmysql\b/i],
        ['MongoDB', /\bmongodb|mongo\b/i],
        ['Redis', /\bredis\b/i],
        ['Kafka', /\bkafka\b/i],
        ['RabbitMQ', /\brabbitmq\b/i],
        ['gRPC', /\bgrpc\b/i],
        ['REST API', /\brest\s*api\b/i],
        ['GraphQL', /\bgraphql\b/i],
        ['Microservices', /\bmicroservices?\b/i]
    ];

    const matches = techSignals
        .filter(([, pattern]) => pattern.test(normalized))
        .map(([label]) => label)
        .slice(0, 6);

    return matches.length > 0 ? matches.join(', ') : 'Unknown';
}

function extractLocationSignal(text) {
    const locationInfo = analyzeLocation(text);
    if (locationInfo.preferredLocation !== 'Unknown') {
        return locationInfo.preferredLocation;
    }

    const taggedMatch = text.match(/[📍📌]\s*([^\n|•]{2,80})/u);
    if (taggedMatch) {
        return cleanExtractedValue(taggedMatch[1]);
    }

    const explicitLine = (text || '')
        .split('\n')
        .map(line => line.trim())
        .find(line => /^(location|dia diem|địa điểm|based in|onsite in|hybrid in|work location)\b/i.test(line));

    if (explicitLine) {
        return cleanExtractedValue(
            explicitLine.replace(/^(location|dia diem|địa điểm|based in|onsite in|hybrid in|work location)\b/i, '')
        );
    }

    return 'Unknown';
}

function canonicalizeLocation(locationSignal) {
    const locationInfo = analyzeLocation(locationSignal);
    if (locationInfo.preferredLocation !== 'Unknown') {
        return locationInfo.preferredLocation;
    }

    return 'Unknown';
}

/**
 * Validates if the post is strictly relevant to the target tech stack (Golang)
 */
function isRelevantPost(text) {
    const t = normalizeText(text);
    // Regex for strict Golang relevance
    const strictRegex = /\b(golang|go\s?lang|go\s?dev|go\s?engineer|backend\s?go)\b/i;

    return strictRegex.test(t);
}

function isPotentialJobPost(text) {
    const heuristicHiring = looksLikeSocialHiringPost(text);
    if (heuristicHiring) {
        return true;
    }

    const localResult = classifySocialHiringPost(text);
    return localResult.isHiring && localResult.confidence >= 0.72 && hasRoleSignal(text);
}

/**
 * Helper: Calculate internal match score
 */
function calculateInternalScore(text, salary, location) {
    let score = 0;
    const textNorm = normalizeText(text);

    // Base score for passing validation
    score += 5;

    // Tech stack specific boosts
    if (textNorm.includes('golang')) score += 2;
    if (textNorm.includes('backend') || textNorm.includes('back-end')) score += 1;
    if (textNorm.includes('cloud') || textNorm.includes('aws') || textNorm.includes('docker')) score += 1;

    // Content data quality
    if (salary !== 'Negotiable') score += 1;
    if (location !== 'Unknown') score += 1;

    return Math.min(score, 10);
}

/**
 * Scrape a single keyword on a specific page
 */
async function scrapeKeyword(page, keyword, reporter) {
    const jobs = [];
    const seenPostIds = new Set();
    const TARGET_POSTS_PER_KEYWORD = 100;
    const screenshotDebugger = new ScreenshotDebugger(reporter);

    // Timespan: 2 months (60 days)
    // Dynamic Filter
    const TWO_MONTHS_MS = 60 * 24 * 60 * 60 * 1000;
    const CUTOFF_DATE = Date.now() - TWO_MONTHS_MS;
    console.log(`    📅 Date Filter: Posts after ${new Date(CUTOFF_DATE).toLocaleDateString()} only.`);


    try {
        const searchUrl = `https://www.threads.com/search?q=${encodeURIComponent(keyword)}&serp_type=default&filter=recent`;
        console.log(`\n  🔍 Searching: "${keyword}" (Target: ~${TARGET_POSTS_PER_KEYWORD} posts)`);

        await page.goto(searchUrl, { waitUntil: 'domcontentloaded', timeout: 30000 });
        await randomDelay(3000, 6000);
        await mouseJiggle(page);
        await idleBehavior(page);

        if (page.url().includes('/login')) {
            console.log('  🔒 Login wall detected.');
            await screenshotDebugger.captureAuthIssue(page, 'threads', `Threads redirected to login during keyword search "${keyword}"`);
            await reporter.sendStatus('⚠️ Threads requires login - skipping (ensure cookies are valid)');
            return {
                jobs: [],
                status: 'blocked',
                warnings: [`Login wall detected for keyword "${keyword}"`],
                metrics: {
                    scannedCount: 0
                }
            };
        }

        // --- Scroll Loop ---
        let previousHeight = 0;
        let noChangeCount = 0;
        let loadedPostsForKeyword = 0;
        const detailPage = await page.context().newPage();
        try {

        for (let i = 0; i < 5; i++) {

            const keywordPosts = await page.$$eval('div[data-pressable-container="true"]', (elements) => {
                const results = [];

                elements.forEach(container => {
                    if (!container.innerText) return;

                    const text = container.innerText.trim();
                    if (!text || text.length < 5) return;

                    const linkEl = container.querySelector('a[href*="/post/"]');
                    const url = linkEl ? linkEl.href : '';
                    if (!url) return;

                    const id = url.split('/post/')[1]?.replace(/\/$/, '') || url;

                    let username = 'unknown';
                    const userEl = container.querySelector('a[href^="/@"]:not([href*="/post/"])');
                    if (userEl) {
                        username = userEl.getAttribute('href').replace('/@', '').replace('/', '');
                    } else {
                        const match = url.match(/@([^/]+)/);
                        if (match) username = match[1];
                    }

                    let timestamp = 0;
                    const timeEl = container.querySelector('time[datetime]');
                    if (timeEl && timeEl.getAttribute('datetime')) {
                        timestamp = new Date(timeEl.getAttribute('datetime')).getTime() / 1000;
                    }

                    results.push({
                        id,
                        text,
                        username,
                        url,
                        timestamp,
                        isDOM: true,
                        source_type: 'DOM'
                    });
                });
                return results;
            });

            if (keywordPosts.length > 0) {
                console.log(`    📥 Extracted ${keywordPosts.length} posts via DOM`);
            }

            // Process found posts
            let newPostsCount = 0;
            for (const post of keywordPosts) {
                if (seenPostIds.has(post.id)) continue;
                seenPostIds.add(post.id);

                // Normalization
                const job = {
                    title: (post.text || '').split('\n')[0].slice(0, 100) || 'Golang Opportunity',
                    company: `@${post.username}`,
                    url: post.url || `https://threads.com/search?q=${encodeURIComponent((post.text || '').slice(0, 20))}`,
                    description: (post.text || '').slice(0, 5000),
                    preview: (post.text || '').slice(0, 200).trim(),
                    salary: 'Negotiable',
                    location: 'Unknown',
                    source: 'Threads',
                    techStack: 'Unknown',
                    postedDate: formatExactDate(post.timestamp),
                    matchScore: 0
                };
                await enrichThreadsMultiPagePost(detailPage, job);
                const textRaw = job.description || '';
                const textNorm = normalizeText(textRaw);

                // 1. Strict Keyword Check (Golang)
                if (!isRelevantPost(textNorm)) {
                    continue;
                }

                // 2. Threads search is noisy; require explicit hiring intent.
                if (!isPotentialJobPost(textRaw)) {
                    continue;
                }

                // 3. Dynamic Date Check (Last 2 Months)
                // If timestamp is known (non-zero), validate it.
                if (post.timestamp > 0) {
                    const postTimeMs = post.timestamp * 1000;
                    if (postTimeMs < CUTOFF_DATE) {
                        continue;
                    }
                } else {
                    // If unknown, KEEP it if content matches text search (which it does via isRelevantPost)
                }

                const locationSignal = extractLocationSignal(textRaw);
                const location = canonicalizeLocation(locationSignal);
                newPostsCount++;
                loadedPostsForKeyword++;
                const salary = extractSalary(textRaw);
                const techStack = extractTechStack(textRaw);
                const matchScore = calculateInternalScore(textRaw, salary, location);

                job.title = textRaw.split('\n')[0].slice(0, 100) || 'Golang Opportunity';
                job.salary = salary;
                job.location = location;
                job.techStack = techStack;
                job.matchScore = matchScore;
                jobs.push(job);
            }

            if (newPostsCount > 0) {
                console.log(`    ⬇️  Filtered & verified ${newPostsCount} relevant posts (Total: ${loadedPostsForKeyword})`);
                noChangeCount = 0;
            } else {
                noChangeCount++;
            }

            if (loadedPostsForKeyword >= TARGET_POSTS_PER_KEYWORD) {
                console.log(`    ✅ Reached target of ${TARGET_POSTS_PER_KEYWORD} posts.`);
                break;
            }

            if (noChangeCount >= 5) {
                console.log('    🛑 No new relevant posts found after multiple scrolls, stopping.');
                break;
            }

            await humanScroll(page);
            await mouseJiggle(page);
            await idleBehavior(page);
            await randomDelay(5000, 9000);

            const currentHeight = await page.evaluate(() => document.body.scrollHeight);
            if (currentHeight === previousHeight) {
                await page.evaluate(() => window.scrollTo(0, document.body.scrollHeight));
                await randomDelay(2000, 3000);
            }
            previousHeight = currentHeight;
        }
        } finally {
            await detailPage.close();
        }

    } catch (error) {
        const pageClosed = page.isClosed() || /target page, context or browser has been closed|page has been closed/i.test(error.message || '');
        if (!pageClosed) {
            console.error(`  ❌ Error searching "${keyword}": ${error.message}`);
            await screenshotDebugger.captureError(page, 'threads', error);
        }
        return {
            jobs,
            status: pageClosed ? 'partial' : 'failed',
            warnings: [pageClosed ? `Keyword "${keyword}" stopped after page shutdown` : `Keyword "${keyword}" failed: ${error.message}`],
            error: pageClosed ? null : error.message,
            metrics: {
                scannedCount: seenPostIds.size
            }
        };
    }

    return {
        jobs,
        status: 'success',
        warnings: [],
        metrics: {
            scannedCount: seenPostIds.size
        }
    };
}

async function isThreadsAuthRequired(page) {
    if (page.url().includes('/login')) {
        return true;
    }

    const interstitial = page.locator('div[role="button"], button').filter({
        hasText: /Tiếp tục bằng Instagram|Continue with Instagram|Log in with Instagram|Đăng nhập bằng Instagram/i
    }).first();

    return (await interstitial.count()) > 0;
}

/**
 * Scrape Threads in PARALLEL mode (Multi-tab)
 */
async function scrapeThreadsParallel(context, reporter) {
    console.log('🧵 Starting Parallel Threads Scraping...');
    const keywords = CONFIG.socialSearchKeywords?.length > 0
        ? CONFIG.socialSearchKeywords
        : CONFIG.keywords;

    const results = await Promise.all(keywords.map(async (keyword) => {
        let page = null;
        try {
            page = await context.newPage();
            return await scrapeKeyword(page, keyword, reporter);
        } catch (error) {
            console.error(`❌ Error in parallel worker for "${keyword}":`, error);
            return [];
        } finally {
            if (page) await page.close();
        }
    }));

    const allJobs = results.flatMap(result => Array.isArray(result) ? result : (result?.jobs || []));
    const uniqueJobs = [...new Map(allJobs.map(j => [j.url, j])).values()];

    console.log(`\n✅ [Parallel] Finished. Found ${uniqueJobs.length} unique jobs total.`);
    return uniqueJobs;
}

async function scrapeThreads(page, reporter, customKeywords = null) {
    console.log('🧵 Searching Threads (Serial)...');
    const screenshotDebugger = new ScreenshotDebugger(reporter);

    try {
        console.log('  🔐 Checking authentication status...');
        await page.goto('https://www.threads.com/', { waitUntil: 'domcontentloaded' });
        await randomDelay(3000, 6000);
        await mouseJiggle(page);
        await idleBehavior(page);

        if (await isThreadsAuthRequired(page)) {
            await screenshotDebugger.captureAuthIssue(page, 'threads', 'Threads requires manual login or refreshed cookies');
            await reporter.sendStatus('⚠️ Threads requires login - skipping instead of interacting with the login interstitial.');
            return {
                jobs: [],
                status: 'blocked',
                warnings: ['Threads authentication interstitial detected'],
                metrics: {
                    scannedCount: 0
                }
            };
        }

    } catch (e) {
        console.log(`  ⚠️ Login check failed: ${e.message}`);
        await screenshotDebugger.captureError(page, 'threads', e);
    }

    const defaultKeywords = CONFIG.socialSearchKeywords?.length > 0
        ? CONFIG.socialSearchKeywords
        : CONFIG.keywords;
    const keywords = customKeywords || defaultKeywords;

    const allJobs = [];
    const warnings = [];
    let blocked = false;
    let failed = false;
    let scannedCount = 0;
    for (const keyword of keywords) {
        try {
            const result = await scrapeKeyword(page, keyword, reporter);
            const jobs = Array.isArray(result) ? result : (result.jobs || []);
            allJobs.push(...jobs);
            scannedCount += result?.metrics?.scannedCount || jobs.length;

            if (result?.warnings?.length) {
                warnings.push(...result.warnings);
            }
            if (result?.status === 'blocked') {
                blocked = true;
                break;
            }
            if (result?.status === 'failed') {
                failed = true;
            }
        } catch (error) {
            console.error(`  ❌ Error processing "${keyword}": ${error.message}`);
            warnings.push(`Keyword "${keyword}" crashed: ${error.message}`);
            failed = true;
        }
    }

    const uniqueJobs = [...new Map(allJobs.map(j => [j.url, j])).values()];
    return {
        jobs: uniqueJobs,
        status: blocked ? 'blocked' : (failed ? 'partial' : 'success'),
        warnings,
        metrics: {
            scannedCount
        }
    };
}

module.exports = {
    scrapeThreads,
    scrapeThreadsParallel,
    __private: {
        isPotentialJobPost,
        extractSalary,
        extractTechStack,
        extractLocationSignal,
        canonicalizeLocation
    }
};

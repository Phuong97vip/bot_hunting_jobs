/**
 * Supabase DB Adapter for JS Scrapers
 * 
 * Uses the Supabase REST API to:
 * 1. Check if a job is already seen (dedup)
 * 2. Save new jobs to the jobs table
 * 3. Run stale job cleanup
 * 
 * Falls back gracefully to no-op if DATABASE_URL is not set.
 */

const https = require('https');
const http = require('http');
const crypto = require('crypto');
const { normalizeJobDate } = require('../utils/date');

const SUPABASE_URL = process.env.SUPABASE_URL;
const SUPABASE_SERVICE_KEY = process.env.SUPABASE_SERVICE_ROLE_KEY;
const STALE_JOB_DAYS = 60;
const DEFAULT_VERCEL_TARGET_KEY = process.env.VERCEL_TARGET_KEY || 'my-portfolio';
const DEFAULT_ANALYTICS_METRIC_WINDOW = process.env.ANALYTICS_METRIC_WINDOW || '24h';
const DEFAULT_CLOUDFLARE_ACCOUNT_ID = process.env.CLOUDFLARE_ACCOUNT_ID || '05bdf9a77d8976b78faf594736063c5d';
const DEFAULT_CLOUDFLARE_TARGET_KEY = process.env.CLOUDFLARE_TARGET_KEY || 'workers';
const DEFAULT_OBSERVATION_BUCKET_HOURS = Number(process.env.ANALYTICS_OBSERVATION_BUCKET_HOURS || 4);

function normalizeLevelCode(code) {
    switch (`${code || ''}`.trim().toLowerCase()) {
        case 'intern':
        case 'internship':
        case 'trainee':
            return 'intern';
        case 'fresher':
        case 'entry':
        case 'entry_level':
        case 'entry-level':
        case 'new_grad':
        case 'new-grad':
        case 'graduate':
            return 'fresher';
        case 'junior':
        case 'jr':
            return 'junior';
        case 'mid':
        case 'middle':
        case 'intermediate':
            return 'mid';
        case 'senior':
        case 'sr':
            return 'senior';
        case 'lead':
        case 'tech_lead':
        case 'technical_lead':
        case 'principal':
        case 'staff':
            return 'lead';
        case 'manager':
        case 'engineering_manager':
            return 'manager';
        default:
            return null;
    }
}

function levelRankForCode(code) {
    return {
        intern: 0,
        fresher: 1,
        junior: 2,
        mid: 3,
        senior: 4,
        lead: 5,
        manager: 6
    }[code] ?? null;
}

// --- Simple HTTP helper ---
function apiRequest(method, path, body = null, prefer = 'return=representation') {
    return new Promise((resolve, reject) => {
        if (!SUPABASE_URL || !SUPABASE_SERVICE_KEY) {
            resolve(null);
            return;
        }

        const url = new URL(path, SUPABASE_URL);
        const options = {
            method,
            hostname: url.hostname,
            port: url.port || 443,
            path: url.pathname + url.search,
            headers: {
                'Content-Type': 'application/json',
                'apikey': SUPABASE_SERVICE_KEY,
                'Authorization': `Bearer ${SUPABASE_SERVICE_KEY}`,
                'Prefer': prefer
            }
        };

        const lib = url.protocol === 'https:' ? https : http;
        const req = lib.request(options, (res) => {
            let data = '';
            res.on('data', chunk => data += chunk);
            res.on('end', () => {
                if (res.statusCode >= 400) {
                    reject(new Error(`HTTP ${res.statusCode}: ${data}`));
                    return;
                }
                try { resolve(JSON.parse(data)); }
                catch (e) { resolve(data); }
            });
        });

        req.on('error', reject);
        if (body) req.write(JSON.stringify(body));
        req.end();
    });
}

function stableStringify(value) {
    if (Array.isArray(value)) {
        return `[${value.map(stableStringify).join(',')}]`;
    }
    if (value && typeof value === 'object') {
        return `{${Object.keys(value).sort().map(key => `${JSON.stringify(key)}:${stableStringify(value[key])}`).join(',')}}`;
    }
    return JSON.stringify(value);
}

function analyticsHash(value) {
    return crypto.createHash('sha256').update(stableStringify(value)).digest('hex');
}

function analyticsObservationKey(now = new Date(), bucketHours = DEFAULT_OBSERVATION_BUCKET_HOURS) {
    const safeBucketHours = Number.isFinite(bucketHours) && bucketHours > 0 ? bucketHours : 4;
    const bucketMs = safeBucketHours * 60 * 60 * 1000;
    return `bucket:${Math.floor(now.getTime() / bucketMs)}`;
}

/**
 * Check if a job URL already exists in the DB.
 * Returns true if seen, false if new.
 */
async function isJobSeen(url) {
    if (!SUPABASE_URL) return false;
    try {
        url = normalizeURL('LinkedIn', url);
        const result = await apiRequest('GET', `/rest/v1/jobs?external_id=eq.${encodeURIComponent(url)}&select=id`);
        return Array.isArray(result) && result.length > 0;
    } catch (e) {
        console.warn('⚠️ DB dedup check failed:', e.message);
        return false; // Fail open — don't skip job on DB error
    }
}

/**
 * Save a job to the DB. Uses ON CONFLICT DO UPDATE via Supabase REST upsert.
 * Returns the saved job row (with id) or null on failure.
 */
async function saveJob(job) {
    if (!SUPABASE_URL) return null;
    try {
        const normalizedURL = normalizeURL(job.source || '', job.url || '');
        const levelCode = normalizeLevelCode(job.levelCode);
        const levelRank = levelCode ? levelRankForCode(levelCode) : null;
        const payload = {
            source: job.source || 'Unknown',
            external_id: normalizedURL,
            title: job.title || '',
            company: job.company || '',
            url: normalizedURL,
            location: job.location || '',
            salary: job.salary || '',
            match_score: job.matchScore || 0,
            posted_at: normalizeJobDate(job.postedDate || ''),
            level_code: levelCode,
            level_rank: levelRank,
            level_confidence: Number.isFinite(job.levelConfidence) ? job.levelConfidence : null,
            level_evidence: job.levelEvidence || '',
            description_raw: (job.description || '').slice(0, 10000),
        };

        const result = await apiRequest('POST', '/rest/v1/jobs', payload);
        if (Array.isArray(result) && result[0]?.id) {
            return result[0];
        }
        return null;
    } catch (e) {
        console.warn('⚠️ DB save failed:', e.message);
        return null;
    }
}

async function saveCandidateObservation(observation) {
    if (!SUPABASE_URL) return null;
    try {
        const rawText = observation.rawText || '';
        const contentHash = observation.contentHash || crypto.createHash('sha256').update(rawText).digest('hex');
        const normalizedURL = normalizeURL(observation.source || '', observation.url || '');
        const normalizedExternalID = normalizeURL(observation.source || '', observation.externalId || normalizedURL || contentHash);
        const payload = {
            source: observation.source || 'unknown',
            external_id: normalizedExternalID,
            url: normalizedURL,
            content_hash: contentHash,
            raw_text: rawText,
            raw_payload: observation.rawPayload || {},
            title_guess: observation.title || '',
            company_guess: observation.company || '',
            location_guess: observation.location || '',
            salary_guess: observation.salary || '',
            posted_at_guess: normalizeJobDate(observation.postedDate || ''),
            tech_stack_guess: observation.techStack
                ? String(observation.techStack).split(',').map(tag => tag.trim()).filter(Boolean)
                : [],
            stage: observation.stage,
            decision: observation.decision,
            reason: observation.reason || '',
            model_name: observation.modelName || '',
            model_version: observation.modelVersion || '',
            model_input: observation.modelInput || rawText,
            model_output: observation.modelOutput || {},
            model_confidence: Number.isFinite(observation.modelConfidence) ? observation.modelConfidence : null,
            normalized: observation.normalized || {},
            human_status: 'unreviewed',
            human_labels: {}
        };

        const result = await apiRequest('POST', '/rest/v1/job_candidate_observations', payload);
        return Array.isArray(result) && result[0] ? result[0] : null;
    } catch (e) {
        console.warn('⚠️ DB candidate observation save failed:', e.message);
        return null;
    }
}

async function isCandidateObserved({ source, externalId, stage }) {
    if (!SUPABASE_URL) return false;
    try {
        const normalizedExternalID = normalizeURL(source || '', externalId || '');
        if (!source || !normalizedExternalID || !stage) return false;
        const params = [
            `source=eq.${encodeURIComponent(source)}`,
            `external_id=eq.${encodeURIComponent(normalizedExternalID)}`,
            `stage=eq.${encodeURIComponent(stage)}`,
            'select=id',
            'limit=1'
        ].join('&');
        const result = await apiRequest('GET', `/rest/v1/job_candidate_observations?${params}`);
        return Array.isArray(result) && result.length > 0;
    } catch (e) {
        console.warn('⚠️ DB candidate observation lookup failed:', e.message);
        return false;
    }
}

function normalizeURL(source, rawURL) {
    rawURL = String(rawURL || '').trim();
    if (!rawURL || !`${source} ${rawURL}`.toLowerCase().includes('linkedin')) {
        return rawURL;
    }
    try {
        const parsed = new URL(rawURL);
        if (parsed.hostname === 'linkedin.com' || parsed.hostname.endsWith('.linkedin.com')) {
            parsed.protocol = 'https:';
            parsed.hostname = 'www.linkedin.com';
        }
        return parsed.toString();
    } catch (_) {
        return rawURL;
    }
}

/**
 * Get or create a Telegram user in the DB.
 */
async function getOrCreateUser(telegramId, username) {
    if (!SUPABASE_URL) return null;
    try {
        const result = await apiRequest('GET', `/rest/v1/users?telegram_id=eq.${telegramId}&select=telegram_id`);
        if (Array.isArray(result) && result.length > 0) {
            return result[0];
        }
        const payload = {
            telegram_id: telegramId,
            username: username || '',
            master_resume_json: '{}'
        };
        const insertResult = await apiRequest('POST', '/rest/v1/users', payload);
        if (Array.isArray(insertResult) && insertResult[0]) {
            return insertResult[0];
        }
        return null;
    } catch (e) {
        console.warn('⚠️ DB user check/save failed:', e.message);
        return null;
    }
}

/**
 * Fetch all Telegram chat IDs from the DB.
 */
async function getAllUsers() {
    if (!SUPABASE_URL) return [];
    try {
        const result = await apiRequest('GET', '/rest/v1/users?select=id,telegram_id');
        if (Array.isArray(result)) {
            return result.map(u => u.telegram_id).filter(Boolean);
        }
        return [];
    } catch (e) {
        console.warn('⚠️ DB fetch users failed:', e.message);
        return [];
    }
}

async function getAllTargetUsers() {
    if (!SUPABASE_URL) return [];
    try {
        const result = await apiRequest('GET', '/rest/v1/users?select=id,telegram_id');
        return Array.isArray(result) ? result.filter(user => user.id && user.telegram_id) : [];
    } catch (e) {
        console.warn('⚠️ DB fetch target users failed:', e.message);
        return [];
    }
}

/**
 * Fetch Telegram chat IDs matching a job level rank.
 * Assumes user_job_preferences has user_id, min_level_rank, max_level_rank.
 * If level_ranks exists, exact multi-level preferences win over range fallback.
 * If the job level is unknown, send to all users so they can review manually.
 */
async function getUsersForJobLevel(levelRank) {
    const users = await getTargetUsersForJobLevel(levelRank);
    return users.map(user => user.telegram_id).filter(Boolean);
}

async function getTargetUsersForJobLevel(levelRank) {
    if (!SUPABASE_URL) return [];
    if (!Number.isFinite(levelRank)) return getAllTargetUsers();

    try {
        const [users, preferences] = await Promise.all([
            apiRequest('GET', '/rest/v1/users?select=id,telegram_id'),
            apiRequest('GET', '/rest/v1/user_job_preferences?select=*')
        ]);

        if (!Array.isArray(users) || !Array.isArray(preferences)) {
            return getAllTargetUsers();
        }

        const preferenceByUser = new Map(preferences.map(pref => [pref.user_id, pref]));
        return users
            .filter(user => {
                const pref = preferenceByUser.get(user.id);
                if (!pref) return true;
                if (Array.isArray(pref.level_ranks) && pref.level_ranks.length > 0) {
                    return pref.level_ranks.map(Number).includes(levelRank);
                }
                const minRank = Number(pref.min_level_rank);
                const maxRaw = pref.max_level_rank;
                const maxRank = maxRaw === null || maxRaw === undefined || maxRaw === '' ? NaN : Number(maxRaw);
                const min = Number.isFinite(minRank) ? minRank : 0;
                const max = Number.isFinite(maxRank) ? maxRank : Infinity;
                return min <= levelRank && levelRank <= max;
            })
            .filter(user => user.id && user.telegram_id);
    } catch (e) {
        console.warn('⚠️ DB fetch users by job level failed:', e.message);
        return getAllTargetUsers();
    }
}

async function wasJobNotificationDelivered(userId, jobId) {
    if (!SUPABASE_URL || !userId || !jobId) return false;
    try {
        const path = `/rest/v1/job_notification_deliveries?user_id=eq.${encodeURIComponent(userId)}&job_id=eq.${encodeURIComponent(jobId)}&channel=eq.telegram&status=eq.sent&select=id&limit=1`;
        const result = await apiRequest('GET', path);
        return Array.isArray(result) && result.length > 0;
    } catch (e) {
        console.warn('⚠️ DB delivery check skipped:', e.message);
        return false;
    }
}

async function recordJobNotificationSent(userId, jobId, messageId) {
    if (!SUPABASE_URL || !userId || !jobId) return null;
    try {
        const now = new Date().toISOString();
        const payload = {
            status: 'sent',
            telegram_message_id: messageId ? String(messageId) : '',
            error_msg: '',
            sent_at: now,
            updated_at: now
        };
        const filterPath = deliveryFilterPath(userId, jobId);
        const updated = await apiRequest('PATCH', filterPath, payload, 'return=representation');
        if (Array.isArray(updated) && updated.length > 0) {
            return updated;
        }
        return await apiRequest('POST', '/rest/v1/job_notification_deliveries', {
            user_id: userId,
            job_id: jobId,
            channel: 'telegram',
            ...payload
        });
    } catch (e) {
        console.warn('⚠️ DB record delivery failed:', e.message);
        return null;
    }
}

async function recordJobNotificationFailed(userId, jobId, errorMsg) {
    if (!SUPABASE_URL || !userId || !jobId) return null;
    try {
        const now = new Date().toISOString();
        const payload = {
            status: 'failed',
            error_msg: String(errorMsg || '').slice(0, 1000),
            updated_at: now
        };
        const filterPath = deliveryFilterPath(userId, jobId);
        const updated = await apiRequest('PATCH', filterPath, payload, 'return=representation');
        if (Array.isArray(updated) && updated.length > 0) {
            return updated;
        }
        return await apiRequest('POST', '/rest/v1/job_notification_deliveries', {
            user_id: userId,
            job_id: jobId,
            channel: 'telegram',
            ...payload
        });
    } catch (e) {
        console.warn('⚠️ DB record delivery failure failed:', e.message);
        return null;
    }
}

function deliveryFilterPath(userId, jobId) {
    const params = [
        `user_id=eq.${encodeURIComponent(userId)}`,
        `job_id=eq.${encodeURIComponent(jobId)}`,
        'channel=eq.telegram'
    ].join('&');
    return `/rest/v1/job_notification_deliveries?${params}`;
}

async function listPendingJobNotificationTargets({ recentDays = 60, perUserLimit = 5 } = {}) {
    if (!SUPABASE_URL || perUserLimit <= 0 || recentDays <= 0) return [];
    try {
        const cutoff = new Date(Date.now() - recentDays * 24 * 60 * 60 * 1000).toISOString();
        const [users, preferences, jobs, deliveries] = await Promise.all([
            apiRequest('GET', '/rest/v1/users?select=id,telegram_id'),
            apiRequest('GET', '/rest/v1/user_job_preferences?select=*'),
            apiRequest('GET', `/rest/v1/jobs?created_at=gte.${encodeURIComponent(cutoff)}&select=*&order=created_at.desc`),
            apiRequest('GET', '/rest/v1/job_notification_deliveries?channel=eq.telegram&status=eq.sent&select=user_id,job_id')
        ]);

        if (!Array.isArray(users) || !Array.isArray(preferences) || !Array.isArray(jobs)) {
            return [];
        }

        const preferenceByUser = new Map(preferences.map(pref => [pref.user_id, pref]));
        const delivered = new Set(Array.isArray(deliveries) ? deliveries.map(row => `${row.user_id}:${row.job_id}`) : []);
        const usersWithDeliveryHistory = new Set(Array.isArray(deliveries) ? deliveries.map(row => row.user_id) : []);
        const targets = [];

        for (const user of users.filter(user => user.id && user.telegram_id)) {
            if (usersWithDeliveryHistory.has(user.id)) continue;
            let count = 0;
            const pref = preferenceByUser.get(user.id);
            for (const job of jobs) {
                if (count >= perUserLimit) break;
                if (delivered.has(`${user.id}:${job.id}`)) continue;
                if (!jobMatchesPreference(job, pref)) continue;
                targets.push({ user, job });
                count++;
            }
        }
        return targets;
    } catch (e) {
        console.warn('⚠️ DB pending delivery lookup failed:', e.message);
        return [];
    }
}

function jobMatchesPreference(job, pref) {
    const levelRank = Number(job.level_rank);
    if (!Number.isFinite(levelRank)) return true;
    if (!pref) return true;
    if (Array.isArray(pref.level_ranks) && pref.level_ranks.length > 0) {
        return pref.level_ranks.map(Number).includes(levelRank);
    }
    const minRank = Number(pref.min_level_rank);
    const maxRaw = pref.max_level_rank;
    const maxRank = maxRaw === null || maxRaw === undefined || maxRaw === '' ? NaN : Number(maxRaw);
    const min = Number.isFinite(minRank) ? minRank : 0;
    const max = Number.isFinite(maxRank) ? maxRank : Infinity;
    return min <= levelRank && levelRank <= max;
}

/**
 * Auto-cleanup: delete jobs older than STALE_JOB_DAYS days.
 * Called once per scrape run.
 */
async function cleanupStaleJobs() {
    if (!SUPABASE_URL) return;
    try {
        const cutoff = new Date(Date.now() - STALE_JOB_DAYS * 24 * 60 * 60 * 1000).toISOString();
        const cutoffDate = cutoff.slice(0, 10);
        await apiRequest('DELETE', `/rest/v1/jobs?posted_at=gte.0000-00-00&posted_at=lt.${cutoffDate}`, null, '');
        await apiRequest('DELETE', `/rest/v1/jobs?created_at=lt.${cutoff}&or=(posted_at.is.null,posted_at.eq.,posted_at.eq.Recent,posted_at.eq.Unknown,posted_at.eq.N%2FA)`, null, '');
        console.log(`🧹 DB Cleanup: removed stale jobs older than ${STALE_JOB_DAYS} days.`);
    } catch (e) {
        console.warn('⚠️ DB cleanup failed:', e.message);
    }
}

/**
 * Returns true if DB mode is active (env vars are set).
 */
function isDBEnabled() {
    return !!(SUPABASE_URL && SUPABASE_SERVICE_KEY);
}

// ─── VERCEL ANALYTICS ───────────────────────────────────────────────────────

/**
 * Fetch the most recent Vercel analytics snapshot.
 * Returns the row object or null if none exists / DB unavailable.
 */
async function getLatestVercelSnapshot(targetKey = DEFAULT_VERCEL_TARGET_KEY, metricWindow = DEFAULT_ANALYTICS_METRIC_WINDOW) {
    if (!SUPABASE_URL) return null;
    try {
        const path = `/rest/v1/vercel?select=*&target_key=eq.${encodeURIComponent(targetKey)}&metric_window=eq.${encodeURIComponent(metricWindow)}&order=scraped_at.desc&limit=1`;
        const result = await apiRequest('GET', path);
        return Array.isArray(result) && result.length > 0 ? result[0] : null;
    } catch (e) {
        console.warn('⚠️ DB getLatestVercelSnapshot failed:', e.message);
        return null;
    }
}

/**
 * Insert a new Vercel analytics snapshot row.
 * @param {Object} stats - { visitors, pageViews, bounceRate, topPages, referrers, countries, devices, os }
 */
async function saveVercelSnapshot(stats, metadata = {}) {
    if (!SUPABASE_URL) return null;
    try {
        const targetKey = metadata.targetKey || DEFAULT_VERCEL_TARGET_KEY;
        const metricWindow = metadata.metricWindow || DEFAULT_ANALYTICS_METRIC_WINDOW;
        const dataHash = metadata.dataHash || analyticsHash(stats);
        const payload = {
            target_key:   targetKey,
            metric_window: metricWindow,
            visitors:    stats.visitors    || null,
            page_views:  stats.pageViews   || null,
            bounce_rate: stats.bounceRate  || null,
            top_pages:   stats.topPages    || null,
            referrers:   stats.referrers   || null,
            countries:   stats.countries   || null,
            devices:     stats.devices     || null,
            os:          stats.os          || null,
            raw_json:    stats,
            data_hash:   dataHash,
        };
        const result = await apiRequest('POST', '/rest/v1/vercel', payload);
        return Array.isArray(result) && result[0] ? result[0] : null;
    } catch (e) {
        console.warn('⚠️ DB saveVercelSnapshot failed:', e.message);
        return null;
    }
}

// ─── CLOUDFLARE ANALYTICS ────────────────────────────────────────────────────

/**
 * Fetch the most recent Cloudflare analytics snapshot.
 * Returns { data_hash, last_sent_date, stats_json, total_requests } or null.
 */
async function getLatestCloudflareSnapshot(
    accountId = DEFAULT_CLOUDFLARE_ACCOUNT_ID,
    targetKey = DEFAULT_CLOUDFLARE_TARGET_KEY,
    metricWindow = DEFAULT_ANALYTICS_METRIC_WINDOW
) {
    if (!SUPABASE_URL) return null;
    try {
        const path = `/rest/v1/cloudflare?select=account_id,target_key,metric_window,data_hash,last_sent_date,stats_json,total_requests&account_id=eq.${encodeURIComponent(accountId)}&target_key=eq.${encodeURIComponent(targetKey)}&metric_window=eq.${encodeURIComponent(metricWindow)}&order=scraped_at.desc&limit=1`;
        const result = await apiRequest('GET', path);
        return Array.isArray(result) && result.length > 0 ? result[0] : null;
    } catch (e) {
        console.warn('⚠️ DB getLatestCloudflareSnapshot failed:', e.message);
        return null;
    }
}

/**
 * Insert a new Cloudflare analytics snapshot row.
 * @param {Object} params - { totalRequests, statsJson, dataHash, lastSentDate }
 */
async function saveCloudflareSnapshot({
    totalRequests,
    statsJson,
    dataHash,
    lastSentDate,
    accountId = DEFAULT_CLOUDFLARE_ACCOUNT_ID,
    targetKey = DEFAULT_CLOUDFLARE_TARGET_KEY,
    metricWindow = DEFAULT_ANALYTICS_METRIC_WINDOW
}) {
    if (!SUPABASE_URL) return null;
    try {
        const payload = {
            account_id:      accountId,
            target_key:      targetKey,
            metric_window:   metricWindow,
            total_requests: totalRequests || 0,
            stats_json:     statsJson     || {},
            data_hash:      dataHash      || analyticsHash(statsJson || {}),
            last_sent_date: lastSentDate  || new Date().toISOString().slice(0, 10),
        };
        const result = await apiRequest('POST', '/rest/v1/cloudflare', payload);
        return Array.isArray(result) && result[0] ? result[0] : null;
    } catch (e) {
        console.warn('⚠️ DB saveCloudflareSnapshot failed:', e.message);
        return null;
    }
}

// ─── SCRAPER INCIDENTS ────────────────────────────────────────────────────────

/**
 * Log a scraper incident (error, block, timeout) to the DB.
 * @param {string} platform       - e.g. 'vercel', 'itviec', 'cloudflare'
 * @param {string} incidentType   - e.g. 'cloudflare_block', 'timeout', 'login_required', 'error'
 * @param {string} [errorMsg]     - Optional error message
 * @param {string} [screenshotUrl]- Optional Supabase Storage public URL
 */
async function logIncident(platform, incidentType, errorMsg = null, screenshotUrl = null, contextJson = {}) {
    if (!SUPABASE_URL) return null;
    try {
        const payload = {
            platform,
            incident_type:   incidentType,
            error_msg:       errorMsg      || null,
            screenshot_url:  screenshotUrl || null,
            context_json:    contextJson   || {},
        };
        const result = await apiRequest('POST', '/rest/v1/scraper_incidents', payload);
        return Array.isArray(result) && result[0] ? result[0] : null;
    } catch (e) {
        console.warn('⚠️ DB logIncident failed:', e.message);
        return null;
    }
}

module.exports = {
    isJobSeen,
    saveJob,
    saveCandidateObservation,
    isCandidateObserved,
    getOrCreateUser,
    getAllUsers,
    getAllTargetUsers,
    getUsersForJobLevel,
    getTargetUsersForJobLevel,
    wasJobNotificationDelivered,
    recordJobNotificationSent,
    recordJobNotificationFailed,
    listPendingJobNotificationTargets,
    cleanupStaleJobs,
    isDBEnabled,
    // Analytics
    getLatestVercelSnapshot,
    saveVercelSnapshot,
    getLatestCloudflareSnapshot,
    saveCloudflareSnapshot,
    // Incidents
    logIncident,
    analyticsHash,
    analyticsObservationKey,
};

// ─── STORAGE ─────────────────────────────────────────────────────────────────

/**
 * Upload a local file to Supabase Storage and return the public URL.
 * @param {string} filepath - Path to the local file
 * @param {string} filename - Destination filename in the 'screenshots' bucket
 */
async function uploadScreenshot(filepath, filename) {
    if (!SUPABASE_URL || !SUPABASE_SERVICE_KEY) return null;
    try {
        const fs = require('fs');
        const content = fs.readFileSync(filepath);
        const url = new URL(`/storage/v1/object/screenshots/${filename}`, SUPABASE_URL);
        
        return new Promise((resolve) => {
            const options = {
                method: 'POST',
                hostname: url.hostname,
                port: url.port || 443,
                path: url.pathname,
                headers: {
                    'Content-Type': 'image/png',
                    'apikey': SUPABASE_SERVICE_KEY,
                    'Authorization': `Bearer ${SUPABASE_SERVICE_KEY}`,
                }
            };
            
            const req = https.request(options, (res) => {
                let data = '';
                res.on('data', chunk => data += chunk);
                res.on('end', () => {
                    if (res.statusCode === 200 || res.statusCode === 201) {
                        const publicUrl = `${SUPABASE_URL}/storage/v1/object/public/screenshots/${filename}`;
                        resolve(publicUrl);
                    } else {
                        console.warn(`⚠️ DB uploadScreenshot failed (${res.statusCode}): ${data}`);
                        resolve(null);
                    }
                });
            });
            req.on('error', (e) => {
                console.warn('⚠️ DB uploadScreenshot failed:', e.message);
                resolve(null);
            });
            req.write(content);
            req.end();
        });
    } catch (e) {
        console.warn('⚠️ DB uploadScreenshot failed:', e.message);
        return null;
    }
}
module.exports.uploadScreenshot = uploadScreenshot;

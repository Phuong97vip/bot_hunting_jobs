/**
 * Job Filters - Scoring and filtering logic
 */

const CONFIG = require('../config');
const { getJobFreshnessInfo } = require('../utils/date');
const HANOI_REGEX = /\b(hn|hanoi|ha noi|thu do|ha noi city)\b/i;
const HCM_REGEX = /\b(hcm|ho chi minh|saigon|tphcm|hochiminh|tp hcm)\b/i;
const CANTHO_REGEX = /\b(can tho|cantho)\b/i;
const REMOTE_REGEX = /\b(remote|tu xa|từ xa|work from home|wfh)\b/i;
const GLOBAL_REGEX = /\b(global|worldwide|world wide|anywhere|from anywhere|international)\b/i;
const HIRING_SIGNAL_REGEX = /\b(we('| a)?re hiring|now hiring|is hiring|#hiring|hiring for|job opening|open position|vacancy|vacancies|recruit(ing|er)?|apply now|send (your )?(cv|resume)|jd\b|join our team|headcount|tuy[eê]n|tuy[eê]n d[uụ]ng|c[oơ] h[oộ]i vi[eệ]c l[aà]m|vi[eệ]c l[aà]m|urgent hire|opening for|looking for)\b/i;
const ROLE_SIGNAL_REGEX = /\b(golang|go\s+developer|go\s+backend|go\s+engineer|backend engineer|backend developer|software engineer|software developer|developer|engineer)\b/i;
const NON_JOB_DISCUSSION_REGEX = /\b(my pick|my take|thoughts on|thought on|roadmap|tutorial|tip[s]?|learn(?:ing)?|study|review|comparison|showcase|side project|portfolio|demo|boilerplate|template|sample code|code snippet|cheat sheet|resource[s]?|bookmark[s]?|vs\b)\b/i;
const CANDIDATE_SEEKING_REGEX = /\b(open to work|looking for (a )?job|seeking (a )?(job|role|opportunit)|find(ing)? (a )?job|need a job|need work|my cv|my resume|hire me|available for work)\b/i;

function normalizeFilterText(text) {
    return (text || '')
        .normalize('NFD')
        .replace(/[\u0300-\u036f]/g, '')
        .toLowerCase();
}

function hasHiringSignal(text) {
    const normalized = normalizeFilterText(text);
    return HIRING_SIGNAL_REGEX.test(normalized);
}

function hasRoleSignal(text) {
    const normalized = normalizeFilterText(text);
    return ROLE_SIGNAL_REGEX.test(normalized);
}

function looksLikeNonJobDiscussion(text) {
    const normalized = normalizeFilterText(text);
    return NON_JOB_DISCUSSION_REGEX.test(normalized);
}

function isCandidateSeekingPost(text) {
    const normalized = normalizeFilterText(text);
    return CANDIDATE_SEEKING_REGEX.test(normalized);
}

function looksLikeSocialHiringPost(text) {
    const normalized = normalizeFilterText(text);
    if (!normalized) return false;

    if (isCandidateSeekingPost(normalized) || looksLikeNonJobDiscussion(normalized)) {
        return false;
    }

    return hasHiringSignal(normalized) && hasRoleSignal(normalized);
}

function evaluateJob(job) {
    const text = normalizeFilterText(`${job.title} ${job.description || ''}`);
    const freshnessInfo = getJobFreshnessInfo(job.postedDate, {
        freshnessDays: CONFIG.jobFreshnessDays,
        allowUnknownRecent: true
    });
    const reasons = [];

    if (!CONFIG.keywordRegex.test(text)) reasons.push('missing_keyword');
    if (!freshnessInfo.isFresh) reasons.push('stale');

    return {
        include: reasons.length === 0,
        reasons,
        locationInfo: analyzeLocation(`${job.location || ''} ${job.title || ''} ${job.description || ''}`),
        freshnessInfo
    };
}

function analyzeLocation(text) {
    const normalized = normalizeFilterText(text);
    const isHanoi = HANOI_REGEX.test(normalized);
    const isHCM = HCM_REGEX.test(normalized);
    const isCanTho = CANTHO_REGEX.test(normalized);
    const isRemote = REMOTE_REGEX.test(normalized);
    const isGlobal = GLOBAL_REGEX.test(normalized);

    let preferredLocation = 'Unknown';
    if (isHCM) preferredLocation = 'HCM';
    else if (isCanTho) preferredLocation = 'Can Tho';
    else if (isRemote) preferredLocation = 'Remote';
    else if (isGlobal) preferredLocation = 'Global';
    else if (isHanoi) preferredLocation = 'Hanoi';

    return {
        normalized,
        isHanoi,
        isHCM,
        isCanTho,
        isRemote,
        isGlobal,
        hasPreferredLocation: isHCM || isCanTho || isRemote || isGlobal,
        preferredLocation
    };
}

/**
 * Calculate match score for a job (0-10)
 */
function calculateMatchScore(job) {
    let score = 0;
    const text = normalizeFilterText(`${job.title} ${job.description || ''} ${job.company}`);

    // Golang mention (+3)
    if (CONFIG.keywordRegex.test(text)) score += 3;

    // Location priority (+2 for primary, +1 for secondary)
    const location = (job.location || '').toLowerCase();
    if (CONFIG.locations.primary.some(l => location.includes(l))) score += 2;
    else if (CONFIG.locations.secondary.some(l => location.includes(l))) score += 1;

    // Tech stack bonus (+1) -> Added 'backend', 'fullstack'
    if (/\b(docker|kubernetes|aws|gcp|microservices|rest\s*api|grpc|backend|back-end|fullstack|full-stack)\b/i.test(text)) score += 1;

    return Math.min(score, 10);
}

/**
 * Check if job should be included based on criteria
 */
function shouldIncludeJob(job) {
    return evaluateJob(job).include;
}

/**
 * Check if a job was posted within valid years (current or previous year)
 * @param {string} dateStr - Date string like "31/01/2026" or "N/A"
 */
// Update to handle various formats and STRICT 60 days
function isRecentJob(dateStr) {
    return getJobFreshnessInfo(dateStr, {
        freshnessDays: CONFIG.jobFreshnessDays,
        allowUnknownRecent: true
    }).isFresh;
}

module.exports = {
    analyzeLocation,
    calculateMatchScore,
    evaluateJob,
    hasHiringSignal,
    hasRoleSignal,
    isRecentJob,
    isCandidateSeekingPost,
    looksLikeNonJobDiscussion,
    looksLikeSocialHiringPost,
    shouldIncludeJob
};

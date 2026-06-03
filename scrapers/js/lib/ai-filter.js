/**
 * AI Job Filter - Groq (Llama 3) + Regex Fallback
 * 
 * Priority:
 * 1. Groq (if GROQ_API_KEY set) - fast & accurate
 * 2. Regex fallback (always works)
 */

const Groq = require('groq-sdk');
const CONFIG = require('../config');
const { hasRoleSignal, looksLikeSocialHiringPost } = require('./filters');
const { classifySocialHiringPost } = require('./local-social-classifier');
const { classifyLocationPolicy } = require('./location-policy');
const db = require('./db');

// Initialize Groq if API key available
const groqApiKey = process.env.GROQ_API_KEY;
let groq = null;
if (groqApiKey) {
    groq = new Groq({ apiKey: groqApiKey });
}

function buildAIExcerpt(text, limit = 600) {
    const normalized = `${text || 'N/A'}`.replace(/\s+/g, ' ').trim();
    if (normalized.length <= limit) return normalized;

    const head = normalized.slice(0, Math.floor(limit / 2));
    const tail = normalized.slice(-Math.floor(limit / 2));
    return `${head} ... ${tail}`;
}

function sleep(ms) {
    return new Promise(resolve => setTimeout(resolve, ms));
}

function isRateLimitError(error) {
    return error?.status === 429 || /rate_limit|429|Rate limit/i.test(error?.message || '');
}

async function createGroqCompletionWithRetry(request, maxAttempts = 4) {
    let lastError;
    for (let attempt = 0; attempt < maxAttempts; attempt++) {
        try {
            return await groq.chat.completions.create(request);
        } catch (error) {
            lastError = error;
            if (!isRateLimitError(error) || attempt === maxAttempts - 1) {
                throw error;
            }
            const delayMs = (2 ** attempt) * 2000;
            console.log(`  ⏳ Groq rate limited; retrying in ${(delayMs / 1000).toFixed(0)}s...`);
            await sleep(delayMs);
        }
    }
    throw lastError;
}

function jobKey(job, index) {
    return job.id || job.url || `job-${index}`;
}

function isGroqBypassedSource(job) {
    return (job?.source || '').trim().toLowerCase() === 'vietnamworks';
}

function isStructuredJobBoardSource(job) {
    return ['itviec', 'vietnamworks', 'linkedin', 'topdev', 'topcv'].includes((job?.source || '').trim().toLowerCase());
}

function shouldApplyAIField(job, currentValue) {
    if (!isStructuredJobBoardSource(job)) return true;
    const value = `${currentValue || ''}`.trim().toLowerCase();
    return !value || value === 'unknown' || value === 'n/a' || value === 'na' || value === 'recent';
}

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
            return '';
    }
}

function buildAIJobPayload(job, index) {
    return {
        id: index,
        source: job.source,
        title: job.title?.slice(0, 120) || 'N/A',
        location: job.location || 'Unknown',
        postedDate: job.postedDate || 'Unknown',
        company: job.company || 'Unknown',
        salary: job.salary || 'Unknown',
        url: job.url || '',
        techStack: job.techStack || 'Unknown',
        description: buildAIExcerpt(job.description || job.preview || 'N/A')
    };
}

function applyAIResult(job, result) {
    if (result.location && shouldApplyAIField(job, job.location)) job.location = result.location;
    if (result.postedDate && shouldApplyAIField(job, job.postedDate)) job.postedDate = result.postedDate;
    if (result.techStack && shouldApplyAIField(job, job.techStack)) job.techStack = result.techStack;
    if (result.score) job.matchScore = result.score;
    if (result.levelCode) job.levelCode = normalizeLevelCode(result.levelCode);
    if (Number.isFinite(result.levelRank)) job.levelRank = result.levelRank;
    if (result.levelEvidence) job.levelEvidence = result.levelEvidence;
    if (Number.isFinite(result.levelConfidence)) job.levelConfidence = result.levelConfidence;
    job.aiValidation = {
        reason: result.reason || 'AI',
        source: result.source || 'groq'
    };
}

function optionalNumber(value) {
    if (value === null || value === undefined || value === '') return undefined;
    const parsed = Number(value);
    return Number.isFinite(parsed) ? parsed : undefined;
}

async function saveSocialHiringReject(job, localResult, text) {
    await db.saveCandidateObservation({
        source: job.source || 'unknown',
        externalId: job.url || job.id,
        url: job.url || '',
        rawText: text,
        rawPayload: job,
        title: job.title || '',
        company: job.company || '',
        location: job.location || '',
        salary: job.salary || '',
        postedDate: job.postedDate || '',
        techStack: job.techStack || '',
        stage: 'social_hiring',
        decision: 'reject',
        reason: 'fasttext_not_hiring',
        modelName: 'social-hiring-fasttext',
        modelInput: text,
        modelOutput: localResult,
        modelConfidence: localResult?.confidence
    });
}

async function saveGroqReject(job, result) {
    const text = job.description || job.preview || job.title || '';
    await db.saveCandidateObservation({
        source: job.source || 'unknown',
        externalId: job.url || job.id,
        url: job.url || '',
        rawText: text,
        rawPayload: job,
        title: job.title || '',
        company: job.company || '',
        location: result.location || job.location || '',
        salary: job.salary || '',
        postedDate: result.postedDate || job.postedDate || '',
        techStack: result.techStack || job.techStack || '',
        stage: 'social_hiring',
        decision: 'reject',
        reason: result.reason || 'groq_reject',
        modelName: 'groq-social-job-validator',
        modelInput: text,
        modelOutput: result,
        modelConfidence: Number.isFinite(result.score) ? result.score / 10 : null
    });
}

function buildLocationPolicyInput(job) {
    return [
        job?.title,
        job?.company,
        job?.location,
        job?.description || job?.preview,
        job?.source
    ].filter(Boolean).join('\n');
}

function maxLocationPolicyConfidence(labels = {}) {
    const scores = Object.values(labels).filter(Number.isFinite);
    return scores.length > 0 ? Math.max(...scores) : null;
}

async function saveLocationPolicyObservation(job, result, text) {
    await db.saveCandidateObservation({
        source: job.source || 'unknown',
        externalId: job.url || job.id,
        url: job.url || '',
        rawText: job.description || job.preview || job.title || text || '',
        rawPayload: job,
        title: job.title || '',
        company: job.company || '',
        location: job.location || '',
        salary: job.salary || '',
        postedDate: job.postedDate || '',
        techStack: job.techStack || '',
        stage: 'location_policy',
        decision: result?.decision || 'unknown',
        reason: `shadow_${result?.decision || 'unknown'}`,
        modelName: 'location-policy',
        modelVersion: 'fasttext-v1',
        modelInput: text,
        modelOutput: result || {},
        modelConfidence: maxLocationPolicyConfidence(result?.labels || {})
    });
}

async function observeLocationPolicy(job) {
    const text = buildLocationPolicyInput(job);
    const result = classifyLocationPolicy(text);
    await saveLocationPolicyObservation(job, result, text);
    return result;
}

/**
 * Batch validate ALL jobs from ALL platforms with ONE API call
 */
async function batchValidateJobsWithAI(jobs) {
    const results = new Map();

    // Regex fallback function
    const regexValidate = async (job) => {
        const text = `${job.title} ${job.description || ''} ${job.company || ''}`.toLowerCase();
        const source = (job.source || '').toLowerCase();

        // LinkedIn posts - already filtered by scraper, trust the score
        if (source.includes('linkedin')) {
            // Jobs already passed scraper filter with score 8 - trust them
            return {
                isValid: true,
                score: job.matchScore || 8,
                reason: 'linkedin-pre-filtered'
            };
        }

        const golangPatterns = /\b(golang|go\s*developer|go\s*backend|go\s*engineer|go\s*programming)\b/i;
        const hasGolang = golangPatterns.test(text);
        const socialSource = source.includes('threads') || source.includes('twitter') || source.includes('facebook');
        const heuristicHiring = socialSource ? looksLikeSocialHiringPost(text) : true;
        const localResult = socialSource ? classifySocialHiringPost(text) : null;
        const localReject = socialSource && localResult && !localResult.isHiring && localResult.confidence > 0.6;
        const localHiring = socialSource ? (localResult?.isHiring && hasRoleSignal(text)) : true;
        const isHiring = socialSource ? (heuristicHiring && !localReject && localHiring) : true;

        if (localReject) {
            await saveSocialHiringReject(job, localResult, text);
        }

        let score = 3;
        if (isHiring) score += 3;
        if (hasGolang) score += 3;
        if (isHiring && hasGolang) score = 8;
        if (socialSource && localResult && !isHiring) {
            score = Math.min(score, 4);
        }

        return {
            isValid: hasGolang && score >= 6,
            score: Math.min(10, score),
            reason: isHiring
                ? (heuristicHiring ? 'regex' : 'local-social-model')
                : 'regex-non-job-post'
        };
    };

    if (!jobs || jobs.length === 0) {
        return results;
    }

    console.log(`\n🤖 AI Validation: Processing ${jobs.length} jobs...`);

    // Shadow-only local location policy pass. Persist all decisions for model
    // training review; Groq remains the final validation/location authority.
    for (const job of jobs) {
        await observeLocationPolicy(job);
    }

    for (let i = 0; i < jobs.length; i++) {
        if (!isGroqBypassedSource(jobs[i])) continue;
        results.set(jobKey(jobs[i], i), {
            isValid: true,
            score: jobs[i].matchScore || 8,
            reason: 'vietnamworks-prevalidated',
            source: 'trusted-platform'
        });
    }

    const groqJobs = jobs.filter(job => !isGroqBypassedSource(job));

    // Try Groq if available
    let groqSucceeded = false;
    if (groq && groqJobs.length > 0) {
        try {
            console.log(`  📤 Sending batches of 5 jobs to Groq (Llama3-70b); bypassed ${jobs.length - groqJobs.length} VietnamWorks job(s)...`);

            const systemPrompt = `Validate Go job candidates. Keep only Go/Golang software jobs in Remote/Global/HCM/Saigon/Can Tho/Unknown; reject explicit outside-only locations and non-Go roles. Never reject by seniority. For structured job-board sources such as ITViec, VietnamWorks, LinkedIn, TopDev, and TopCV, preserve input location, postedDate, and techStack when provided; only infer missing fields and job level. Extract level intern=0 fresher=1 junior=2 mid=3 senior=4 lead=5 manager=6 unknown=null; if multiple levels choose the lowest explicit one. Return JSON only, exactly one object per input id: {"jobs":[{"id":0,"status":"accepted|rejected","isValid":true,"score":9,"reason":"clear_golang_hiring|location_policy_reject|not_golang|target_fit_reject","location":"Remote","postedDate":"2026-05-27","techStack":"Go, AWS","levelCode":"junior","levelRank":2,"levelEvidence":"Junior Go Engineer","levelConfidence":0.91}]}`;

            for (let start = 0; start < groqJobs.length; start += 5) {
                const chunk = groqJobs.slice(start, start + 5);
                const jobList = JSON.stringify(chunk.map(buildAIJobPayload), null, 2);

                const completion = await createGroqCompletionWithRetry({
                    messages: [
                        { role: "system", content: systemPrompt },
                        { role: "user", content: `Analyze this JSON array of jobs:\n${jobList}` }
                    ],
                    model: "llama-3.3-70b-versatile",
                    temperature: 0.1,
                    max_tokens: 900,
                    response_format: { type: "json_object" }
                });

                const responseText = completion.choices[0]?.message?.content;
                const json = JSON.parse(responseText || '{}');
                const parsed = Array.isArray(json.jobs)
                    ? json.jobs
                    : Object.values(json).find(value => Array.isArray(value)) || [];

                const chunkResultByID = new Map();
                for (const item of parsed) {
                    const idx = parseInt(item.id);
                    if (idx >= 0 && idx < chunk.length) {
                        chunkResultByID.set(idx, {
                            status: item.status || (item.isValid === true ? 'accepted' : 'rejected'),
                            isValid: item.status ? item.status === 'accepted' : item.isValid === true,
                            score: Math.min(10, Math.max(1, parseInt(item.score) || 5)),
                            reason: item.reason || 'AI',
                            location: item.location,
                            postedDate: item.postedDate,
                            techStack: item.techStack,
                            levelCode: item.levelCode || item.level_code,
                            levelRank: optionalNumber(item.levelRank ?? item.level_rank),
                            levelEvidence: item.levelEvidence || item.level_evidence,
                            levelConfidence: optionalNumber(item.levelConfidence ?? item.level_confidence),
                            source: 'groq'
                        });
                    }
                }

                for (let i = 0; i < chunk.length; i++) {
                    const key = jobKey(chunk[i], start + i);
                    results.set(key, chunkResultByID.get(i) || {
                        status: 'rejected',
                        isValid: false,
                        score: 1,
                        reason: 'missing_groq_decision',
                        source: 'groq'
                    });
                }
            }
            groqSucceeded = true;
            console.log(`  ✅ Groq validated ${results.size}/${jobs.length} jobs`);

        } catch (error) {
            console.log(`  ⚠️ Groq Error: ${error.message}`);
            console.log('  🔧 Falling back to regex validation');
        }
    } else if (!groq) {
        console.log('  🔧 Using regex validation (no GROQ_API_KEY)');
    } else {
        groqSucceeded = true;
        console.log('  ⏭️ Groq skipped: all jobs are trusted platform jobs');
    }

    // Fill missing with regex fallback
    for (let i = 0; i < jobs.length; i++) {
        const job = jobs[i];
        const key = jobKey(job, i);
        if (!results.has(key)) {
            results.set(key, await regexValidate(job));
        } else if (!groqSucceeded && results.get(key)?.source !== 'trusted-platform') {
            results.set(key, await regexValidate(job));
        }
    }

    for (let i = 0; i < jobs.length; i++) {
        const result = results.get(jobKey(jobs[i], i));
        if (result?.isValid) {
            applyAIResult(jobs[i], result);
        } else if (result?.source === 'groq') {
            await saveGroqReject(jobs[i], result);
        }
    }

    // Summary
    const validCount = [...results.values()].filter(r => r.isValid).length;
    const aiCount = [...results.values()].filter(r => r.reason === 'AI' || (r.reason && !r.reason.includes('regex'))).length;

    console.log(`  📊 Result: ${validCount}/${jobs.length} valid (AI/Trusted: ${aiCount})`);

    return results;
}

module.exports = { batchValidateJobsWithAI };

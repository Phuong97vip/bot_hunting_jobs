const fs = require('fs');
const path = require('path');
const { execFileSync } = require('child_process');

const JOB_HUNTER_ROOT = path.join(__dirname, '..', '..', '..');
const PYTHON_BIN = process.env.LOCATION_POLICY_PYTHON || process.env.SOCIAL_HIRING_PYTHON || 'python3';
const PREDICT_SCRIPT = process.env.LOCATION_POLICY_PREDICT_SCRIPT
    || path.join(__dirname, '..', 'python', 'location_policy_predict.py');
const OBSERVATION_LOG = process.env.LOCATION_POLICY_OBSERVATION_LOG
    || path.join(JOB_HUNTER_ROOT, 'logs', 'location-policy-observations.jsonl');

function hasRuntime() {
    return fs.existsSync(PREDICT_SCRIPT);
}

function maxScore(labels = {}, keys = null) {
    const entries = keys ? keys.map(key => labels[key] || 0) : Object.values(labels);
    return entries.length > 0 ? Math.max(...entries) : 0;
}

function shouldLogObservation(result) {
    const labels = result?.labels || {};
    const topScore = maxScore(labels);
    const allowScore = maxScore(labels, ['allow_remote', 'allow_global', 'allow_hcm', 'allow_cantho']);
    const rejectScore = maxScore(labels, ['hanoi_only', 'other_only']);
    return result?.decision === 'unknown'
        || (topScore >= 0.35 && topScore < 0.65)
        || (allowScore >= 0.45 && rejectScore >= 0.45);
}

function logObservation(text, result, reason = 'low_confidence') {
    if (!shouldLogObservation(result)) return;
    try {
        fs.mkdirSync(path.dirname(OBSERVATION_LOG), { recursive: true });
        fs.appendFileSync(OBSERVATION_LOG, JSON.stringify({
            created_at: new Date().toISOString(),
            reason,
            source: 'js',
            decision: result.decision,
            display: result.display,
            labels: result.labels,
            text: String(text || '').slice(0, 1000)
        }) + '\n');
    } catch (_) {
        // Observability must never break scraping.
    }
}

function classifyLocationPolicy(text, threshold = 0.5) {
    if (!hasRuntime()) {
        return {
            labels: {},
            decision: 'unknown',
            display: 'Unknown',
            source: 'missing-location-policy-runtime'
        };
    }

    try {
        const raw = execFileSync(
            PYTHON_BIN,
            [PREDICT_SCRIPT],
            {
                cwd: JOB_HUNTER_ROOT,
                env: {
                    ...process.env,
                    JOB_HUNTER_ROOT
                },
                input: JSON.stringify({ text, threshold }),
                encoding: 'utf8',
                stdio: ['pipe', 'pipe', 'ignore'],
                timeout: 2500,
                maxBuffer: 1024 * 1024
            }
        ).trim();
        const result = JSON.parse(raw || '{}');
        const normalized = {
            labels: result.labels || {},
            decision: result.decision || 'unknown',
            display: result.display || 'Unknown',
            source: result.source || 'fasttext-location-policy'
        };
        logObservation(text, normalized);
        return normalized;
    } catch (error) {
        const fallback = {
            labels: {},
            decision: 'unknown',
            display: 'Unknown',
            source: 'location-policy-error',
            error: error.message
        };
        logObservation(text, fallback, 'classifier_error');
        return fallback;
    }
}

function applyLocationPolicyToJob(job) {
    if (!job) return true;

    const text = [
        job.title,
        job.company,
        job.location,
        job.description,
        job.source
    ].filter(Boolean).join('\n');
    const result = classifyLocationPolicy(text);
    job.locationPolicy = result;

    if (result.decision === 'reject') {
        console.log(`      👀 Shadow location policy would reject ${job.source || 'job'} "${job.title || 'Unknown'}": ${result.display || 'Unknown'}`);
    }

    return true;
}

module.exports = {
    classifyLocationPolicy,
    applyLocationPolicyToJob
};

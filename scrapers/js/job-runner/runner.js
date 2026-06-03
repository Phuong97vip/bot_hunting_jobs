const { evaluateJob } = require('../lib/filters');
const { batchValidateJobsWithAI } = require('../lib/ai-filter');
const { randomDelay } = require('../lib/stealth');
const { collectTaskResults } = require('./tasks');
const db = require('../lib/db');

async function runJobHunter({
    context,
    page,
    reporter,
    runPolicy,
    runState,
    telemetry,
    healthTracker = null,
    collectTaskResultsFn = collectTaskResults,
    delayFn = randomDelay
}) {
    const taskResults = await collectTaskResultsFn({ context, page, reporter, runPolicy, runState });
    let allRawJobs = [];

    for (const taskResult of taskResults) {
        telemetry.recordTaskResult(taskResult);

        if (taskResult.staleUrls.length > 0) {
            runState.queueSeenEntries(taskResult.staleUrls, 'stale');
            telemetry.incrementDropReason('stale', taskResult.staleUrls.length);
        }

        if (taskResult.status !== 'failed' && taskResult.status !== 'skipped' && taskResult.rawJobs.length > 0) {
            allRawJobs = allRawJobs.concat(taskResult.rawJobs);
        }
    }

    telemetry.setPipelineCounts({ rawJobs: allRawJobs.length });

    if (healthTracker) {
        const alerts = healthTracker.updateFromTaskResults(taskResults);
        for (const alert of alerts) {
            telemetry.recordHealthAlert(alert);
            if (!runPolicy.isDryRun) {
                await reporter.sendStatus(`⚠️ Platform health alert: ${alert.message}`);
            }
        }
    }

    console.log(`\n📦 Total raw jobs collected: ${allRawJobs.length}`);

    const initialCount = allRawJobs.length;
    const validatedJobs = [];
    
    // BEST PRACTICE: Filter then Save
    // We use deterministic regex-based filtering (evaluateJob)
    for (const job of allRawJobs) {
        const evaluation = evaluateJob(job);
        if (evaluation.include) {
            validatedJobs.push(job);
        } else {
            for (const reason of evaluation.reasons) {
                telemetry.incrementDropReason(reason);
            }
        }
    }

    telemetry.setPipelineCounts({ filteredJobs: validatedJobs.length });
    console.log(`\n🧹 Filtering (Regex): ${initialCount} -> ${validatedJobs.length} jobs (removed non-Go/stale only)`);

    const unseenCandidates = [];
    for (const job of validatedJobs) {
        if (runState.seenJobs.has(job.url)) {
            telemetry.incrementDropReason('seen');
            continue;
        }
        if (db.isDBEnabled() && await db.isJobSeen(job.url)) {
            telemetry.incrementDropReason('seen');
            continue;
        }
        unseenCandidates.push(job);
    }
    telemetry.setPipelineCounts({ unseenJobs: unseenCandidates.length });
    console.log(`\nDeduplication before AI: ${validatedJobs.length} valid -> ${unseenCandidates.length} unseen jobs`);

    if (unseenCandidates.length === 0) {
        console.log('No new unseen jobs to process.');
        if (!runPolicy.isDryRun && db.isDBEnabled()) {
            await runBackfill(reporter);
        }
        telemetry.printTaskSummary();
        return {
            taskResults,
            allRawJobs,
            unseenJobs: [],
            validatedNewJobs: [],
            hadNoUnseenJobs: true
        };
    }

    let aiValidatedJobs = unseenCandidates;
    if (!runPolicy.skipAI) {
        unseenCandidates.forEach((job, index) => {
            if (!job.id) {
                job.id = job.url || `job-${index}`;
            }
        });

        const aiResults = await batchValidateJobsWithAI(unseenCandidates);
        aiValidatedJobs = unseenCandidates.filter((job, index) => {
            const key = job.id || job.url || `job-${index}`;
            const result = aiResults.get(key);
            if (result?.isValid) {
                return true;
            }
            telemetry.incrementDropReason(result?.reason || 'ai_reject');
            return false;
        });

        telemetry.setPipelineCounts({ filteredJobs: aiValidatedJobs.length });
        console.log(`\n🧠 Groq validation/location enrichment: ${unseenCandidates.length} -> ${aiValidatedJobs.length} jobs`);
    }

    const unseenJobs = [];
    for (const job of aiValidatedJobs) {
        if (runState.seenJobs.has(job.url)) {
            telemetry.incrementDropReason('seen');
            continue;
        }
        unseenJobs.push(job);
    }
    telemetry.setPipelineCounts({ unseenJobs: unseenJobs.length });
    console.log(`\n🔍 Deduplication: ${aiValidatedJobs.length} valid -> ${unseenJobs.length} unseen jobs`);

    if (unseenJobs.length === 0) {
        console.log('ℹ️ No new unseen jobs to process.');
        if (!runPolicy.isDryRun && db.isDBEnabled()) {
            await runBackfill(reporter);
        }
        telemetry.printTaskSummary();
        return {
            taskResults,
            allRawJobs,
            unseenJobs: [],
            validatedNewJobs: [],
            hadNoUnseenJobs: true
        };
    }

    // Process and Persist New Jobs
    const sentUrls = [];
    for (const job of unseenJobs) {
        console.log(`  [Valid] ${job.title?.slice(0, 50)} @ ${job.company}`);

        if (!runPolicy.isDryRun) {
            // 1. Save to Supabase DB (Persistence)
            const dbJob = await db.saveJob(job);
            if (dbJob) {
                console.log(`  💾 Saved to DB (id: ${dbJob.id})`);
            }

            // 2. Send to Telegram (Notification)
            await reporter.sendJobReport(job, dbJob);
            await delayFn(500, 1000);
        }

        sentUrls.push(job.url);
    }

    runState.queueSeenEntries(sentUrls, 'sent');
    telemetry.setPipelineCounts({ sentJobs: unseenJobs.length });
    if (!runPolicy.isDryRun && db.isDBEnabled()) {
        await runBackfill(reporter);
    }
    await reporter.sendStatus(`✅ Found ${unseenJobs.length} new valid jobs (saved to DB & sent to Telegram).`);
    telemetry.printTaskSummary();

    return {
        taskResults,
        allRawJobs,
        unseenJobs,
        validatedNewJobs: unseenJobs,
        hadNoUnseenJobs: false
    };
}

async function runBackfill(reporter) {
    const recentDays = intEnv('JOB_BACKFILL_RECENT_DAYS', 60);
    const perUserLimit = intEnv('JOB_BACKFILL_PER_USER_LIMIT', 5);
    if (recentDays <= 0 || perUserLimit <= 0 || typeof reporter.backfillPendingJobs !== 'function') {
        return;
    }
    await reporter.backfillPendingJobs({ recentDays, perUserLimit });
}

function intEnv(key, fallback) {
    const value = Number(process.env[key]);
    return Number.isInteger(value) ? value : fallback;
}

module.exports = { runJobHunter };

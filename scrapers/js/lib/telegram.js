/**
 * Telegram Reporter - Handles all Telegram notifications
 */

const TelegramBot = require('node-telegram-bot-api');

const { formatDateTime } = require('../utils/date');

const TELEGRAM_MESSAGE_LIMIT = 4000;
const TELEGRAM_CAPTION_LIMIT = 900;

const db = require('./db');

class TelegramReporter {
    constructor() {
        this.bot = new TelegramBot(process.env.TELEGRAM_BOT_TOKEN, { polling: false });
        this.chatId = process.env.TELEGRAM_CHAT_ID;
        this.waitingForConfirmation = false;
    }

    async sendJobReport(job, dbJob = null) {
        const message = this.formatJobMessage(job);
        const inlineKeyboard = this.jobInlineKeyboard(job);

        let targetUsers = [];
        try {
            targetUsers = await db.getTargetUsersForJobLevel(job.levelRank);
        } catch (e) {
            console.error('⚠️ Failed to load target users from DB for JS reporter:', e.message);
        }

        if (!targetUsers || targetUsers.length === 0) {
            if (db.isDBEnabled()) {
                console.log(`📭 No subscribers match job "${job.title}" level preference; skipping notification.`);
                return;
            }
            if (this.chatId) {
                targetUsers = [{ telegram_id: parseInt(this.chatId, 10) }];
            }
        }

        for (const user of targetUsers) {
            await this.sendJobToUser(user, job, dbJob, message, inlineKeyboard);
            await new Promise(r => setTimeout(r, 200));
        }
    }

    formatJobMessage(job) {
        return [
            `🏢 *${this.escapeMarkdown(job.company)}*`,
            `🔗 [View Job](${job.url})`,
            job.salary ? `💰 ${this.escapeMarkdown(job.salary)}` : '',
            `📝 ${this.escapeMarkdown(job.techStack || 'N/A')}`,
            `📍 ${this.escapeMarkdown(job.location || 'N/A')}`,
            job.postedDate ? `📅 ${this.escapeMarkdown(job.postedDate)}` : '',
            job.levelCode ? `🎚️ Level: ${this.escapeMarkdown(job.levelCode)}` : '',
            // Add description for Facebook posts (serves as preview for manual search)
            (job.source === 'Facebook' && job.description) ? `📄 ${this.escapeMarkdown(job.description)}` : '',
            `🤖 Match Score: ${job.matchScore}/10`,
            `🔖 Source: ${job.source}`,
            `🕒 Found at: ${this.escapeMarkdown(formatDateTime())}`
        ].filter(Boolean).join('\n');
    }

    jobInlineKeyboard(job) {
        return {
            inline_keyboard: [
                [
                    { text: '🛠️ Refine CV', url: job.url },
                    { text: '🔗 View Job', url: job.url }
                ]
            ]
        };
    }

    async sendJobToUser(user, job, dbJob, message, inlineKeyboard) {
        const chatId = user.telegram_id || user;
        if (dbJob?.id && user.id && await db.wasJobNotificationDelivered(user.id, dbJob.id)) {
            console.log(`⏩ Job "${job.title}" already delivered to ${chatId}; skipping.`);
            return;
        }

        try {
            const sent = await this.bot.sendMessage(chatId, message, {
                parse_mode: 'Markdown',
                reply_markup: inlineKeyboard
            });
            if (dbJob?.id && user.id) {
                await db.recordJobNotificationSent(user.id, dbJob.id, sent?.message_id);
            }
        } catch (e) {
            console.error(`⚠️ Telegram send error to ${chatId}:`, e.message);
            if (dbJob?.id && user.id) {
                await db.recordJobNotificationFailed(user.id, dbJob.id, e.message);
            }
        }
    }

    async backfillPendingJobs({ recentDays = 60, perUserLimit = 5 } = {}) {
        const targets = await db.listPendingJobNotificationTargets({ recentDays, perUserLimit });
        if (!targets.length) {
            console.log('📭 Backfill: no undelivered recent jobs.');
            return;
        }

        console.log(`📬 Backfill: sending ${targets.length} undelivered job notifications...`);
        for (const target of targets) {
            const job = this.jobFromDbRow(target.job);
            const message = this.formatJobMessage(job);
            const inlineKeyboard = this.jobInlineKeyboard(job);
            await this.sendJobToUser(target.user, job, target.job, message, inlineKeyboard);
            await new Promise(r => setTimeout(r, 200));
        }
    }

    jobFromDbRow(row) {
        return {
            id: row.id,
            source: row.source,
            title: row.title,
            company: row.company,
            url: row.url,
            location: row.location,
            salary: row.salary,
            techStack: 'N/A',
            description: row.description_raw,
            postedDate: row.posted_at,
            matchScore: row.match_score,
            levelCode: row.level_code,
            levelRank: Number.isFinite(Number(row.level_rank)) ? Number(row.level_rank) : undefined,
            levelConfidence: Number.isFinite(Number(row.level_confidence)) ? Number(row.level_confidence) : undefined,
            levelEvidence: row.level_evidence || ''
        };
    }

    async sendCaptchaAlert(screenshotPath) {
        await this.bot.sendMessage(this.chatId,
            '🚨 *CAPTCHA Detected!*\nPlease solve manually and reply `/proceed` to continue.',
            { parse_mode: 'Markdown' }
        );
        await this.bot.sendPhoto(this.chatId, screenshotPath);
        this.waitingForConfirmation = true;
    }

    async sendStatus(message) {
        await this.bot.sendMessage(this.chatId, this.truncateText(`ℹ️ ${message}`, TELEGRAM_MESSAGE_LIMIT));
    }

    async sendError(error) {
        await this.bot.sendMessage(this.chatId, this.truncateText(`❌ Error: ${error}`, TELEGRAM_MESSAGE_LIMIT));
    }

    async sendPhoto(photoPath, caption = '') {
        const fs = require('fs');
        if (!fs.existsSync(photoPath)) {
            console.error(`❌ Photo not found: ${photoPath}`);
            return;
        }

        const safeCaption = this.truncateText(caption, TELEGRAM_CAPTION_LIMIT);

        try {
            await this.bot.sendPhoto(this.chatId, photoPath, { caption: safeCaption });
        } catch (error) {
            if (error.message && error.message.includes('message caption is too long')) {
                const fallbackCaption = this.truncateText(safeCaption, 256);
                await this.bot.sendPhoto(this.chatId, photoPath, { caption: fallbackCaption });
                return;
            }
            throw error;
        }
    }

    escapeMarkdown(text) {
        return text.replace(/[_*[\]()~`>#+\-=|{}.!]/g, '\\$&');
    }

    truncateText(text, maxLength) {
        const normalized = `${text || ''}`.replace(/\r/g, '').trim();
        if (normalized.length <= maxLength) {
            return normalized;
        }

        return `${normalized.slice(0, maxLength - 3).trimEnd()}...`;
    }
}

module.exports = TelegramReporter;

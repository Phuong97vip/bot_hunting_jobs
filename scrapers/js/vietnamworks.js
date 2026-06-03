/**
 * VietnamWorks Scraper
 * Uses DOM-based scraping for the modern React interface
 */

const CONFIG = require('./config');
const { randomDelay, humanScroll, applyStealthSettings } = require('./lib/stealth');
const { calculateMatchScore, evaluateJob } = require('./lib/filters');
const ScreenshotDebugger = require('./lib/screenshot');

function cleanText(value) {
    return `${value || ''}`.replace(/\s+/g, ' ').trim();
}

function applyVietnamWorksLevel(job, levelText) {
    const rawLevel = cleanText(levelText);
    if (!rawLevel) return;

    const normalized = rawLevel.toLowerCase();
    let levelCode = '';
    let levelRank = null;
    if (normalized.includes('thực tập') || normalized.includes('intern')) {
        levelCode = 'intern';
        levelRank = 0;
    } else if (normalized.includes('mới tốt nghiệp') || normalized.includes('fresher')) {
        levelCode = 'fresher';
        levelRank = 1;
    } else if (normalized.includes('trưởng phòng') || normalized.includes('giám đốc') || normalized.includes('manager')) {
        levelCode = 'manager';
        levelRank = 6;
    } else if (normalized.includes('trưởng nhóm') || normalized.includes('lead')) {
        levelCode = 'lead';
        levelRank = 5;
    } else if (normalized.includes('senior') || normalized.includes('cao cấp')) {
        levelCode = 'senior';
        levelRank = 4;
    } else if (normalized.includes('junior')) {
        levelCode = 'junior';
        levelRank = 2;
    } else if (normalized.includes('nhân viên')) {
        levelCode = 'junior';
        levelRank = 2;
    }

    if (!levelCode) return;
    job.levelCode = levelCode;
    job.levelRank = levelRank;
    job.levelConfidence = 0.9;
    job.levelEvidence = `VietnamWorks CẤP BẬC: ${rawLevel}`;
    job.levelSource = 'vietnamworks';
}

async function enrichVietnamWorksDetail(detailPage, job) {
    if (!detailPage || !job?.url) return job;

    try {
        await detailPage.goto(job.url, { waitUntil: 'domcontentloaded', timeout: 60000 });
        await detailPage.waitForTimeout(1500);

        const showMore = detailPage.locator('button[aria-label="Xem thêm"], button:has-text("Xem thêm")').first();
        if (await showMore.count() > 0) {
            await showMore.click({ timeout: 3000 }).catch(() => {});
            await detailPage.waitForTimeout(800);
        }

        const detail = await detailPage.evaluate(() => {
            const clean = (value) => (value || '').replace(/\s+/g, ' ').trim();
            const bodyText = document.body?.innerText || '';
            const lines = bodyText.split(/\n+/).map(clean).filter(Boolean);

            const labelValue = (label) => {
                const normalizedLabel = label.toUpperCase();
                for (let i = 0; i < lines.length; i++) {
                    if (lines[i].toUpperCase() === normalizedLabel) {
                        return lines[i + 1] || '';
                    }
                }
                const re = new RegExp(`${label}\\s*\\n\\s*([^\\n]+)`, 'i');
                return bodyText.match(re)?.[1]?.trim() || '';
            };

            const cityPattern = /(Hà Nội|Ha Noi|Hồ Chí Minh|Ho Chi Minh|TP\.?\s*HCM|HCM|Sài Gòn|Sai Gon|Cần Thơ|Can Tho)/i;
            const cityMatchPattern = /(Hà Nội|Ha Noi|Hồ Chí Minh|Ho Chi Minh|TP\.?\s*HCM|HCM|Sài Gòn|Sai Gon|Cần Thơ|Can Tho)/gi;
            const cityCandidates = Array.from(document.querySelectorAll('span, div'))
                .map((element) => clean(element.innerText || element.textContent || ''))
                .filter((text) => text.length > 0 && text.length <= 80 && cityPattern.test(text))
                .filter((text) => !/việc làm|jobs|tuyển dụng|nhà tuyển dụng|ứng tuyển/i.test(text));
            const location = cityCandidates.find((text) => text.includes(',') || cityPattern.test(text))
                || Array.from(new Set((bodyText.match(cityMatchPattern) || []).map(clean))).slice(0, 3).join(', ');

            return {
                postedDate: labelValue('NGÀY ĐĂNG'),
                level: labelValue('CẤP BẬC'),
                industry: labelValue('NGÀNH NGHỀ'),
                techStack: labelValue('KỸ NĂNG'),
                minYears: labelValue('SỐ NĂM KINH NGHIỆM TỐI THIỂU'),
                workType: labelValue('LOẠI HÌNH LÀM VIỆC'),
                workDays: labelValue('NGÀY LÀM VIỆC'),
                workHours: labelValue('GIỜ LÀM VIỆC'),
                location,
                description: bodyText
            };
        });

        if (cleanText(detail.postedDate)) job.postedDate = cleanText(detail.postedDate);
        if (cleanText(detail.location)) job.location = cleanText(detail.location);
        if (cleanText(detail.techStack)) job.techStack = cleanText(detail.techStack);
        applyVietnamWorksLevel(job, detail.level);
        if (cleanText(detail.description)) {
            job.description = [
                `Salary: ${job.salary}`,
                `Location: ${job.location}`,
                `Posted: ${job.postedDate}`,
                `Level: ${cleanText(detail.level)}`,
                `Min years: ${cleanText(detail.minYears)}`,
                `Work type: ${cleanText(detail.workType)}`,
                `Work days: ${cleanText(detail.workDays)}`,
                `Work hours: ${cleanText(detail.workHours)}`,
                `Tags: ${job.techStack}`
            ].join(' | ') + `\n\n${detail.description}`;
        }
        console.log(`      📄 Detail extracted: posted="${job.postedDate}" location="${job.location}" tech="${job.techStack}"`);
    } catch (error) {
        console.log(`      ⚠️ VietnamWorks detail extraction failed: ${error.message}`);
    }

    return job;
}

async function scrapeVietnamWorks(page, reporter) {
    console.log('🇻🇳 Searching VietnamWorks...');
    
    const screenshotDebugger = new ScreenshotDebugger(reporter);
    const jobs = [];
    const seenUrls = new Set();
    
    try {
        await applyStealthSettings(page);
        
        // URL provided by user
        const searchUrl = `https://www.vietnamworks.com/viec-lam?q=golang&l=29.15&sortBy=date`;
        console.log(`  🔍 URL: ${searchUrl}`);
        
        await page.goto(searchUrl, { waitUntil: 'networkidle', timeout: 60000 });
        await randomDelay(3000, 5000);
        
        // Initial scroll to load cards
        await humanScroll(page);
        await randomDelay(1000, 2000);
        
        // Extract jobs
        const jobElements = await page.evaluate(() => {
            const results = [];
            // Container for job cards
            const cards = document.querySelectorAll('div.search_list.view_job_item');
            
            cards.forEach(card => {
                try {
                    // 1. Title and Link
                    const titleAnchor = card.querySelector('h2 a');
                    const title = titleAnchor?.innerText?.replace(/^Mới\s+/, '').trim();
                    const url = titleAnchor?.href;
                    
                    if (!title || !url) return;

                    // 2. Company Name
                    const companyAnchor = card.querySelector('div[class*="gUZzDT"] a, a[title][href*="/nha-tuyen-dung/"]');
                    const company = companyAnchor?.innerText?.trim() || 'Unknown Company';

                    // 3. Salary
                    const salarySpan = card.querySelector('span[class*="cfzaBi"]');
                    const salary = salarySpan?.innerText?.trim() || 'Thương lượng';

                    // 4. Location
                    const locationSpan = card.querySelector('span[class*="kVIiDJ"]');
                    const location = locationSpan?.innerText?.trim() || 'Unknown';

                    // 5. Posted Date
                    const dateText = card.querySelector('div[class*="cOFrSM"]')?.innerText?.trim() || 'Hôm nay';

                    // 6. Tech Tags
                    const techTags = Array.from(card.querySelectorAll('label[class*="jJOvRn"]'))
                        .map(lbl => lbl.title || lbl.innerText)
                        .filter(Boolean);

                    results.push({
                        title,
                        url,
                        company,
                        location,
                        salary,
                        dateText,
                        techTags
                    });
                } catch (e) {
                    // Skip malformed
                }
            });
            return results;
        });
        
        console.log(`  📦 Found ${jobElements.length} job cards`);

        const detailPage = await page.context().newPage();
        try {
        
        for (const item of jobElements) {
            if (seenUrls.has(item.url)) continue;
            seenUrls.add(item.url);
            
            console.log(`    🔍 Processing: ${item.title} | ${item.company}`);
            
            // Build the job object
            const tagsText = item.techTags.join(', ');
            const job = {
                title: item.title,
                company: item.company,
                url: item.url,
                description: `Salary: ${item.salary} | Tags: ${tagsText} | Posted: ${item.dateText}`,
                location: item.location,
                source: 'VietnamWorks',
                techStack: 'Golang',
                postedDate: item.dateText,
                salary: item.salary
            };

            await enrichVietnamWorksDetail(detailPage, job);

            // Use the central evaluation logic
            const evalResult = evaluateJob(job);
            
            // Special Case: If "Golang" is in tech tags, we override 'missing_keyword'
            const hasGolangTag = item.techTags.some(tag => /golang|go\b/i.test(tag));
            let isIncluded = evalResult.include;
            let finalReasons = evalResult.reasons;

            if (!isIncluded && finalReasons.includes('missing_keyword') && hasGolangTag) {
                finalReasons = finalReasons.filter(r => r !== 'missing_keyword');
                if (finalReasons.length === 0) {
                    isIncluded = true;
                }
            }

            if (!isIncluded) {
                console.log(`      ❌ Rejected: ${finalReasons.join(', ')}`);
                continue;
            }
            
            // Match score calculation
            job.matchScore = calculateMatchScore(job);
            jobs.push(job);
            
            console.log(`      ✅ Added! Score: ${job.matchScore}`);
            if (jobs.length >= 10) break; 
        }
        } finally {
            await detailPage.close();
        }
        
    } catch (error) {
        console.error('  ❌ VietnamWorks Scraper Error:', error.message);
        await screenshotDebugger.captureError(page, 'vietnamworks', error);
    }
    
    return {
        jobs,
        status: 'success',
        metrics: {
            scannedCount: seenUrls.size
        }
    };
}

module.exports = { scrapeVietnamWorks };

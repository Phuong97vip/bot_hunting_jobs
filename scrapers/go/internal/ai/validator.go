package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"go-version/internal/scraper"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
)

const groqValidationModel = "llama-3.3-70b-versatile"

type ValidationResult struct {
	Jobs []ValidatedJob `json:"jobs"`
}

type ValidatedJob struct {
	ID              int      `json:"id"`
	Status          string   `json:"status"`
	Reason          string   `json:"reason"`
	Location        string   `json:"location"`
	PostedDate      string   `json:"posted_date"`
	TechStack       string   `json:"tech_stack"`
	Score           int      `json:"score"`
	LevelCode       string   `json:"level_code"`
	LevelRank       *int     `json:"level_rank"`
	LevelEvidence   string   `json:"level_evidence"`
	LevelConfidence *float64 `json:"level_confidence"`
}

// ValidateSocialJobsBatch takes a slice of jobs, sends their descriptions to Groq in a single batch,
// and returns only the jobs that the AI deems as genuine job posts.
func (c *GrokClient) ValidateSocialJobsBatch(ctx context.Context, jobs []scraper.Job) ([]scraper.Job, error) {
	return c.ValidateSocialJobsBatchWithObservations(ctx, jobs, nil)
}

func (c *GrokClient) ValidateSocialJobsBatchWithObservations(ctx context.Context, jobs []scraper.Job, observer scraper.CandidateObservationSink) ([]scraper.Job, error) {
	if len(jobs) == 0 {
		return jobs, nil
	}

	const batchSize = 5
	var finalJobs []scraper.Job
	for start := 0; start < len(jobs); start += batchSize {
		end := start + batchSize
		if end > len(jobs) {
			end = len(jobs)
		}
		validated, err := c.validateSocialJobsChunk(ctx, jobs[start:end], observer)
		if err != nil {
			return nil, err
		}
		finalJobs = append(finalJobs, validated...)
	}

	return finalJobs, nil
}

func (c *GrokClient) validateSocialJobsChunk(ctx context.Context, jobs []scraper.Job, observer scraper.CandidateObservationSink) ([]scraper.Job, error) {
	if len(jobs) == 0 {
		return jobs, nil
	}

	// Shadow-only local location policy pass. Persist the local model output for
	// training review, but keep Groq as the final validation/location decision.
	scraper.ObserveLocationPolicyBatch(ctx, observer, jobs)

	// Prepare payload for AI
	type AIPost struct {
		ID          int    `json:"id"`
		Source      string `json:"source"`
		Title       string `json:"title"`
		Company     string `json:"company"`
		Location    string `json:"location"`
		PostedDate  string `json:"posted_date"`
		TechStack   string `json:"tech_stack"`
		Salary      string `json:"salary"`
		Description string `json:"description"`
	}

	var batch []AIPost
	for i, j := range jobs {
		text := buildAIExcerpt(j.Description, 650)
		batch = append(batch, AIPost{
			ID:          i,
			Source:      j.Source,
			Title:       j.Title,
			Company:     j.Company,
			Location:    j.Location,
			PostedDate:  j.PostedDate,
			TechStack:   j.Techstack,
			Salary:      j.Salary,
			Description: text,
		})
	}

	batchJSON, _ := json.Marshal(batch)

	prompt := fmt.Sprintf(`Validate these scraper job candidates.
Keep only Go/Golang software jobs that are Remote/Global/HCM/Saigon/Can Tho/Unknown location. Reject explicit outside-only locations and non-Go roles. Never reject by seniority. For structured job-board sources such as ITViec, VietnamWorks, LinkedIn, TopDev, and TopCV, preserve input location, posted_date, and tech_stack when provided; only infer missing fields and job level.
Extract level: intern=0 fresher=1 junior=2 mid=3 senior=4 lead=5 manager=6 unknown=null. If multiple levels, choose the lowest explicit one.
Return JSON only: {"jobs":[{"id":0,"status":"accepted|rejected","reason":"clear_golang_hiring|location_policy_reject|not_golang|target_fit_reject","location":"Remote","posted_date":"2026-05-27","tech_stack":"Go, AWS","score":9,"level_code":"junior","level_rank":2,"level_evidence":"Junior Go Engineer","level_confidence":0.91}]}
Return exactly one object per input id, including rejects. Input: %s`, string(batchJSON))

	reqBody := groqRequest{
		Model: groqValidationModel,
		Messages: []groqMessage{
			{Role: "system", Content: "You are a precise classifier. Always output strictly valid JSON conforming to the requested schema."},
			{Role: "user", Content: prompt},
		},
		Temperature: 0.1,
		MaxTokens:   900,
		JSONMode:    true,
	}

	// Because Groq supports response_format: {"type": "json_object"}
	reqBodyBytes, _ := json.Marshal(map[string]interface{}{
		"model":       reqBody.Model,
		"messages":    reqBody.Messages,
		"temperature": reqBody.Temperature,
		"max_tokens":  reqBody.MaxTokens,
		"response_format": map[string]string{
			"type": "json_object",
		},
	})

	log.Printf("    🧠 Sending batch of %d jobs to Groq AI for validation/location enrichment...", len(jobs))
	start := time.Now()

	body, err := c.doGroqCompletionWithRetry(ctx, reqBodyBytes)
	if err != nil {
		return nil, err
	}

	var groqResp groqResponse
	if err := json.Unmarshal(body, &groqResp); err != nil {
		return nil, err
	}

	if len(groqResp.Choices) == 0 {
		return nil, fmt.Errorf("no response from groq")
	}

	content := groqResp.Choices[0].Message.Content

	// Sometimes AI wraps JSON in markdown blocks
	content = strings.TrimPrefix(content, "```json")
	content = strings.TrimPrefix(content, "```")
	content = strings.TrimSuffix(content, "```")

	var result ValidationResult
	if err := json.Unmarshal([]byte(content), &result); err != nil {
		return nil, fmt.Errorf("failed to parse AI validation response: %v | Raw: %s", err, content)
	}

	log.Printf("    ✅ AI Validation took %v. AI returned %d/%d decisions.", time.Since(start), len(result.Jobs), len(jobs))

	// Map indices back to jobs
	validatedByIndex := make(map[int]ValidatedJob)
	for _, item := range result.Jobs {
		validatedByIndex[item.ID] = item
	}

	var finalJobs []scraper.Job
	for i, j := range jobs {
		if item, ok := validatedByIndex[i]; ok {
			if item.Status != "accepted" {
				saveGroqRejectObservation(ctx, observer, j, item)
				log.Printf("      ❌ AI Rejected: %s (%s)", j.Title, item.Reason)
				continue
			}
			if item.Location != "" && shouldApplyAIField(j.Source, j.Location) {
				j.Location = item.Location
			}
			if item.PostedDate != "" && shouldApplyAIField(j.Source, j.PostedDate) {
				j.PostedDate = item.PostedDate
			}
			if item.TechStack != "" && shouldApplyAIField(j.Source, j.Techstack) {
				j.Techstack = item.TechStack
			}
			if item.Score > 0 {
				j.MatchScore = item.Score
			}
			applyLevelResult(&j, item)
			finalJobs = append(finalJobs, j)
		} else {
			saveGroqRejectObservation(ctx, observer, j, ValidatedJob{
				ID:     i,
				Status: "rejected",
				Reason: "missing_groq_decision",
				Score:  1,
			})
			log.Printf("      ❌ AI Rejected: %s", j.Title)
		}
	}

	return finalJobs, nil
}

func buildAIExcerpt(text string, limit int) string {
	text = strings.Join(strings.Fields(text), " ")
	if len(text) <= limit {
		if text == "" {
			return "N/A"
		}
		return text
	}
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	half := limit / 2
	return string(runes[:half]) + " ... " + string(runes[len(runes)-half:])
}

func shouldApplyAIField(source, current string) bool {
	if !isStructuredJobBoardSource(source) {
		return true
	}
	value := strings.TrimSpace(strings.ToLower(current))
	return value == "" ||
		value == "unknown" ||
		value == "n/a" ||
		value == "na" ||
		value == "recent"
}

func isStructuredJobBoardSource(source string) bool {
	switch strings.ToLower(strings.TrimSpace(source)) {
	case "itviec", "vietnamworks", "linkedin", "topdev", "topcv":
		return true
	default:
		return false
	}
}

func (c *GrokClient) doGroqCompletionWithRetry(ctx context.Context, reqBody []byte) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		req, err := http.NewRequestWithContext(ctx, "POST", "https://api.groq.com/openai/v1/chat/completions", bytes.NewReader(reqBody))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
		req.Header.Set("Content-Type", "application/json")

		resp, err := c.httpClient.Do(req)
		if err != nil {
			return nil, err
		}
		body, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		if readErr != nil {
			return nil, readErr
		}
		if resp.StatusCode == http.StatusOK {
			return body, nil
		}
		lastErr = fmt.Errorf("groq api error (%d): %s", resp.StatusCode, string(body))
		if resp.StatusCode != http.StatusTooManyRequests || attempt == 3 {
			return nil, lastErr
		}
		delay := time.Duration(2<<attempt) * time.Second
		log.Printf("    ⏳ Groq rate limited; retrying in %s...", delay)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
		}
	}
	return nil, lastErr
}

func saveGroqRejectObservation(ctx context.Context, observer scraper.CandidateObservationSink, job scraper.Job, item ValidatedJob) {
	confidence := float64(item.Score) / 10
	output := map[string]any{
		"id":          item.ID,
		"status":      item.Status,
		"reason":      item.Reason,
		"location":    item.Location,
		"posted_date": item.PostedDate,
		"tech_stack":  item.TechStack,
		"score":       item.Score,
	}
	if item.LevelCode != "" {
		output["level_code"] = item.LevelCode
	}
	if item.LevelRank != nil {
		output["level_rank"] = *item.LevelRank
	}
	if item.LevelEvidence != "" {
		output["level_evidence"] = item.LevelEvidence
	}
	if item.LevelConfidence != nil {
		output["level_confidence"] = *item.LevelConfidence
	}
	if item.Location != "" {
		job.Location = item.Location
	}
	if item.PostedDate != "" {
		job.PostedDate = item.PostedDate
	}
	if item.TechStack != "" {
		job.Techstack = item.TechStack
	}
	applyLevelResult(&job, item)

	reason := strings.TrimSpace(item.Reason)
	if reason == "" {
		reason = "groq_reject"
	}
	scraper.SaveCandidateObservation(ctx, observer, scraper.NewModelObservation(
		job,
		scraper.ObservationStageSocialHiring,
		"reject",
		reason,
		"groq-social-job-validator",
		"",
		job.Description,
		output,
		&confidence,
	))
}

func applyLevelResult(job *scraper.Job, item ValidatedJob) {
	if code := normalizeLevelCode(item.LevelCode); code != "" {
		job.LevelCode = code
		job.LevelSource = "groq"
	}
	if item.LevelRank != nil {
		job.LevelRank = item.LevelRank
		job.LevelSource = "groq"
	}
	if item.LevelConfidence != nil {
		job.LevelConfidence = item.LevelConfidence
		job.LevelSource = "groq"
	}
	if item.LevelEvidence != "" {
		job.LevelEvidence = item.LevelEvidence
		job.LevelSource = "groq"
	}
}

func normalizeLevelCode(code string) string {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "intern", "internship", "trainee":
		return "intern"
	case "fresher", "entry", "entry_level", "entry-level", "new_grad", "new-grad", "graduate":
		return "fresher"
	case "junior", "jr":
		return "junior"
	case "mid", "middle", "intermediate":
		return "mid"
	case "senior", "sr":
		return "senior"
	case "lead", "tech_lead", "technical_lead", "principal", "staff":
		return "lead"
	case "manager", "engineering_manager":
		return "manager"
	default:
		return ""
	}
}

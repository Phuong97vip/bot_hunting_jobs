package scraper

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	neturl "net/url"
	"strings"

	"go-version/internal/models"
)

const (
	ObservationStageSocialHiring   = "social_hiring"
	ObservationStageLocationPolicy = "location_policy"
)

type CandidateObservationSink interface {
	SaveCandidateObservation(ctx context.Context, obs *models.JobCandidateObservation) error
}

type CandidateObservationLookup interface {
	IsCandidateObserved(ctx context.Context, source, externalID, stage string) bool
}

type JobSeenLookup interface {
	IsJobSeen(ctx context.Context, jobURL string) bool
}

func IsCandidateObserved(ctx context.Context, sink CandidateObservationSink, source, externalID, stage string) bool {
	if sink == nil {
		return false
	}
	lookup, ok := sink.(CandidateObservationLookup)
	if !ok {
		return false
	}
	return lookup.IsCandidateObserved(ctx, source, externalID, stage)
}

func IsJobSeen(ctx context.Context, sink CandidateObservationSink, jobURL string) bool {
	if sink == nil {
		return false
	}
	lookup, ok := sink.(JobSeenLookup)
	if !ok {
		return false
	}
	return lookup.IsJobSeen(ctx, jobURL)
}

func SaveCandidateObservation(ctx context.Context, sink CandidateObservationSink, obs *models.JobCandidateObservation) {
	if sink == nil || obs == nil {
		return
	}
	if err := sink.SaveCandidateObservation(ctx, obs); err != nil {
		log.Printf("      ⚠️ Failed to save candidate observation: %v", err)
	}
}

func NewModelObservation(job Job, stage, decision, reason, modelName, modelVersion, modelInput string, modelOutput any, confidence *float64) *models.JobCandidateObservation {
	job = sanitizeObservationJob(job)
	job.URL = normalizeObservationURL(job.Source, job.URL)
	rawText := strings.TrimSpace(job.Description)
	if rawText == "" {
		rawText = strings.TrimSpace(strings.Join([]string{job.Title, job.Company, job.Location}, "\n"))
	}
	externalID := strings.TrimSpace(job.URL)
	if externalID == "" {
		externalID = HashContent(strings.Join([]string{job.Source, job.Title, job.Company, rawText}, "\n"))
	}

	modelOutputJSON := mustJSON(modelOutput)
	rawPayloadJSON := mustJSON(job)

	return &models.JobCandidateObservation{
		Source:          valueOrUnknown(job.Source),
		ExternalID:      externalID,
		URL:             job.URL,
		ContentHash:     HashContent(rawText),
		RawText:         rawText,
		RawPayload:      rawPayloadJSON,
		TitleGuess:      job.Title,
		CompanyGuess:    job.Company,
		LocationGuess:   job.Location,
		SalaryGuess:     job.Salary,
		PostedAtGuess:   job.PostedDate,
		TechStackGuess:  nonNilStrings(splitTechStack(job.Techstack)),
		Stage:           stage,
		Decision:        decision,
		Reason:          reason,
		ModelName:       modelName,
		ModelVersion:    modelVersion,
		ModelInput:      sanitizeText(modelInput),
		ModelOutput:     modelOutputJSON,
		ModelConfidence: confidence,
		Normalized:      []byte("{}"),
		HumanStatus:     "unreviewed",
		HumanLabels:     []byte("{}"),
	}
}

func HashContent(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func mustJSON(value any) []byte {
	data, err := json.Marshal(value)
	if err != nil || len(data) == 0 {
		return []byte("{}")
	}
	return data
}

func sanitizeObservationJob(job Job) Job {
	job.ID = sanitizeText(job.ID)
	job.Title = sanitizeText(job.Title)
	job.Company = sanitizeText(job.Company)
	job.URL = sanitizeText(job.URL)
	job.Location = sanitizeText(job.Location)
	job.Salary = sanitizeText(job.Salary)
	job.Techstack = sanitizeText(job.Techstack)
	job.Description = sanitizeText(job.Description)
	job.Source = sanitizeText(job.Source)
	job.PostedDate = sanitizeText(job.PostedDate)
	job.LevelCode = sanitizeText(job.LevelCode)
	job.LevelEvidence = sanitizeText(job.LevelEvidence)
	job.LevelSource = sanitizeText(job.LevelSource)
	return job
}

func sanitizeText(value string) string {
	return strings.ToValidUTF8(value, "�")
}

func normalizeObservationURL(source string, rawURL string) string {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" || !strings.Contains(strings.ToLower(source+" "+rawURL), "linkedin") {
		return rawURL
	}
	parsed, err := neturl.Parse(rawURL)
	if err != nil || parsed.Host == "" {
		return rawURL
	}
	host := strings.ToLower(parsed.Host)
	if host == "linkedin.com" || strings.HasSuffix(host, ".linkedin.com") {
		parsed.Scheme = "https"
		parsed.Host = "www.linkedin.com"
	}
	return parsed.String()
}

func splitTechStack(value string) []string {
	var tags []string
	for _, part := range strings.Split(value, ",") {
		part = strings.TrimSpace(sanitizeText(part))
		if part != "" {
			tags = append(tags, part)
		}
	}
	return nonNilStrings(tags)
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

func valueOrUnknown(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "unknown"
	}
	return value
}

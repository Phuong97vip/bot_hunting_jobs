package scraper

import (
	"context"
	"go-version/internal/classifier"
	"log"
	"strings"
)

func ApplyLocationPolicy(ctx context.Context, job *Job) bool {
	_, _, _ = ApplyLocationPolicyResult(ctx, job)
	return true
}

func ApplyLocationPolicyResult(ctx context.Context, job *Job) (bool, classifier.LocationPolicyResult, string) {
	if job == nil {
		return false, classifier.LocationPolicyResult{}, ""
	}

	text := LocationPolicyInput(job)
	result, err := classifier.ClassifyLocationPolicy(ctx, text)
	if err != nil {
		log.Printf("      ⚠️ Shadow location policy unavailable for %s job %q: %v", job.Source, job.Title, err)
		return true, result, text
	}

	return !result.RejectsLocation(), result, text
}

func LocationPolicyInput(job *Job) string {
	if job == nil {
		return ""
	}
	return strings.Join([]string{job.Title, job.Company, job.Location, job.Description, job.Source}, "\n")
}

func ObserveLocationPolicy(ctx context.Context, sink CandidateObservationSink, job Job) {
	if sink == nil {
		return
	}

	text := LocationPolicyInput(&job)
	result, err := classifier.ClassifyLocationPolicy(ctx, text)
	if err != nil {
		log.Printf("      ⚠️ Shadow location policy unavailable for %s job %q: %v", job.Source, job.Title, err)
		result = classifier.LocationPolicyResult{
			Labels:   map[string]float64{},
			Decision: classifier.LocationDecisionUnknown,
			Display:  "Unknown",
			Source:   "location-policy-error",
		}
	}

	confidence := maxLocationPolicyConfidence(result.Labels)
	confidencePtr := &confidence
	if len(result.Labels) == 0 {
		confidencePtr = nil
	}

	decision := strings.TrimSpace(result.Decision)
	if decision == "" {
		decision = classifier.LocationDecisionUnknown
	}
	SaveCandidateObservation(ctx, sink, NewModelObservation(
		job,
		ObservationStageLocationPolicy,
		decision,
		"shadow_"+decision,
		"location-policy",
		"fasttext-v1",
		text,
		result,
		confidencePtr,
	))
}

func ObserveLocationPolicyBatch(ctx context.Context, sink CandidateObservationSink, jobs []Job) {
	for _, job := range jobs {
		ObserveLocationPolicy(ctx, sink, job)
	}
}

func maxLocationPolicyConfidence(labels map[string]float64) float64 {
	max := 0.0
	for _, score := range labels {
		if score > max {
			max = score
		}
	}
	return max
}

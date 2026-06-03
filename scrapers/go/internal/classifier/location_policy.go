package classifier

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

const (
	LocationDecisionAllow   = "allow"
	LocationDecisionReject  = "reject"
	LocationDecisionUnknown = "unknown"
)

type LocationPolicyPayload struct {
	Text      string  `json:"text"`
	Threshold float64 `json:"threshold,omitempty"`
}

type LocationPolicyResult struct {
	Labels   map[string]float64 `json:"labels"`
	Decision string             `json:"decision"`
	Display  string             `json:"display"`
	Source   string             `json:"source"`
}

func (r LocationPolicyResult) AllowsPreferredLocation() bool {
	return r.Decision == LocationDecisionAllow
}

func (r LocationPolicyResult) RejectsLocation() bool {
	return r.Decision == LocationDecisionReject
}

func (r LocationPolicyResult) DisplayLocation() string {
	if r.Display == "" {
		return "Unknown"
	}
	return r.Display
}

func (r LocationPolicyResult) maxScore(keys ...string) float64 {
	max := 0.0
	if len(keys) == 0 {
		for _, score := range r.Labels {
			if score > max {
				max = score
			}
		}
		return max
	}
	for _, key := range keys {
		if score := r.Labels[key]; score > max {
			max = score
		}
	}
	return max
}

func (r LocationPolicyResult) shouldLogObservation() bool {
	topScore := r.maxScore()
	allowScore := r.maxScore("allow_remote", "allow_global", "allow_hcm", "allow_cantho")
	rejectScore := r.maxScore("other_only")
	return r.Decision == LocationDecisionUnknown ||
		(topScore >= 0.35 && topScore < 0.65) ||
		(allowScore >= 0.45 && rejectScore >= 0.45)
}

func logLocationPolicyObservation(text string, result LocationPolicyResult, reason string) {
	if !result.shouldLogObservation() {
		return
	}
	logPath := os.Getenv("LOCATION_POLICY_OBSERVATION_LOG")
	if logPath == "" {
		logPath = filepath.Join("..", "..", "logs", "location-policy-observations.jsonl")
	}
	if err := os.MkdirAll(filepath.Dir(logPath), 0755); err != nil {
		return
	}
	if len([]rune(text)) > 1000 {
		text = string([]rune(text)[:1000])
	}
	entry := map[string]any{
		"created_at": time.Now().UTC().Format(time.RFC3339),
		"reason":     reason,
		"source":     "go",
		"decision":   result.Decision,
		"display":    result.DisplayLocation(),
		"labels":     result.Labels,
		"text":       text,
	}
	data, err := json.Marshal(entry)
	if err != nil {
		return
	}
	file, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return
	}
	defer file.Close()
	_, _ = file.Write(append(data, '\n'))
}

// ClassifyLocationPolicy executes the shared Python predictor script and routes text via stdin/stdout.
func ClassifyLocationPolicy(ctx context.Context, text string) (LocationPolicyResult, error) {
	scriptPath := "../js/python/location_policy_predict.py"

	payload := LocationPolicyPayload{Text: text, Threshold: 0.5}
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return LocationPolicyResult{}, err
	}

	cmdCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	cmd := exec.CommandContext(cmdCtx, "python3", scriptPath)
	cmd.Stdin = bytes.NewReader(payloadBytes)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		result := LocationPolicyResult{
			Labels:   map[string]float64{},
			Decision: LocationDecisionUnknown,
			Display:  "Unknown",
			Source:   "location-policy-error",
		}
		logLocationPolicyObservation(text, result, "classifier_error")
		return LocationPolicyResult{}, fmt.Errorf("location policy python execution failed: %v, stderr: %s", err, stderr.String())
	}

	var resp LocationPolicyResult
	if err := json.Unmarshal(stdout.Bytes(), &resp); err != nil {
		return LocationPolicyResult{}, fmt.Errorf("failed to parse location policy output: %v, output: %s", err, stdout.String())
	}

	if resp.Decision == "" {
		resp.Decision = LocationDecisionUnknown
	}
	if resp.Display == "" {
		resp.Display = "Unknown"
	}
	if resp.Source == "" {
		resp.Source = "fasttext-location-policy"
	}
	logLocationPolicyObservation(text, resp, "low_confidence")
	return resp, nil
}

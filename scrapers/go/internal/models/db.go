package models

import (
	"time"
)

type ApplicationStatus string

const (
	StatusScanned   ApplicationStatus = "SCANNED"
	StatusTailoring ApplicationStatus = "TAILORING"
	StatusCompleted ApplicationStatus = "COMPLETED"
	StatusFailed    ApplicationStatus = "FAILED"
)

type User struct {
	ID               string    `json:"id"`
	TelegramID       int64     `json:"telegram_id"`
	Username         string    `json:"username"`
	MasterResumeJSON []byte    `json:"master_resume_json"` // Raw JSONB
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

type Job struct {
	ID                 string    `json:"id"`
	Source             string    `json:"source"`
	ExternalID         string    `json:"external_id"`
	Title              string    `json:"title"`
	Company            string    `json:"company"`
	URL                string    `json:"url"`
	Location           string    `json:"location"`
	Salary             string    `json:"salary"`
	MatchScore         int       `json:"match_score"`
	PostedAt           string    `json:"posted_at"`
	LevelCode          string    `json:"level_code,omitempty"`
	LevelRank          *int      `json:"level_rank,omitempty"`
	LevelConfidence    *float64  `json:"level_confidence,omitempty"`
	LevelEvidence      string    `json:"level_evidence,omitempty"`
	DescriptionRaw     string    `json:"description_raw"`
	DescriptionSummary *string   `json:"description_summary,omitempty"`
	CreatedAt          time.Time `json:"created_at"`
}

type Subscriber struct {
	UserID     string `json:"user_id"`
	TelegramID int64  `json:"telegram_id"`
}

type JobNotificationTarget struct {
	UserID     string `json:"user_id"`
	TelegramID int64  `json:"telegram_id"`
	Job        Job    `json:"job"`
}

type JobCandidateObservation struct {
	ID              string     `json:"id"`
	Source          string     `json:"source"`
	ExternalID      string     `json:"external_id"`
	URL             string     `json:"url"`
	ContentHash     string     `json:"content_hash"`
	RawText         string     `json:"raw_text"`
	RawHTML         *string    `json:"raw_html,omitempty"`
	RawPayload      []byte     `json:"raw_payload"`
	TitleGuess      string     `json:"title_guess"`
	CompanyGuess    string     `json:"company_guess"`
	LocationGuess   string     `json:"location_guess"`
	SalaryGuess     string     `json:"salary_guess"`
	PostedAtGuess   string     `json:"posted_at_guess"`
	TechStackGuess  []string   `json:"tech_stack_guess"`
	Stage           string     `json:"stage"`
	Decision        string     `json:"decision"`
	Reason          string     `json:"reason"`
	ModelName       string     `json:"model_name"`
	ModelVersion    string     `json:"model_version"`
	ModelInput      string     `json:"model_input"`
	ModelOutput     []byte     `json:"model_output"`
	ModelConfidence *float64   `json:"model_confidence,omitempty"`
	Normalized      []byte     `json:"normalized"`
	HumanStatus     string     `json:"human_status"`
	HumanLabels     []byte     `json:"human_labels"`
	ReviewedAt      *time.Time `json:"reviewed_at,omitempty"`
	ReviewedBy      *string    `json:"reviewed_by,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
}

type Application struct {
	ID                 string            `json:"id"`
	UserID             string            `json:"user_id"`
	JobID              string            `json:"job_id"`
	Status             ApplicationStatus `json:"status"`
	TailoredResumeJSON []byte            `json:"tailored_resume_json,omitempty"` // Raw JSONB
	MatchScore         *int              `json:"match_score,omitempty"`
	CoverLetter        *string           `json:"cover_letter,omitempty"`
	CreatedAt          time.Time         `json:"created_at"`
	UpdatedAt          time.Time         `json:"updated_at"`
}

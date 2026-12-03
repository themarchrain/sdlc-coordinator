package model

import "time"

// ReviewBundleDecision is the fixed template decision for one reviewer run.
// Files holds the exact delivered task-bundle files (the three reserved files
// plus review-skills entries); it is present for applied and fallback modes.
type ReviewBundleDecision struct {
	Mode             string
	TemplateID       string
	TemplateName     string
	TemplateRevision int
	TemplateHash     string
	FallbackReason   string
	Files            map[string]string
}

// RunReviewSkill is the replay negative for one run: the exact task-bundle
// files delivered for a template decision. It is deleted together with the
// run artifacts and is not a template revision history.
type RunReviewSkill struct {
	RunID     string `gorm:"column:run_id;primaryKey;size:128"`
	FilesJSON string `gorm:"column:files;type:longtext;not null"`
	CreatedAt time.Time
}

func (RunReviewSkill) TableName() string { return "run_review_skills" }

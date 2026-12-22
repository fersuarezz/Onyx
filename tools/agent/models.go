package main

import "time"

type Config struct {
	Active         bool     // Wheter ai prs are enabled
	MaxDiff        int      // Max length of the commit
	Forbidden      []string // Files that ai must not edit
	AllowedAuthors []string // only comments from these GitHub logins reach the prompt
	Timeout        time.Duration
	AgentTimeout   time.Duration
}

var cfg = Config{
	Active:         true,
	MaxDiff:        100,
	Forbidden:      []string{"tools/agent", ".github"},
	AllowedAuthors: []string{"fersuarezz"},
	Timeout:        2 * time.Hour,
	AgentTimeout:   30 * time.Minute,
}

type NewPr struct {
	BranchName  string `json:"branch_name"`
	Title       string `json:"title"`
	Description string `json:"description"`
}

type Pr struct {
	Number      int         `json:"number"`
	Title       string      `json:"title"`
	Description string      `json:"body"`
	Branch      string      `json:"headRefName"`
	Comments    []PrComment `json:"comments"`
}

type PrComment struct {
	Author string `json:"author"`
	Body   string `json:"body"`
}

type AiResponse struct {
	CommitMessage string `json:"commit_message"`
	Comment       string `json:"comment,omitempty"` // optional reply on the PR
	NewPr         *NewPr `json:"new_pr,omitempty"`  // nil = only a commit on the current branch

	Memory string `json:"memory"`
}

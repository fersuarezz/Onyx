package main

import (
	"context"
	"errors"
	"fmt"
)

func ValidateResponse(ctx context.Context, branchName string) (AiResponse, error) {
	diff, err := DiffLength(ctx)
	if err != nil {
		return AiResponse{}, fmt.Errorf("diff length: %w", err)
	}
	if diff <= 0 {
		return AiResponse{}, errors.New("agent made no changes")
	}

	if diff > cfg.MaxDiff {
		return AiResponse{}, fmt.Errorf("diff too long: %d lines (max %d)", diff, cfg.MaxDiff)
	}

	forbidden, err := CheckForbidden(ctx, cfg.Forbidden)
	if err != nil {
		return AiResponse{}, fmt.Errorf("check forbidden: %w", err)
	}
	if forbidden {
		return AiResponse{}, errors.New("forbidden files modified")
	}

	// TODO: read the JSON from outDir, unmarshal into AiResponse and check required fields
	return AiResponse{}, nil
}

func BuildPromptFromPR(pr Pr) string {

}

func RunPrWorkflow(ctx context.Context, pr Pr) error {
	err := CleanDiff(ctx)
	if err != nil {
		return fmt.Errorf("reset repo: %w", err)
	}

	err = SwitchToBranch(ctx, pr.Branch)
	if err != nil {
		return fmt.Errorf("switch to %s: %w", pr.Branch, err)
	}

	err = CleanOutDir()
	if err != nil {
		return fmt.Errorf("clean out dir: %w", err)
	}

	out, err := RunAgent(ctx, BuildPromptFromPR(pr))
	if err != nil {
		return fmt.Errorf("run agent: %w\n%s", err, out)
	}

	response, err := ValidateResponse(ctx, pr.Branch)
	if err != nil {
		return fmt.Errorf("invalid response: %w", err)
	}

	err = CommitAndPush(ctx, response.CommitMessage)
	if err != nil {
		return fmt.Errorf("commit and push: %w", err)
	}

	// TODO: comment on the PR with response.Comment (if not empty)
	// TODO: update memory.md with response.Memory

	err = RemoveFixLabel(ctx, pr)
	if err != nil {
		return fmt.Errorf("remove label: %w", err)
	}
	return nil
}

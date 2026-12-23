package main

import (
	"context"
	"errors"
	"fmt"
)

func ReadAndValidateResponse(ctx context.Context, resp Response) error {
	diff, err := DiffLength(ctx)
	if err != nil {
		return fmt.Errorf("diff length: %w", err)
	}
	if diff > cfg.MaxDiff {
		return fmt.Errorf("diff too long: %d lines (max %d)", diff, cfg.MaxDiff)
	}

	forbidden, err := CheckForbidden(ctx, cfg.Forbidden)
	if err != nil {
		return fmt.Errorf("check forbidden: %w", err)
	}
	if forbidden {
		return errors.New("forbidden files modified")
	}

	err = ReadResponse(resp)
	if err != nil {
		return fmt.Errorf("ai response: %w", err)
	}

	err = resp.validate()
	if err != nil {
		return err
	}

	if resp.madeChanges() && !(diff > 0) {
		return errors.New("agent reported changes but diff is empty")
	}
	if !resp.madeChanges() && diff > 0 {
		return errors.New("diff is not empty but agent reported no changes")
	}
	return nil
}

func BuildPromptFromPR(pr Pr) string {

}

func RunPrWorkflow(ctx context.Context, pr Pr) error {
	err := Reset(ctx)
	if err != nil {
		return fmt.Errorf("reset: %w", err)
	}

	err = SwitchToBranch(ctx, pr.Branch)
	if err != nil {
		return fmt.Errorf("switch to %s: %w", pr.Branch, err)
	}

	out, err := RunAgent(ctx, BuildPromptFromPR(pr))
	if err != nil {
		return fmt.Errorf("run agent: %w\n%s", err, out)
	}

	var response PrResponse
	err = ReadAndValidateResponse(ctx, &response)
	if err != nil {
		return fmt.Errorf("invalid response: %w", err)
	}

	if *response.MadeChanges {
		err = CommitAndPush(ctx, response.CommitMessage)
		if err != nil {
			return fmt.Errorf("commit and push: %w", err)
		}
	}

	if response.Comment != "" {
		err = CommentOnPr(ctx, pr, response.Comment)
		if err != nil {
			return fmt.Errorf("comment on pr: %w", err)
		}
	}
	// TODO: update memory.md with response.Memory

	err = RemoveFixLabel(ctx, pr)
	if err != nil {
		return fmt.Errorf("remove label: %w", err)
	}
	return nil
}

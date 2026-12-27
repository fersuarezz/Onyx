package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"text/template"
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

var tmpl = template.Must(template.New("PromptPr").Parse(PROMPT_PR))

func BuildPromptFromPR(pr Pr) (string, error) {
	var sb strings.Builder

	err := tmpl.Execute(&sb, struct {
		Pr
		Config
	}{pr, cfg})

	if err != nil {
		return "", fmt.Errorf("execute prompt template: %w", err)
	}

	return sb.String(), nil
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

	prompt, err := BuildPromptFromPR(pr)
	if err != nil {
		return fmt.Errorf("build prompt: %w", err)
	}

	out, err := RunAgent(ctx, prompt)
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

	if response.Memory != "" {
		err = UpdateMemory(response.Memory)
		if err != nil {
			return fmt.Errorf("update memory: %w", err)
		}
	}

	err = RemoveFixLabel(ctx, pr)
	if err != nil {
		return fmt.Errorf("remove label: %w", err)
	}
	return nil
}

var tmplExploratory = template.Must(template.New("PromptExploratory").Parse(PROMPT_EXPLORATORY))

func BuildExploratoryPrompt(openPrs []Pr) (string, error) {
	var sb strings.Builder

	err := tmplExploratory.Execute(&sb, struct {
		Config
		OpenPrs []Pr
	}{cfg, openPrs})
	if err != nil {
		return "", fmt.Errorf("execute prompt template: %w", err)
	}

	return sb.String(), nil
}

func RunExploratoryWorkflow(ctx context.Context) (bool, error) {
	err := Reset(ctx)
	if err != nil {
		return false, fmt.Errorf("reset: %w", err)
	}

	err = SwitchToBranch(ctx, "dev")
	if err != nil {
		return false, fmt.Errorf("switch to dev: %w", err)
	}

	openPrs, err := ListAiPrs(ctx)
	if err != nil {
		return false, fmt.Errorf("list ai prs: %w", err)
	}

	prompt, err := BuildExploratoryPrompt(openPrs)
	if err != nil {
		return false, fmt.Errorf("build prompt: %w", err)
	}

	out, err := RunAgent(ctx, prompt)
	if err != nil {
		return false, fmt.Errorf("run agent: %w\n%s", err, out)
	}

	var response ExploreResponse
	err = ReadAndValidateResponse(ctx, &response)
	if err != nil {
		return false, fmt.Errorf("invalid response: %w", err)
	}

	if *response.MadeChanges {
		url, err := OpenNewPr(ctx, *response.NewPr, response.CommitMessage)
		if err != nil {
			return false, fmt.Errorf("open new pr: %w", err)
		}
		log.Printf("opened %s", url)
	}

	if response.Memory != "" {
		err = UpdateMemory(response.Memory)
		if err != nil {
			return false, fmt.Errorf("update memory: %w", err)
		}
	}
	return *response.MadeChanges, nil
}

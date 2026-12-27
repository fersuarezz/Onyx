package main

import (
	"context"
	"errors"
	"log"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), cfg.Timeout)
	defer cancel()

	err := CloneDev(ctx)
	if err != nil {
		log.Fatalf("clone dev: %v", err)
	}

	err = BuildDocker(ctx)
	if err != nil {
		log.Fatalf("build docker: %v", err)
	}

	prs, err := ListPrs(ctx)
	if err != nil {
		log.Fatalf("list prs: %v", err)
	}

	for _, pr := range prs {
		err = RunPrWorkflow(ctx, pr)
		if err != nil {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				log.Fatalf("global timeout reached during pr #%d: %v", pr.Number, err)
			}
			log.Printf("pr #%d: %v", pr.Number, err)
		}
	}

	for i := 1; i <= cfg.MaxExplorations; i++ {
		madeChanges, err := RunExploratoryWorkflow(ctx)
		if err != nil {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				log.Fatalf("global timeout reached during exploration %d: %v", i, err)
			}
			log.Printf("exploration %d: %v", i, err)
			continue
		}
		if !madeChanges {
			log.Printf("exploration %d: nothing to do, stopping", i)
			break
		}
	}
}

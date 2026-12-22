package main

import (
	"context"
	"time"
)

func main() {
	ctx, _ := context.WithTimeout(context.Background(), 2*time.Hour)
	go func() {
		select {
		case <-ctx.Done():
			print("Context timed out")
			return
		}
	}()

	CloneDev(ctx)
	BuildDocker(ctx)

	prs, err := ListPrs(ctx)
	if err != nil {

	}

	for _, pr := range prs {
		RunPrWorkflow(ctx, pr)
	}
	//TODO: Run exploratory workflow
}

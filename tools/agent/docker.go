package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const image = "onyx-agent"

func BuildDocker(ctx context.Context) error {
	_, err := run(ctx, root, "docker", "build", "-t", image, ".")
	return err
}

func RunAgent(ctx context.Context, prompt string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, cfg.AgentTimeout)
	defer cancel()

	repoAbs, err := filepath.Abs(repoDir)
	if err != nil {
		return "", err
	}
	outAbs, err := filepath.Abs(outDir)
	if err != nil {
		return "", err
	}
	memoryAbs, err := filepath.Abs(memoryFile)
	if err != nil {
		return "", err
	}

	args := []string{
		"run", "--rm", "-i", "--name", image,
		"--cap-drop=ALL", "--security-opt", "no-new-privileges",
		"--read-only", "--tmpfs", "/tmp", "--tmpfs", "/home/node",
		"--memory", "2g", "--cpus", "2", "--pids-limit", "256",
		"-v", repoAbs + ":/repo",
		"-v", filepath.Join(repoAbs, ".git") + ":/repo/.git:ro",
		"-v", outAbs + ":/out",
		"-v", memoryAbs + ":/memory.md:ro",
		"--env-file", filepath.Join(root, ".env"),
	}

	// On Linux, run as the host user so the agent has write permissions.
	if runtime.GOOS != "windows" {
		args = append(args,
			"--user", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()),
			"-e", "HOME=/home/node",
		)
	}
	args = append(args, image)

	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Stdin = strings.NewReader(prompt)

	// On timeout, kill the container
	cmd.Cancel = func() error {
		return exec.Command("docker", "kill", image).Run()
	}
	cmd.WaitDelay = 30 * time.Second
	out, err := cmd.Output()
	if err != nil {
		return string(out), fmt.Errorf("docker run: %w", err)
	}
	return string(out), nil
}

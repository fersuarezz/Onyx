package main

import (
	"os"
	"path/filepath"
)

var outDir = filepath.Join(root, "out")

func CleanOutDir() error {
	err := os.RemoveAll(outDir)
	if err != nil {
		return err
	}
	return os.MkdirAll(outDir, 0o755)
}

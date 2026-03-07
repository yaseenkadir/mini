package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/minimcp/minimcp/internal/config"
)

func runCleanup(configDir string) {
	cfg, _, err := config.Load(configDir)
	if err != nil {
		fatalf("load config: %v", err)
	}

	dir := cfg.ResponseDir
	if dir == "" {
		dir = filepath.Join(configDir, "responses")
	}

	ttl, err := time.ParseDuration(cfg.ResponseTTL)
	if err != nil {
		ttl = 7 * 24 * time.Hour
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			fmt.Println("no response directory found")
			return
		}
		fatalf("read %s: %v", dir, err)
	}

	cutoff := time.Now().Add(-ttl)
	removed, freed := 0, int64(0)
	for _, e := range entries {
		if e.IsDir() || strings.HasSuffix(e.Name(), ".raw.json") {
			continue
		}
		info, err := e.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		path := filepath.Join(dir, e.Name())
		rawPath := strings.TrimSuffix(path, ".json") + ".raw.json"
		freed += info.Size()
		os.Remove(path)
		if ri, err := os.Stat(rawPath); err == nil {
			freed += ri.Size()
			os.Remove(rawPath)
		}
		removed++
	}

	if removed == 0 {
		fmt.Println("nothing to clean up")
	} else {
		fmt.Printf("removed %d file pair(s), freed %.1f MB\n", removed, float64(freed)/1e6)
	}
}

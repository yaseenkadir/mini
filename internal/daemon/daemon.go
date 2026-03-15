// Package daemon provides helpers for detecting, starting, and communicating
// with a running minimcp daemon process.
package daemon

import (
	"crypto/rand"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// PortFile returns the path to the daemon port file in configDir.
func PortFile(configDir string) string {
	return filepath.Join(configDir, "daemon.port")
}

// RunningPort returns the TCP port the daemon is listening on, or 0 if not running.
func RunningPort(configDir string) int {
	data, err := os.ReadFile(PortFile(configDir))
	if err != nil {
		return 0
	}
	port, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		return 0
	}
	resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/healthz", port))
	if err != nil {
		return 0
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0
	}
	return port
}

// NewSessionID generates a random UUID v4 for session identification.
func NewSessionID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("crypto/rand unavailable: " + err.Error())
	}
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// Start launches a daemon in the background and waits up to timeout for it to be ready.
func Start(configDir string, timeout time.Duration) (int, error) {
	exe, err := os.Executable()
	if err != nil {
		return 0, fmt.Errorf("find executable: %w", err)
	}

	logPath := filepath.Join(configDir, "daemon.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		logFile = os.Stderr
	} else {
		defer logFile.Close()
	}

	cmd := exec.Command(exe, "--config", configDir, "daemon")
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("start daemon: %w", err)
	}

	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if port := RunningPort(configDir); port != 0 {
			return port, nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return 0, fmt.Errorf("daemon did not start within %v", timeout)
}

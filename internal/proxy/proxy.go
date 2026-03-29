// Package proxy provides a stdio↔HTTP bridge that forwards JSON-RPC requests
// to a running mini daemon.
package proxy

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"sync"

	"github.com/mcpmini/mini/internal/transport"
)

// Run reads JSON-RPC from in, forwards each request to the daemon at port,
// and writes responses back to out. Blocks until EOF.
func Run(port int, sessionID string, in io.Reader, out io.Writer) error {
	// No client-level timeout: tool deadlines are enforced by the daemon's
	// per-call context (ToolTimeout). A fixed timeout here would break any
	// tool configured with tool_timeout longer than the hard-coded value.
	client := &http.Client{}
	scanner := transport.NewScanner(in)

	var outMu sync.Mutex
	var wg sync.WaitGroup

	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		lineCopy := make([]byte, len(line))
		copy(lineCopy, line)

		wg.Add(1)
		go func() {
			defer wg.Done()
			resp := forward(client, port, sessionID, lineCopy)
			if resp == nil {
				return
			}
			outMu.Lock()
			fmt.Fprintf(out, "%s\n", resp) //nolint:errcheck
			outMu.Unlock()
		}()
	}
	wg.Wait()
	return scanner.Err()
}

func forward(client *http.Client, port int, sessionID string, body []byte) []byte {
	url := fmt.Sprintf("http://127.0.0.1:%d/mcp", port)
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Mcp-Session-Id", sessionID)

	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusAccepted {
		return nil // notification — no response expected
	}
	result, _ := io.ReadAll(resp.Body)
	return bytes.TrimSpace(result)
}

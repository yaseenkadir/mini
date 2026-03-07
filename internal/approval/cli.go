package approval

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// CLIHandler prompts the user on the terminal for approval.
type CLIHandler struct{}

func (CLIHandler) RequestApproval(ctx context.Context, server, tool string, params map[string]any) error {
	pretty, _ := json.MarshalIndent(params, "  ", "  ")
	fmt.Fprintf(os.Stderr, "\n[minimcp] Approval required\n  tool: %s.%s\n  params: %s\n  Allow? [y/N]: ", server, tool, pretty)

	var answer string
	fmt.Fscanln(os.Stdin, &answer)

	if strings.ToLower(strings.TrimSpace(answer)) == "y" {
		return nil
	}
	return fmt.Errorf("user denied")
}

package approval

import "context"

type Handler interface {
	RequestApproval(ctx context.Context, server, tool string, params map[string]any) error
}

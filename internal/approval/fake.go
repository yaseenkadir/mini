package approval

import (
	"context"
	"fmt"
)

// AutoApprove always grants approval — for tests.
type AutoApprove struct{}

func (AutoApprove) RequestApproval(_ context.Context, _, _ string, _ map[string]any) error {
	return nil
}

// AutoDeny always denies approval — for tests.
type AutoDeny struct{}

func (AutoDeny) RequestApproval(_ context.Context, _, _ string, _ map[string]any) error {
	return fmt.Errorf("denied")
}

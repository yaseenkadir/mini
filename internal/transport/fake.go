package transport

import (
	"context"
	"encoding/json"
	"fmt"
)

// FakeConnection is a test double for Connection.
type FakeConnection struct {
	Tools      []ToolDefinition
	Responses  map[string]json.RawMessage // keyed by method
	Closed     bool
	Err        error
	LastParams json.RawMessage // params from the most recent Call invocation
}

func (f *FakeConnection) Call(_ context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
	f.LastParams = params
	if f.Err != nil {
		return nil, f.Err
	}
	if r, ok := f.Responses[method]; ok {
		return r, nil
	}
	return nil, fmt.Errorf("no fake response for %s", method)
}

func (f *FakeConnection) ListTools(_ context.Context) ([]ToolDefinition, error) {
	if f.Err != nil {
		return nil, f.Err
	}
	return f.Tools, nil
}

func (f *FakeConnection) Health(_ context.Context) error { return f.Err }

func (f *FakeConnection) Close() error {
	f.Closed = true
	return nil
}

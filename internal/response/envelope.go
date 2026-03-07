package response

import (
	"encoding/json"
	"fmt"
)

type Builder struct {
	store           *Store
	inlineThreshold int
}

func NewBuilder(store *Store, inlineThreshold int) *Builder {
	return &Builder{store: store, inlineThreshold: inlineThreshold}
}

func (b *Builder) Build(server, tool string, raw json.RawMessage, data any, elided []string, passthrough map[string]any) (*Envelope, CallStats, error) {
	rawTokens := EstimateTokensRaw(raw)
	summaryTokens := EstimateTokens(data)
	stats := CallStats{RawTokens: rawTokens, SummaryTokens: summaryTokens}

	e := &Envelope{
		OK:          true,
		Elided:      nilIfEmpty(elided),
		Passthrough: nilIfEmptyMap(passthrough),
	}

	if summaryTokens > b.inlineThreshold {
		slim := Slimify(data)
		path, err := b.store.WritePair(slim, raw)
		if err != nil {
			return nil, stats, fmt.Errorf("store response: %w", err)
		}
		e.File = &path
	} else {
		e.Data = data
	}

	return e, stats, nil
}

func BuildError(errCode, message string, retryable bool, action string) *Envelope {
	return &Envelope{
		OK:        false,
		Error:     errCode,
		Message:   message,
		Retryable: retryable,
		Action:    action,
	}
}

func nilIfEmpty(s []string) []string {
	if len(s) == 0 {
		return nil
	}
	return s
}

func nilIfEmptyMap(m map[string]any) map[string]any {
	if len(m) == 0 {
		return nil
	}
	return m
}

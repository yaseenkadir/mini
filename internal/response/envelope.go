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

// BuildParams holds inputs for Builder.Build.
type BuildParams struct {
	Server      string
	Tool        string
	Raw         json.RawMessage
	Summary     any
	Elided      []string
	Passthrough map[string]any
}

func (b *Builder) Build(p BuildParams) (*Envelope, CallStats, error) {
	rawTokens := EstimateTokensRaw(p.Raw)
	summaryTokens := EstimateTokens(p.Summary)
	stats := CallStats{RawTokens: rawTokens, SummaryTokens: summaryTokens}

	saved := rawTokens - summaryTokens
	if saved < 0 {
		saved = 0
	}
	e := &Envelope{
		OK:                   true,
		Elided:               nilIfEmpty(p.Elided),
		Passthrough:          nilIfEmptyMap(p.Passthrough),
		EstimatedRawTokens:   rawTokens,
		EstimatedTokensSaved: saved,
	}

	if summaryTokens > b.inlineThreshold {
		slim := Slimify(p.Summary)
		path, err := b.store.WritePair(slim, p.Raw)
		if err != nil {
			return nil, stats, fmt.Errorf("store response: %w", err)
		}
		e.File = &path
	} else {
		e.Data = p.Summary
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

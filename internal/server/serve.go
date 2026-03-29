package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"

	"github.com/mcpmini/mini/internal/transport"
)

// Serve dispatches each request in its own goroutine so slow upstream calls
// do not block subsequent requests from the same agent.
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	scanner := transport.NewScanner(in)
	sessionID := newSessionID()
	session := s.sessions.getOrCreate(sessionID)
	defer s.sessions.delete(sessionID)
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
			resp, send := s.handleLine(ctx, lineCopy, session)
			if !send {
				return
			}
			outMu.Lock()
			writeJSON(out, resp) //nolint:errcheck
			outMu.Unlock()
		}()
	}
	wg.Wait()
	return scanner.Err()
}

var (
	errMethodNotFound = errors.New("method not found")
	errInvalidParams  = errors.New("invalid params")
)

func (s *Server) handleLine(ctx context.Context, line []byte, session *Session) (transport.Response, bool) {
	session.touch()
	var req transport.Request
	if err := json.Unmarshal(line, &req); err != nil {
		return errorResponse(nil, transport.CodeParseError, "parse error"), true
	}
	if req.JSONRPC != "2.0" {
		return errorResponse(req.ID, transport.CodeInvalidRequest, "jsonrpc must be \"2.0\""), true
	}
	if req.ID == nil {
		s.dispatch(ctx, req, session) //nolint:errcheck
		return transport.Response{}, false
	}
	s.logger.Debug("agent request", "method", req.Method, "id", req.ID)
	result, err := s.dispatch(ctx, req, session)
	if err != nil {
		if errors.Is(err, errMethodNotFound) {
			return errorResponse(req.ID, transport.CodeMethodNotFound, err.Error()), true
		}
		if errors.Is(err, errInvalidParams) {
			return errorResponse(req.ID, transport.CodeInvalidParams, err.Error()), true
		}
		return errorResponse(req.ID, transport.CodeInternalError, err.Error()), true
	}
	resp, err := okResponse(req.ID, result)
	if err != nil {
		return errorResponse(req.ID, transport.CodeInternalError, "marshal result: "+err.Error()), true
	}
	return resp, true
}

func (s *Server) dispatch(ctx context.Context, req transport.Request, session *Session) (any, error) {
	switch req.Method {
	case "initialize":
		return s.handleInitialize(req.Params)
	case "tools/list":
		return s.handleToolsList()
	case "tools/call":
		return s.handleToolsCall(ctx, req.Params, session)
	case "ping":
		return map[string]any{}, nil
	case transport.NotificationInitialized:
		return nil, nil
	default:
		return nil, fmt.Errorf("%w: %s", errMethodNotFound, req.Method)
	}
}

const initInstructions = "mini is an MCP proxy. Use `list` to discover tools across connected servers, `exec` to call them, `exec_protected` for tools requiring elevated permissions, and `configure` to manage servers and settings."

func (s *Server) handleInitialize(_ json.RawMessage) (any, error) {
	return transport.InitializeResult{
		ProtocolVersion: transport.ProtocolVersion,
		Capabilities:    map[string]any{"tools": map[string]any{}},
		ServerInfo:      transport.ServerInfo{Name: "mini", Version: "0.1.0"},
		Instructions:    initInstructions,
	}, nil
}

func (s *Server) handleToolsList() (any, error) {
	return map[string]any{"tools": s.toolSchemas}, nil
}

func (s *Server) handleToolsCall(ctx context.Context, params json.RawMessage, session *Session) (any, error) {
	var call struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(params, &call); err != nil {
		return nil, fmt.Errorf("%w: tools/call: %v", errInvalidParams, err)
	}
	if call.Name == "" {
		return nil, fmt.Errorf("%w: tools/call requires name", errInvalidParams)
	}
	result, err := s.routeTool(ctx, call.Name, call.Arguments, session)
	if err != nil {
		return toolErrorResult(err.Error()), nil
	}
	return toolOKResult(result), nil
}

func (s *Server) routeTool(ctx context.Context, name string, args json.RawMessage, session *Session) (any, error) {
	switch name {
	case "list":
		return s.handleList(ctx, args)
	case "exec":
		return s.handleExecute(ctx, args, session)
	case "exec_protected":
		return s.handleExecuteProtected(ctx, args, session)
	case "configure":
		return s.handleConfigure(ctx, args, session)
	default:
		return nil, fmt.Errorf("unknown tool: %s", name)
	}
}

func okResponse(id any, result any) (transport.Response, error) {
	raw, err := json.Marshal(result)
	if err != nil {
		return transport.Response{}, err
	}
	return transport.Response{JSONRPC: "2.0", ID: id, Result: raw}, nil
}

func errorResponse(id any, code int, msg string) transport.Response {
	return transport.Response{
		JSONRPC: "2.0",
		ID:      id,
		Error:   &transport.RPCError{Code: code, Message: msg},
	}
}

func toolOKResult(content any) map[string]any {
	var text string
	if s, ok := content.(string); ok {
		text = s
	} else {
		text = mustJSON(content)
	}
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
	}
}

func toolErrorResult(msg string) map[string]any {
	return map[string]any{
		"isError": true,
		"content": []map[string]any{{"type": "text", "text": msg}},
	}
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		// Should not happen for the maps/structs we pass here; log rather than silently return "".
		slog.Default().Error("mustJSON: marshal failed", "err", err, "value", fmt.Sprintf("%T", v))
		return fmt.Sprintf("%v", v)
	}
	return string(b)
}

func writeJSON(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "%s\n", b)
	return err
}

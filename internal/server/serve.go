package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/minimcp/minimcp/internal/transport"
)

// Serve reads JSON-RPC from in and writes responses to out.
// Blocks until context is cancelled or EOF.
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	scanner := transport.NewScanner(in)
	session := newSession()
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		resp := s.handleLine(ctx, line, session)
		if err := writeJSON(out, resp); err != nil {
			return err
		}
	}
	return scanner.Err()
}

var errMethodNotFound = errors.New("method not found")

func (s *Server) handleLine(ctx context.Context, line []byte, session *Session) transport.Response {
	var req transport.Request
	if err := json.Unmarshal(line, &req); err != nil {
		return errorResponse(nil, transport.CodeParseError, "parse error")
	}
	s.logger.Debug("agent request", "method", req.Method, "id", req.ID)
	result, err := s.dispatch(ctx, req, session)
	if err != nil {
		if errors.Is(err, errMethodNotFound) {
			return errorResponse(req.ID, transport.CodeMethodNotFound, err.Error())
		}
		return errorResponse(req.ID, transport.CodeInternalError, err.Error())
	}
	return okResponse(req.ID, result)
}

func (s *Server) dispatch(ctx context.Context, req transport.Request, session *Session) (any, error) {
	switch req.Method {
	case "initialize":
		return s.handleInitialize(req.Params)
	case "tools/list":
		return s.handleToolsList()
	case "tools/call":
		return s.handleToolsCall(ctx, req.Params, session)
	case transport.NotificationInitialized:
		return nil, nil
	default:
		return nil, fmt.Errorf("%w: %s", errMethodNotFound, req.Method)
	}
}

func (s *Server) handleInitialize(_ json.RawMessage) (any, error) {
	return transport.InitializeResult{
		ProtocolVersion: transport.ProtocolVersion,
		Capabilities:    map[string]any{"tools": map[string]any{}},
		ServerInfo:      transport.ServerInfo{Name: "minimcp", Version: "0.1.0"},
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
		return nil, fmt.Errorf("invalid tools/call params: %w", err)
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
		return s.handleDiscover(ctx, args)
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

func okResponse(id any, result any) transport.Response {
	raw, _ := json.Marshal(result)
	return transport.Response{JSONRPC: "2.0", ID: id, Result: raw}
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
	b, _ := json.Marshal(v)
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

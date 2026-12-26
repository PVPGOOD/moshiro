package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"

	"moshiro/backend/internal/apikey"
)

const protocolVersion = "2025-03-26"

type Tool struct {
	Name        string                                                                      `json:"name"`
	Description string                                                                      `json:"description"`
	Scope       string                                                                      `json:"scope"`
	Group       string                                                                      `json:"group"`
	GroupLabel  string                                                                      `json:"group_label"`
	InputSchema map[string]any                                                              `json:"inputSchema"`
	Call        func(ctx context.Context, key apikey.Key, args map[string]any) (any, error) `json:"-"`
}

type Server struct {
	keys    *apikey.Service
	tools   []Tool
	toolMap map[string]Tool
	onCall  func(ctx context.Context, key apikey.Key, tool Tool, err error)
}

func NewServer(keys *apikey.Service, onCall func(ctx context.Context, key apikey.Key, tool Tool, err error)) *Server {
	return &Server{
		keys:    keys,
		toolMap: make(map[string]Tool),
		onCall:  onCall,
	}
}

func (s *Server) Register(tools ...Tool) {
	for _, t := range tools {
		s.tools = append(s.tools, t)
		s.toolMap[t.Name] = t
	}
}

func (s *Server) ToolDescriptors() []Tool {
	out := make([]Tool, len(s.tools))
	copy(out, s.tools)
	return out
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

func extractBearer(r *http.Request) string {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(auth) > 7 && strings.EqualFold(auth[:7], "Bearer ") {
		return strings.TrimSpace(auth[7:])
	}
	return strings.TrimSpace(r.Header.Get("X-API-Key"))
}

func encodeToolOutput(out any, format string) string {
	f := strings.ToLower(strings.TrimSpace(format))
	if f == "json" {
		encoded, _ := json.MarshalIndent(out, "", "  ")
		return string(encoded)
	}
	if f == "compact" {
		encoded, _ := json.Marshal(out)
		return string(encoded)
	}
	// Default: compact JSONL. Slices/arrays emit one compact JSON object per line;
	// single objects emit a single compact line (valid JSON and valid 1-line JSONL).
	if out != nil {
		rv := reflect.ValueOf(out)
		if rv.Kind() == reflect.Slice || rv.Kind() == reflect.Array {
			lines := make([]string, 0, rv.Len())
			for i := 0; i < rv.Len(); i++ {
				line, err := json.Marshal(rv.Index(i).Interface())
				if err != nil {
					continue
				}
				lines = append(lines, string(line))
			}
			return strings.Join(lines, "\n")
		}
	}
	encoded, _ := json.Marshal(out)
	return string(encoded)
}

func writeRPC(w http.ResponseWriter, status int, resp rpcResponse) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(resp)
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	rawKey := extractBearer(r)
	if rawKey == "" {
		writeRPC(w, http.StatusUnauthorized, rpcResponse{
			JSONRPC: "2.0",
			Error:   &rpcError{Code: -32001, Message: "missing api key"},
		})
		return
	}
	key, err := s.keys.Verify(r.Context(), rawKey)
	if err != nil {
		writeRPC(w, http.StatusUnauthorized, rpcResponse{
			JSONRPC: "2.0",
			Error:   &rpcError{Code: -32001, Message: err.Error()},
		})
		return
	}

	var req rpcRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeRPC(w, http.StatusBadRequest, rpcResponse{
			JSONRPC: "2.0",
			Error:   &rpcError{Code: -32700, Message: "invalid JSON"},
		})
		return
	}

	switch req.Method {
	case "initialize":
		writeRPC(w, http.StatusOK, rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": protocolVersion,
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "moshiro", "version": "1.0.0"},
			},
		})
	case "notifications/initialized":
		w.WriteHeader(http.StatusNoContent)
	case "ping":
		writeRPC(w, http.StatusOK, rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}})
	case "tools/list":
		visible := make([]map[string]any, 0, len(s.tools))
		for _, t := range s.tools {
			if !key.HasScope(t.Scope) {
				continue
			}
			visible = append(visible, map[string]any{
				"name":        t.Name,
				"description": t.Description,
				"inputSchema": t.InputSchema,
			})
		}
		writeRPC(w, http.StatusOK, rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{"tools": visible},
		})
	case "tools/call":
		var params struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			writeRPC(w, http.StatusOK, rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &rpcError{Code: -32602, Message: "invalid params"},
			})
			return
		}
		tool, ok := s.toolMap[params.Name]
		if !ok {
			writeRPC(w, http.StatusOK, rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &rpcError{Code: -32601, Message: "tool not found"},
			})
			return
		}
		if !key.HasScope(tool.Scope) {
			writeRPC(w, http.StatusOK, rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &rpcError{Code: -32003, Message: "insufficient api key scope: " + tool.Scope},
			})
			return
		}
		out, callErr := tool.Call(r.Context(), key, params.Arguments)
		if s.onCall != nil {
			s.onCall(r.Context(), key, tool, callErr)
		}
		if callErr != nil {
			writeRPC(w, http.StatusOK, rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: map[string]any{
					"isError": true,
					"content": []map[string]any{{"type": "text", "text": callErr.Error()}},
				},
			})
			return
		}
		format := ""
		if v, ok := params.Arguments["format"].(string); ok {
			format = v
		}
		writeRPC(w, http.StatusOK, rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"content": []map[string]any{{"type": "text", "text": encodeToolOutput(out, format)}},
			},
		})
	default:
		writeRPC(w, http.StatusOK, rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32601, Message: "method not found"},
		})
	}
}

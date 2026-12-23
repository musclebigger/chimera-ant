// Package tools gives the Knowledge Control Plane assistant (#12) what a
// person can do on the panel, and nothing else, as tools an agent calls over
// MCP: reading the semantic layer at its versions (the overview, objects in
// a scope, an object with its evidence chain, the graph, Semantic Diff,
// corrections and their contracts) and proposing a correction, which a
// person reviews and submits; the assistant submits nothing itself.
//
// Serve speaks MCP over stdio: JSON-RPC 2.0, one message a line.
package tools

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"oversight/kcp"
)

// protocolVersion is the MCP version the server speaks when the client names
// none.
const protocolVersion = "2025-06-18"

// message is a JSON-RPC 2.0 message: a request when it has an ID, a
// notification when it has none.
type message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// Serve answers the MCP requests read from in on out, with the tools over
// panel, until in ends or ctx is done.
func Serve(ctx context.Context, panel *kcp.Panel, in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 0, 64<<10), 16<<20)
	enc := json.NewEncoder(out)
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var m message
		if err := json.Unmarshal(line, &m); err != nil {
			if err := enc.Encode(response{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{Code: -32700, Message: err.Error()}}); err != nil {
				return err
			}
			continue
		}
		if m.ID == nil {
			continue // a notification: nothing is answered
		}
		result, rerr := answer(ctx, panel, m)
		if err := enc.Encode(response{JSONRPC: "2.0", ID: m.ID, Result: result, Error: rerr}); err != nil {
			return err
		}
	}
	return scanner.Err()
}

// answer is what the request m is answered with.
func answer(ctx context.Context, panel *kcp.Panel, m message) (any, *rpcError) {
	switch m.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(m.Params, &p) // a version not given is ours
		version := p.ProtocolVersion
		if version == "" {
			version = protocolVersion
		}
		return map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "kcp", "version": "1"},
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": catalog}, nil
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(m.Params, &p); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		text, err := call(ctx, panel, p.Name, p.Arguments)
		if errors.Is(err, errNoTool) {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		if err != nil {
			return content(err.Error(), true), nil
		}
		return content(text, false), nil
	}
	return nil, &rpcError{Code: -32601, Message: fmt.Sprintf("no method %q", m.Method)}
}

// content is a tool's result as MCP carries it.
func content(text string, isError bool) map[string]any {
	return map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": isError}
}

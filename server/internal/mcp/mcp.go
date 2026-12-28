// Package mcp 为 Web 服务提供 Model Context Protocol（MCP）端点：
// 外部 AI 工具通过 POST /mcp 发送 JSON-RPC 2.0 请求，按调用者身份
// （PAT 或登录令牌）访问接口文档 / 文档 / 项目 / 变量等业务数据。
//
// 安全边界（与 REST 接口一致，由 service 层的项目权限位保证）：
//   - 调用者身份来自令牌，不能由请求参数指定；所有读写都以该身份调用 service，
//     非项目成员、权限位不足（如只读成员写）一律拒绝；
//   - 平台管理功能（用户管理、权限管理、系统设置、PAT 管理、管理员操作等）
//     不在本包注册，任何情况下都不会出现在工具列表中；
//   - 敏感变量只走与 REST 相同的掩码/明文权限（canRevealValues），不新增旁路；
//   - 工具列表按 MCP 注解区分只读 / 写入 / 外发，客户端可据此提示用户。
package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// supportedProtocols 是服务端实现的 MCP 协议版本（客户端请求其中之一时回显其版本，
// 否则回退到默认版本，由客户端决定是否继续）。与主流客户端 2024-11-05 ~ 2025-06-18 对齐。
var supportedProtocols = map[string]bool{
	"2024-11-05": true,
	"2025-03-26": true,
	"2025-06-18": true,
}

// defaultProtocol 是客户端未指定或不支持的协议版本时的回退值。
const defaultProtocol = "2024-11-05"

// maxBodyBytes 单次 MCP 请求体上限：工具参数含文档正文/请求体，4 MB 足够且避免 OOM。
const maxBodyBytes = 4 << 20

// Tool 是一个可调用的 MCP 工具。
type Tool struct {
	Name        string         `json:"name"`
	Title       string         `json:"title,omitempty"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	// Group 仅用于文档/审计分类（read / write / send），不输出到协议。
	Group string `json:"-"`
	// Write 表示有副作用（创建/更新/删除），客户端应提示确认；ReadOnly 为其反向注解。
	Write bool `json:"-"`
	// Destructive 表示不可恢复或覆盖性写（删除/彻底删除）。
	Destructive bool `json:"-"`
	// Idempotent 表示重复调用结果一致（更新/设置类）。
	Idempotent bool `json:"-"`
	// ReadOnly 为 MCP 标准注解；与 Write 相反，仅只读工具为 true。
	ReadOnly bool `json:"-"`
	// Handler 执行工具并返回 JSON 文本（失败返回 error，由协议层转成 isError）。
	Handler func(ctx context.Context, args map[string]any) (string, error)
}

// ToolError 是带稳定机器可读码的工具失败，便于客户端按码分支而非匹配文案。
type ToolError struct {
	Code    string
	Message string
}

// Error 实现 error 接口。
func (e *ToolError) Error() string { return e.Message }

// 工具错误码（工具契约的一部分，新增可，删除/改语义不可）。
const (
	CodeNotFound   = "NOT_FOUND"
	CodeAmbiguous  = "AMBIGUOUS"
	CodeMissingArg = "MISSING_ARG"
	CodeInvalidArg = "INVALID_ARG"
	CodeForbidden  = "FORBIDDEN"
	CodeFailed     = "FAILED"
	// CodeReadOnly 令牌或调用方设置只拒绝了写操作（令牌只读模式）。
	CodeReadOnly = "READ_ONLY"
)

// toolErr 构造工具错误。
func toolErr(code, msg string) *ToolError { return &ToolError{Code: code, Message: msg} }

// Server 是 MCP 协议处理器：持有已注册工具与可选的 Origin 白名单。
type Server struct {
	// Name/Version 出现在 initialize 的 serverInfo 中。
	Name    string
	Version string
	// Origins 为允许的浏览器 Origin 白名单（空 = 拒绝所有浏览器跨域调用；
	// 无 Origin 头的非浏览器客户端不受限）。
	Origins []string
	// OnCall 是可选调用记录回调：每次 tools/call（成功、失败或被拒绝）都会回调一次。
	// 不记录参数与返回值，仅包含工具名、分组、结果与耗时，避免敏感内容进入审计。
	OnCall func(event CallEvent)

	mu    sync.RWMutex
	tools []Tool
	byNam map[string]Tool
}

// CallEvent 汇总一次工具调用的审计摘要，供外层写 MCP 调用记录。
type CallEvent struct {
	ToolName   string
	Group      string
	ReadOnly   bool
	OK         bool
	DurationMs int64
	// TokenDenied 表示不是业务失败而是被项目只读/权限拒绝。
	TokenDenied bool
}

// NewServer 构造空工具表的 MCP 服务。
func NewServer() *Server {
	return &Server{Name: "api-doc-go", Version: "1.0.0", byNam: map[string]Tool{}}
}

// SetTools 注册工具表，重建名称索引。
func (s *Server) SetTools(tools []Tool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tools = append([]Tool(nil), tools...)
	s.byNam = make(map[string]Tool, len(tools))
	for _, t := range tools {
		s.byNam[t.Name] = t
	}
}

// Tools 返回当前注册并可见的工具（按名称排序，稳定输出）。
func (s *Server) Tools() []Tool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Tool, 0, len(s.tools))
	for _, t := range s.tools {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// ServeHTTP 处理 POST /mcp 的 JSON-RPC 2.0 请求。
// 与 REST 不同，MCP 协议约定失败也返回 HTTP 200 + JSON-RPC error（客户端按 error 解析）。
// 认证由外层中间件完成，本函数只处理协议与工具调用。
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "use POST for MCP JSON-RPC", http.StatusMethodNotAllowed)
		return
	}
	if !s.originAllowed(r.Header.Get("Origin")) {
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err != nil {
		writeRPC(w, rpcResponse{JSONRPC: "2.0", Error: &rpcError{Code: -32700, Message: "payload too large or unreadable"}})
		return
	}
	// 拒绝 batch（MCP 规范不使用 batch，且数组会让单请求解码得到空方法名误导客户端）。
	if trimmed := bytes.TrimSpace(body); len(trimmed) > 0 && trimmed[0] == '[' {
		writeRPC(w, rpcResponse{JSONRPC: "2.0", Error: &rpcError{Code: -32600, Message: "batch requests are not supported"}})
		return
	}
	var req rpcRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeRPC(w, rpcResponse{JSONRPC: "2.0", Error: &rpcError{Code: -32700, Message: "parse error"}})
		return
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		writeRPC(w, rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32600, Message: "invalid request"}})
		return
	}
	// 通知（notifications/initialized 等）无 id，按 JSON-RPC 约定返回 202 无响应体。
	if strings.HasPrefix(req.Method, "notifications/") || len(req.ID) == 0 {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	result, rerr := s.dispatch(r.Context(), &req)
	if rerr != nil {
		writeRPC(w, rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: rerr})
		return
	}
	writeRPC(w, rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: result})
}

// dispatch 分派 JSON-RPC 方法。
func (s *Server) dispatch(ctx context.Context, req *rpcRequest) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		return s.initialize(req.Params), nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": toolListing(s.Tools())}, nil
	case "tools/call":
		return s.callTool(ctx, req.Params)
	default:
		return nil, &rpcError{Code: -32601, Message: "method not found: " + req.Method}
	}
}

// initialize 返回协议版本协商结果、能力声明与 serverInfo。
// instructions 是给模型的固定说明：工具结果均为 JSON 文本，失败见 structuredContent.code；
// 写工具必须注意当前令牌所属用户的项目权限，平台管理类功能不在此服务。
func (s *Server) initialize(params json.RawMessage) map[string]any {
	version := defaultProtocol
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if len(params) > 0 && json.Unmarshal(params, &p) == nil && supportedProtocols[p.ProtocolVersion] {
		version = p.ProtocolVersion
	}
	return map[string]any{
		"protocolVersion": version,
		"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
		"serverInfo":      map[string]any{"name": s.Name, "version": s.Version},
		"instructions": "api-doc-go 接口文档协作平台：按当前令牌身份访问可见项目 / 接口 / 文档 / 分组 / 变量 / 字段映射。" +
			"所有读写均受项目权限位约束（只读成员不能写、非成员不可见）；用户管理、权限管理、系统设置等平台管理功能不开放。" +
			"工具返回 JSON 文本，失败时 isError=true 且 structuredContent.code 为 NOT_FOUND/INVALID_ARG/MISSING_ARG/FORBIDDEN/FAILED。",
	}
}

// callTool 解析参数并调用工具，返回 MCP tools/call 结果（content + structuredContent）。
// 项目级只读拦截在工具 Handler 内完成（返回 READ_ONLY 工具错误），并通知 OnCall 记录本次调用。
func (s *Server) callTool(ctx context.Context, params json.RawMessage) (any, *rpcError) {
	started := time.Now()
	var p struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.Name == "" {
		return nil, &rpcError{Code: -32602, Message: "tools/call needs name and arguments"}
	}
	s.mu.RLock()
	tool, ok := s.byNam[p.Name]
	s.mu.RUnlock()
	if !ok {
		s.notifyCall(CallEvent{ToolName: p.Name, OK: false})
		return nil, &rpcError{Code: -32602, Message: "tool not available: " + p.Name}
	}
	if p.Arguments == nil {
		p.Arguments = map[string]any{}
	}
	text, err := tool.Handler(ctx, p.Arguments)
	denied := false
	if err != nil {
		var te *ToolError
		if errors.As(err, &te) && te.Code == CodeReadOnly {
			denied = true
		}
	}
	s.notifyCall(CallEvent{
		ToolName: tool.Name, Group: tool.Group, ReadOnly: tool.ReadOnly,
		OK: err == nil, DurationMs: time.Since(started).Milliseconds(), TokenDenied: denied,
	})
	if err != nil {
		return toolErrorResult(err), nil
	}
	return toolTextResult(text), nil
}

// notifyCall 通知外部记录一次调用（nil 回调时为空操作）。
func (s *Server) notifyCall(ev CallEvent) {
	if s.OnCall != nil {
		s.OnCall(ev)
	}
}

// toolTextResult 包装工具成功结果：text 内容，若可解析为 JSON 则同时给 structuredContent。
func toolTextResult(text string) map[string]any {
	out := map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}}
	if v, ok := structuredPayload(text); ok {
		out["structuredContent"] = v
	}
	return out
}

// toolErrorResult 包装工具失败结果：isError=true，structuredContent 带 code/message。
func toolErrorResult(err error) map[string]any {
	code := CodeFailed
	var te *ToolError
	if errors.As(err, &te) && te.Code != "" {
		code = te.Code
	}
	message := err.Error()
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": message}},
		"structuredContent": map[string]any{"code": code, "message": message},
		"isError":           true,
	}
}

// structuredPayload 把 JSON 文本解析为结构化值；非单个 JSON 文档时返回 false。
func structuredPayload(text string) (any, bool) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || (trimmed[0] != '{' && trimmed[0] != '[') {
		return nil, false
	}
	var v any
	if err := json.Unmarshal([]byte(trimmed), &v); err != nil {
		return nil, false
	}
	return v, true
}

// toolListing 生成 tools/list 的条目：带 MCP 注解（readOnlyHint/destructiveHint/idempotentHint）。
func toolListing(tools []Tool) []map[string]any {
	list := make([]map[string]any, 0, len(tools))
	for _, t := range tools {
		m := map[string]any{"name": t.Name, "description": t.Description, "inputSchema": t.InputSchema}
		if t.Title != "" {
			m["title"] = t.Title
		}
		ann := map[string]any{}
		if t.ReadOnly {
			ann["readOnlyHint"] = true
		}
		if t.Destructive {
			ann["destructiveHint"] = true
		}
		if t.Idempotent {
			ann["idempotentHint"] = true
		}
		if len(ann) > 0 {
			if _, ok := ann["readOnlyHint"]; !ok {
				ann["readOnlyHint"] = false
			}
			m["annotations"] = ann
		}
		list = append(list, m)
	}
	return list
}

// originAllowed 判断浏览器 Origin 是否允许：无 Origin（非浏览器）放行；
// 有 Origin 时必须在白名单内，空白名单拒绝所有浏览器来源，防止任意网页借用户令牌调用。
func (s *Server) originAllowed(origin string) bool {
	if origin == "" {
		return true
	}
	for _, allowed := range s.Origins {
		if allowed == "*" || strings.EqualFold(strings.TrimSpace(allowed), strings.TrimSpace(origin)) {
			return true
		}
	}
	return false
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// writeRPC 写出 JSON-RPC 响应（HTTP 200，协议约定）。
func writeRPC(w http.ResponseWriter, resp rpcResponse) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(resp)
}

package mcp

import (
	"context"
	"errors"

	"apidoc/internal/pkg/errcode"
	"apidoc/internal/repository"
	"apidoc/internal/service"
)

// identity 是 MCP 调用者的不可变身份：令牌解析结果，任何工具参数都不能覆盖。
// 所有工具都用这份身份调用 service，由 service 的项目权限位执行校验。
type identity struct {
	userID uint64
	typ    int8
}

// Toolset 把业务 service 适配为 MCP 工具表，绑定到一个确定的调用者身份。
type Toolset struct {
	svc *service.Service
	id  identity
}

// NewToolset 构造绑定调用者身份的工具集。
func NewToolset(svc *service.Service, userID uint64, typ int8) *Toolset {
	return &Toolset{svc: svc, id: identity{userID: userID, typ: typ}}
}

// Tools 返回全部注册工具。这里刻意**不包含**用户管理、权限管理、PAT/令牌管理、
// 系统设置、管理员接口等平台管理功能：它们不是项目业务数据，MCP 一律不开放。
// 项目级 MCP 访问权限（project.mcp_mode）：读工具在项目「关闭」时被拒，写工具在「只读/关闭」时被拒。
func (t *Toolset) Tools() []Tool {
	out := make([]Tool, 0, 40)
	reads := t.readTools()
	for i := range reads {
		reads[i].Handler = t.wrapReadGuard(reads[i].Name, reads[i].Handler)
	}
	out = append(out, reads...)
	writes := t.writeTools()
	for i := range writes {
		writes[i].Handler = t.wrapWriteGuard(writes[i].Name, writes[i].Handler)
	}
	out = append(out, writes...)
	return out
}

// fromBiz 把 service 层的业务错误映射为稳定的工具错误码。
// 403 明确映射为 FORBIDDEN，避免客户端把无权限误当成参数错误重试。
func fromBiz(err error) error {
	if err == nil {
		return nil
	}
	var be *service.BizError
	if errors.As(err, &be) {
		switch be.Code {
		case errcode.CodeForbidden:
			return toolErr(CodeForbidden, be.Msg)
		case errcode.CodeParamError:
			return toolErr(CodeInvalidArg, be.Msg)
		}
		return toolErr(CodeFailed, be.Msg)
	}
	if errors.Is(err, repository.ErrNotFound) {
		return toolErr(CodeNotFound, "数据不存在")
	}
	return toolErr(CodeFailed, "操作失败")
}

// readTool 构造只读工具（readOnlyHint=true）。
func readTool(name, title, desc string, inputSchema map[string]any,
	handler func(ctx context.Context, args map[string]any) (string, error)) Tool {
	return Tool{
		Name: name, Title: title, Description: desc, InputSchema: inputSchema,
		Group: "read", ReadOnly: true, Handler: handler,
	}
}

// writeTool 构造写入工具（Write=true，默认非破坏、幂等）。
func writeTool(name, title, desc string, inputSchema map[string]any,
	handler func(ctx context.Context, args map[string]any) (string, error)) Tool {
	return Tool{
		Name: name, Title: title, Description: desc, InputSchema: inputSchema,
		Group: "write", Write: true, Idempotent: true, Handler: handler,
	}
}

// destructiveTool 构造破坏性写入工具（删除类，destructiveHint=true）。
func destructiveTool(name, title, desc string, inputSchema map[string]any,
	handler func(ctx context.Context, args map[string]any) (string, error)) Tool {
	return Tool{
		Name: name, Title: title, Description: desc, InputSchema: inputSchema,
		Group: "write", Write: true, Destructive: true, Handler: handler,
	}
}

// 权限位别名：仅用于工具描述与文档，真实校验始终在 service 层进行。

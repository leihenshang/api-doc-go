package mcp

import (
	"context"

	"apidoc/internal/model"
)

// project_guard.go：MCP 工具的项目级访问权限拦截（三态）。
// 项目的 MCP 权限由项目负责人按项目配置（project.mcp_mode）：
//   - 0 读写（默认）：读写工具都可用；
//   - 1 只读：写工具返回 READ_ONLY，读工具正常；
//   - 2 关闭：读写工具均返回 READ_ONLY（该项目整体不对 MCP 开放）。
// 写工具在进入业务逻辑前先解析目标项目；读工具在项目关闭时被拒。
// 解析项目时复用 service 的读权限方法，非成员会先得到 FORBIDDEN（权限优先于只读）。

// projectIDForWrite 解析写工具的目标项目 id。
// 返回 0 表示该工具不针对已有项目（如 create_project，新建项目默认可写）。
func (t *Toolset) projectIDForWrite(ctx context.Context, name string, args map[string]any) (uint64, error) {
	switch name {
	case "create_project":
		return 0, nil
	case "update_project", "create_group", "create_api", "create_doc",
		"create_variable_env", "create_variable", "create_field_mapping":
		return argID(args, "project_id")
	case "update_group", "delete_group":
		id, err := argID(args, "group_id")
		if err != nil {
			return 0, err
		}
		g, err := t.svc.GetGroup(ctx, t.id.userID, t.id.typ, id)
		if err != nil {
			return 0, fromBiz(err)
		}
		return g.ProjectID, nil
	case "update_api", "delete_api":
		id, err := argID(args, "api_id")
		if err != nil {
			return 0, err
		}
		a, err := t.svc.GetApi(ctx, t.id.userID, t.id.typ, id)
		if err != nil {
			return 0, fromBiz(err)
		}
		return a.ProjectID, nil
	case "update_doc", "delete_doc":
		id, err := argID(args, "doc_id")
		if err != nil {
			return 0, err
		}
		d, err := t.svc.GetDoc(ctx, t.id.userID, t.id.typ, id)
		if err != nil {
			return 0, fromBiz(err)
		}
		return d.ProjectID, nil
	case "update_variable_env", "set_default_variable_env", "delete_variable_env":
		id, err := argID(args, "env_id")
		if err != nil {
			return 0, err
		}
		e, err := t.svc.GetVariableEnv(ctx, t.id.userID, t.id.typ, id)
		if err != nil {
			return 0, fromBiz(err)
		}
		return e.ProjectID, nil
	case "update_variable", "delete_variable":
		id, err := argID(args, "variable_id")
		if err != nil {
			return 0, err
		}
		v, err := t.svc.GetVariable(ctx, t.id.userID, t.id.typ, id)
		if err != nil {
			return 0, fromBiz(err)
		}
		return v.ProjectID, nil
	case "update_field_mapping", "delete_field_mapping":
		id, err := argID(args, "mapping_id")
		if err != nil {
			return 0, err
		}
		fm, err := t.svc.GetFieldMapping(ctx, t.id.userID, t.id.typ, id)
		if err != nil {
			return 0, fromBiz(err)
		}
		return fm.ProjectID, nil
	}
	return 0, nil
}

// projectIDForRead 解析读工具的目标项目 id；search 与无项目归属的工具返回 0。
func (t *Toolset) projectIDForRead(ctx context.Context, name string, args map[string]any) (uint64, error) {
	switch name {
	case "get_api":
		id, err := argID(args, "api_id")
		if err != nil {
			return 0, err
		}
		a, err := t.svc.GetApi(ctx, t.id.userID, t.id.typ, id)
		if err != nil {
			return 0, fromBiz(err)
		}
		return a.ProjectID, nil
	case "get_doc":
		id, err := argID(args, "doc_id")
		if err != nil {
			return 0, err
		}
		d, err := t.svc.GetDoc(ctx, t.id.userID, t.id.typ, id)
		if err != nil {
			return 0, fromBiz(err)
		}
		return d.ProjectID, nil
	}
	if _, ok := args["project_id"]; ok {
		return argID(args, "project_id")
	}
	return 0, nil
}

// ensureProjectWritable 检查写工具目标项目是否允许 MCP 写入。
// 只读（1）与关闭（2）都拒绝写工具，错误码统一为 READ_ONLY。
func (t *Toolset) ensureProjectWritable(ctx context.Context, name string, args map[string]any) error {
	pid, err := t.projectIDForWrite(ctx, name, args)
	if err != nil {
		return err
	}
	if pid == 0 {
		return nil
	}
	switch t.svc.ProjectMCPMode(ctx, pid) {
	case model.ProjectMCPOff:
		return toolErr(CodeReadOnly, "该项目的 MCP 已关闭，不能调用工具 "+name)
	case model.ProjectMCPReadOnly:
		return toolErr(CodeReadOnly, "该项目已设置 MCP 只读，不能调用写入工具 "+name)
	}
	return nil
}

// ensureProjectReadable 检查读工具目标项目是否未关闭 MCP。
func (t *Toolset) ensureProjectReadable(ctx context.Context, name string, args map[string]any) error {
	pid, err := t.projectIDForRead(ctx, name, args)
	if err != nil {
		return err
	}
	if pid > 0 && t.svc.ProjectMCPMode(ctx, pid) == model.ProjectMCPOff {
		return toolErr(CodeReadOnly, "该项目的 MCP 已关闭，不能调用工具 "+name)
	}
	return nil
}

// wrapWriteGuard 给写工具包一层项目 MCP 权限预检。
func (t *Toolset) wrapWriteGuard(name string, h func(context.Context, map[string]any) (string, error)) func(context.Context, map[string]any) (string, error) {
	return func(ctx context.Context, args map[string]any) (string, error) {
		if err := t.ensureProjectWritable(ctx, name, args); err != nil {
			return "", err
		}
		return h(ctx, args)
	}
}

// wrapReadGuard 给读工具包一层项目 MCP 关闭预检（只读项目仍可读）。
func (t *Toolset) wrapReadGuard(name string, h func(context.Context, map[string]any) (string, error)) func(context.Context, map[string]any) (string, error) {
	return func(ctx context.Context, args map[string]any) (string, error) {
		if err := t.ensureProjectReadable(ctx, name, args); err != nil {
			return "", err
		}
		return h(ctx, args)
	}
}

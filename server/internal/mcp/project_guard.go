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
		d, err := t.svc.GetDocForGuard(ctx, t.id.userID, t.id.typ, id)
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
		d, err := t.svc.GetDocForGuard(ctx, t.id.userID, t.id.typ, id)
		if err != nil {
			return 0, fromBiz(err)
		}
		return d.ProjectID, nil
	}
	// check_project_access 的契约是「返回当前用户在该项目的权限位（0 为非成员）」，
	// 由工具自身返回 0，不按项目关闭/权限拦截。
	if name == "check_project_access" {
		return 0, nil
	}
	if _, ok := args["project_id"]; ok {
		return argID(args, "project_id")
	}
	return 0, nil
}

// ensureProjectWritable 检查写工具目标项目是否允许 MCP 写入。
// 先校验调用者对项目的权限（非成员 / 权限不足优先返回 FORBIDDEN，不泄漏项目 MCP 状态），
// 再检查项目级 MCP 模式：只读（1）与关闭（2）都拒绝写工具，错误码统一为 READ_ONLY。
func (t *Toolset) ensureProjectWritable(ctx context.Context, name string, args map[string]any) error {
	pid, err := t.projectIDForWrite(ctx, name, args)
	if err != nil {
		return err
	}
	if pid == 0 {
		// 不指向已有项目的写工具（如 create_project）仍需带目标项目字段时的权限校验：
		// create_group/create_api 等已由 projectIDForWrite 返回 project_id；这里只剩 create_project。
		return nil
	}
	if err := t.ensureWritePerm(ctx, name, args, pid); err != nil {
		return err
	}
	switch t.svc.ProjectMCPMode(ctx, pid) {
	case model.ProjectMCPOff:
		return toolErr(CodeReadOnly, "该项目的 MCP 已关闭，不能调用工具 "+name)
	case model.ProjectMCPReadOnly:
		return toolErr(CodeReadOnly, "该项目已设置 MCP 只读，不能调用写入工具 "+name)
	}
	return nil
}

// ensureWritePerm 在项目级 MCP 模式判定前先校验调用者的写权限位。
// 非成员/只读成员应直接得到 FORBIDDEN，而不是先看到「项目 MCP 已关闭/只读」的状态信息。
// 权限位口径与 service 层保持一致（创建/更新/删除分别校验对应位）；无论工具是按
// project_id 还是按实体 id 定位，都要先做这一步。
func (t *Toolset) ensureWritePerm(ctx context.Context, name string, args map[string]any, pid uint64) error {
	if pid == 0 {
		return nil
	}
	need, err := t.writePermNeed(ctx, name, args, pid)
	if err != nil {
		return err
	}
	if err := t.svc.CheckProjectPermission(ctx, t.id.userID, t.id.typ, pid, need); err != nil {
		return fromBiz(err)
	}
	return nil
}

// writePermNeed 返回写工具在 service 层所需的权限位（与 service 实现保持一致）。
// 用于「权限优先、模式其次」的预检：先确认调用者有对应权限位，再判断项目 MCP 模式。
func (t *Toolset) writePermNeed(ctx context.Context, name string, args map[string]any, pid uint64) (int8, error) {
	switch name {
	case "update_project", "update_group", "update_api", "update_doc",
		"update_variable_env", "set_default_variable_env", "update_variable", "update_field_mapping":
		return model.PermUpdate, nil
	case "delete_group", "delete_api", "delete_doc", "delete_variable_env", "delete_field_mapping":
		return model.PermDelete, nil
	case "delete_variable":
		// 请求级变量用 update 位，项目/分组级用 delete 位（与 service.DeleteVariable 一致）。
		id, err := argID(args, "variable_id")
		if err != nil {
			return 0, err
		}
		v, err := t.svc.GetVariable(ctx, t.id.userID, t.id.typ, id)
		if err != nil {
			return 0, fromBiz(err)
		}
		if v.Scope == model.VarScopeRequest {
			return model.PermUpdate, nil
		}
		return model.PermDelete, nil
	case "create_project":
		return 0, nil
	case "create_group", "create_api", "create_doc", "create_variable_env", "create_variable", "create_field_mapping":
		return model.PermCreate, nil
	}
	return model.PermCreate, nil
}

// ensureProjectReadable 检查读工具目标项目是否未关闭 MCP。
// 权限优先：先校验读权限（非成员 FORBIDDEN），再判断项目关闭状态。
func (t *Toolset) ensureProjectReadable(ctx context.Context, name string, args map[string]any) error {
	pid, err := t.projectIDForRead(ctx, name, args)
	if err != nil {
		return err
	}
	if pid == 0 {
		return nil
	}
	if err := t.svc.CheckProjectPermission(ctx, t.id.userID, t.id.typ, pid, model.PermQuery); err != nil {
		return fromBiz(err)
	}
	if t.svc.ProjectMCPMode(ctx, pid) == model.ProjectMCPOff {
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

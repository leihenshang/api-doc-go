package mcp

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// argString 取字符串参数（去首尾空白；非字符串视为空）。
func argString(args map[string]any, key string) string {
	v, ok := args[key]
	if !ok || v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case json.Number:
		return strings.TrimSpace(t.String())
	case float64:
		if t == float64(int64(t)) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(t)
	default:
		return ""
	}
}

// argRequired 取必填字符串参数；缺失/空返回 MISSING_ARG 工具错误。
func argRequired(args map[string]any, key string) (string, error) {
	v := argString(args, key)
	if v == "" {
		return "", toolErr(CodeMissingArg, "缺少必填参数 "+key)
	}
	return v, nil
}

// argInt 取整数参数（接受 JSON 数字或数字字符串）。
func argInt(args map[string]any, key string) (int64, bool) {
	v, ok := args[key]
	if !ok || v == nil {
		return 0, false
	}
	switch t := v.(type) {
	case float64:
		return int64(t), true
	case int64:
		return t, true
	case int:
		return int64(t), true
	case json.Number:
		n, err := t.Int64()
		if err != nil {
			if f, ferr := t.Float64(); ferr == nil {
				return int64(f), true
			}
			return 0, false
		}
		return n, true
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(t), 10, 64)
		if err != nil {
			return 0, false
		}
		return n, true
	default:
		return 0, false
	}
}

// argID 取必填正整数 id 参数。
func argID(args map[string]any, key string) (uint64, error) {
	n, ok := argInt(args, key)
	if !ok || n <= 0 {
		return 0, toolErr(CodeMissingArg, "缺少必填正整数参数 "+key)
	}
	return uint64(n), nil
}

// argBool 取布尔参数（接受 bool / "true" / "1"）。
func argBool(args map[string]any, key string) (bool, bool) {
	v, ok := args[key]
	if !ok || v == nil {
		return false, false
	}
	switch t := v.(type) {
	case bool:
		return t, true
	case string:
		switch strings.ToLower(strings.TrimSpace(t)) {
		case "true", "1", "yes":
			return true, true
		case "false", "0", "no":
			return false, true
		}
	case float64:
		return t != 0, true
	}
	return false, false
}

// argRawJSON 取 JSON 字段：原生对象/数组直接编码，字符串则校验后原样使用。
func argRawJSON(args map[string]any, key string) (json.RawMessage, bool, error) {
	v, ok := args[key]
	if !ok || v == nil {
		return nil, false, nil
	}
	switch t := v.(type) {
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return nil, false, nil
		}
		if !json.Valid([]byte(s)) {
			return nil, false, toolErr(CodeInvalidArg, key+" 不是合法 JSON")
		}
		return json.RawMessage(s), true, nil
	default:
		b, err := json.Marshal(t)
		if err != nil {
			return nil, false, toolErr(CodeInvalidArg, key+" 无法序列化为 JSON")
		}
		return b, true, nil
	}
}

// argBoolPtr 取可选布尔值并转为 0/1 指针（用于 DTO 的三态字段）。
func argBoolPtr(args map[string]any, key string) *int8 {
	if v, ok := argBool(args, key); ok {
		n := int8(0)
		if v {
			n = 1
		}
		return &n
	}
	return nil
}

// int8Ptr 返回 int8 值指针。
func int8Ptr(v int8) *int8 { return &v }

// argStringPtr 取可选字符串并返回指针（区分「未传」与「传空串清空」）。
// 显式传 null 视为「未传」返回 nil，避免把 null 当成空串把已有值清空。
func argStringPtr(args map[string]any, key string) *string {
	if v, ok := args[key]; !ok || v == nil {
		return nil
	}
	s := argString(args, key)
	return &s
}

// argFlag 取 0/1 标志参数：接受数字或布尔（true/false），归一为 0/1。
// 用于 is_secret 等 schema 标注为 boolean 的字段，避免布尔值被按整数解析成 0。
func argFlag(args map[string]any, key string) (int8, bool) {
	if v, ok := argBool(args, key); ok {
		if v {
			return 1, true
		}
		return 0, true
	}
	if v, ok := argInt(args, key); ok {
		if v != 0 {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

// jsonText 将任意值编码为紧凑 JSON 文本。
func jsonText(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("序列化结果失败: %w", err)
	}
	return string(b), nil
}

// schema 构造 JSON Schema 对象。
func schema(props map[string]any, required ...string) map[string]any {
	out := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		out["required"] = required
	}
	return out
}

// prop 构造字符串属性 schema。
func prop(typ, desc string) map[string]any {
	return map[string]any{"type": typ, "description": desc}
}

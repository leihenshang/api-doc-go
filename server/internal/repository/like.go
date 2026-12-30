package repository

import "strings"

// escapeLike 转义 SQL LIKE 通配符（% _ \），使用户输入按字面匹配。
// 调用方需在查询中配合 ESCAPE '\' 子句（SQLite / PostgreSQL 均支持）。
func escapeLike(s string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return replacer.Replace(s)
}

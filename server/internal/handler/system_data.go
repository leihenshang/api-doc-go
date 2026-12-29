// 系统数据导出/导入接口（仅超级管理员可调用）。
// 导出返回原始数据包文件流（非统一 JSON 包装）；导入接受文件原文（支持 multipart 或 raw body）。
package handler

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"apidoc/internal/pkg/errcode"
	"apidoc/internal/pkg/response"
	"apidoc/internal/service"

	"github.com/gin-gonic/gin"
)

// maxSystemDataBodyBytes 系统数据导入请求体上限（逻辑全量包可能较大）。
const maxSystemDataBodyBytes = 256 << 20 // 256MB

// ExportSystemData 处理 GET /api/v1/user/admin/system/export?encrypt=1。
// 成功时直接返回 ZIP 附件字节流（manifest.json + files/），并在 X-Encrypted 标明是否加密。
func (h *Handler) ExportSystemData(c *gin.Context) {
	encrypt := c.Query("encrypt") == "1" || c.Query("encrypt") == "true"
	data, encrypted, err := h.svc.ExportSystemData(c.Request.Context(), principalUser(c), encrypt)
	if err != nil {
		fail(c, err)
		return
	}
	name := "api-doc-go-system-" + time.Now().Format("20060102-150405") + ".zip"
	if encrypted {
		name += ".enc"
	}
	contentType := "application/zip"
	if encrypted {
		contentType = "application/octet-stream"
	}
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, name))
	c.Header("X-Encrypted", fmt.Sprintf("%t", encrypted))
	c.Data(http.StatusOK, contentType, data)
}

// ImportSystemData 处理 POST /api/user/admin/system/import?mode=&key=。
// 请求体可为 multipart（字段 file）或 raw body（ZIP / 旧版 JSON / .enc 二进制）。
func (h *Handler) ImportSystemData(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxSystemDataBodyBytes)
	raw, err := readSystemDataBody(c)
	if err != nil || len(raw) == 0 {
		response.Fail(c, errcode.CodeParamError, "请求体为空")
		return
	}
	// 密钥优先取请求头 X-Backup-Key（不落访问日志/URL），其次 query key（兼容命令行/curl）。
	key := strings.TrimSpace(c.GetHeader("X-Backup-Key"))
	if key == "" {
		key = strings.TrimSpace(c.Query("key"))
	}
	res, err := h.svc.ImportSystemData(c.Request.Context(), principalUser(c), service.IncomingSystemData{
		Raw:  raw,
		Mode: strings.TrimSpace(c.Query("mode")),
		Key:  key,
	})
	if err != nil {
		fail(c, err)
		return
	}
	response.OK(c, res)
}

// readSystemDataBody 读取导入文件内容：multipart 字段 file 优先，否则读取整个 raw body。
func readSystemDataBody(c *gin.Context) ([]byte, error) {
	ct := c.GetHeader("Content-Type")
	if strings.HasPrefix(ct, "multipart/form-data") {
		fh, err := c.FormFile("file")
		if err != nil {
			return nil, err
		}
		f, err := fh.Open()
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return io.ReadAll(f)
	}
	return io.ReadAll(c.Request.Body)
}

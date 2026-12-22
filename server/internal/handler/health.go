package handler

import (
	"apidoc/internal/job"
	"apidoc/internal/pkg/response"

	"github.com/gin-gonic/gin"
)

// Health 处理 GET /api/health，用作存活探针。
// backup 字段暴露内置备份状态：PostgreSQL 缺 pg_dump 等情况下 available=false 且带 reason
// （标记「备份未启用」），不包含密钥、路径等敏感细节。
func (h *Handler) Health(c *gin.Context) {
	st := job.CurrentBackupStatus()
	response.OK(c, gin.H{
		"status": "ok",
		"driver": "ready",
		"backup": gin.H{
			"enabled":   st.Enabled,
			"driver":    st.Driver,
			"available": st.Available,
			"reason":    st.Reason,
		},
	})
}

package service

import (
	"context"
	"crypto/rand"
	"fmt"
	"math/big"
	"time"

	"apidoc/internal/dto"
	"apidoc/internal/model"
	"apidoc/internal/pkg/page"
)

// ---- 消息 / 验证码 ----

// SendMessage 生成并保存验证码（邮件/短信通道未接入时仅落库，供开发联调）。
func (s *Service) SendMessage(ctx context.Context, req dto.MessageSendReq) error {
	code, err := randomCode(6)
	if err != nil {
		return err
	}
	m := &model.Message{
		ReceiveSource: req.ReceiveSource, SendType: req.SendType, Code: code, Title: "验证码",
		Content:    fmt.Sprintf("你的验证码是 %s，10 分钟内有效。", code),
		ExpireTime: time.Now().Add(10 * time.Minute),
	}
	return s.repo.CreateMessage(ctx, m)
}

// randomCode 生成 n 位数字验证码。
func randomCode(n int) (string, error) {
	var sb [6]byte
	for i := 0; i < n; i++ {
		v, err := rand.Int(rand.Reader, big.NewInt(10))
		if err != nil {
			return "", err
		}
		sb[i] = byte('0' + v.Int64())
	}
	return string(sb[:n]), nil
}

// ---- 站内通知 ----

// Notify 创建站内通知。
func (s *Service) Notify(ctx context.Context, receiver uint64, title, content string) error {
	return s.repo.CreateNotification(ctx, &model.Notification{Receiver: receiver, Title: title, Content: content, SendType: 1})
}

// ListNotifications 分页列出收件人通知。
func (s *Service) ListNotifications(ctx context.Context, receiver uint64, q page.Query) (page.Result[model.Notification], error) {
	q.Normalize()
	items, total, err := s.repo.ListNotifications(ctx, receiver, q)
	if err != nil {
		return page.Result[model.Notification]{}, err
	}
	return page.NewResult(items, total, q), nil
}

// MarkNotificationRead 标记通知已读：receiver 必须下沉到查询条件，避免越权标记他人通知。
func (s *Service) MarkNotificationRead(ctx context.Context, receiver, id uint64) error {
	return s.repo.MarkNotificationRead(ctx, receiver, id)
}

// ---- 操作日志 ----

// ListLogs 分页查询操作日志。
func (s *Service) ListLogs(ctx context.Context, userID uint64, userType int8, projectID, objectID uint64, typ int8, q page.Query) (page.Result[model.OperationLog], error) {
	if err := s.ensureProjectPermission(ctx, userID, typ, projectID, model.PermQuery); err != nil {
		return page.Result[model.OperationLog]{}, err
	}
	q.Normalize()
	items, total, err := s.repo.ListLogs(ctx, projectID, objectID, typ, q)
	if err != nil {
		return page.Result[model.OperationLog]{}, err
	}
	return page.NewResult(items, total, q), nil
}

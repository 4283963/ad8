package alert

import (
	"context"
	"fmt"
	"log"
)

type Store interface {
	GetUsage(ctx context.Context, groupID string) (int64, error)
	GetEmail(ctx context.Context, groupID string) (string, error)
	TrySetAlertSent(ctx context.Context, groupID string, ttlSeconds int) (bool, error)
}

type MailSender interface {
	Send(to []string, subject, body string) error
}

type Manager struct {
	store            Store
	mailer           MailSender
	thresholdPercent float64
	maxBytes         int64
	alertCooldown    int
}

type Config struct {
	ThresholdPercent float64
	MaxBytes         int64
	AlertCooldown    int
}

func NewManager(store Store, mailer MailSender, cfg Config) *Manager {
	if cfg.ThresholdPercent <= 0 || cfg.ThresholdPercent > 100 {
		cfg.ThresholdPercent = 95
	}
	if cfg.AlertCooldown <= 0 {
		cfg.AlertCooldown = 86400
	}
	return &Manager{
		store:            store,
		mailer:           mailer,
		thresholdPercent: cfg.ThresholdPercent,
		maxBytes:         cfg.MaxBytes,
		alertCooldown:    cfg.AlertCooldown,
	}
}

func (m *Manager) CheckAndAlert(ctx context.Context, groupID string, afterUse int64) {
	threshold := int64(float64(m.maxBytes) * m.thresholdPercent / 100)
	if afterUse < threshold {
		return
	}

	email, err := m.store.GetEmail(ctx, groupID)
	if err != nil {
		log.Printf("alert: failed to get email for group %s: %v", groupID, err)
		return
	}
	if email == "" {
		return
	}

	shouldSend, err := m.store.TrySetAlertSent(ctx, groupID, m.alertCooldown)
	if err != nil {
		log.Printf("alert: failed to check alert sent for group %s: %v", groupID, err)
		return
	}
	if !shouldSend {
		return
	}

	usagePercent := float64(afterUse) * 100 / float64(m.maxBytes)
	subject := fmt.Sprintf("[警告] 小组 %s 存储空间已使用 %.1f%%", groupID, usagePercent)
	body := m.buildBody(groupID, afterUse, usagePercent)

	go func() {
		if err := m.mailer.Send([]string{email}, subject, body); err != nil {
			log.Printf("alert: failed to send alert email to %s: %v", email, err)
		} else {
			log.Printf("alert: sent quota warning email to %s for group %s", email, groupID)
		}
	}()
}

func (m *Manager) buildBody(groupID string, usage int64, percent float64) string {
	return fmt.Sprintf(`小组 %s 存储空间告警：

当前已使用：%d 字节 (%.1f%%)
总配额：%d 字节
阈值：%.0f%%

请及时清理文件或申请扩容。

-- 配额系统自动发送`,
		groupID, usage, percent, m.maxBytes, m.thresholdPercent)
}

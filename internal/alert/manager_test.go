package alert

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

type mockAlertStore struct {
	mu        sync.Mutex
	usage     map[string]int64
	emails    map[string]string
	alertSent map[string]time.Time
	getErr    error
}

func (m *mockAlertStore) GetUsage(_ context.Context, groupID string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.getErr != nil {
		return 0, m.getErr
	}
	return m.usage[groupID], nil
}

func (m *mockAlertStore) GetEmail(_ context.Context, groupID string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.getErr != nil {
		return "", m.getErr
	}
	return m.emails[groupID], nil
}

func (m *mockAlertStore) TrySetAlertSent(_ context.Context, groupID string, ttlSeconds int) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if sent, ok := m.alertSent[groupID]; ok && time.Since(sent) < time.Duration(ttlSeconds)*time.Second {
		return false, nil
	}
	m.alertSent[groupID] = time.Now()
	return true, nil
}

type mockMailer struct {
	mu       sync.Mutex
	sent     []mockEmail
	sendErr  error
	waitChan chan struct{}
}

type mockEmail struct {
	To      []string
	Subject string
	Body    string
}

func (m *mockMailer) Send(to []string, subject, body string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sendErr != nil {
		return m.sendErr
	}
	m.sent = append(m.sent, mockEmail{To: to, Subject: subject, Body: body})
	if m.waitChan != nil {
		close(m.waitChan)
	}
	return nil
}

func (m *mockMailer) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sent)
}

func (m *mockMailer) lastEmail() mockEmail {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.sent) == 0 {
		return mockEmail{}
	}
	return m.sent[len(m.sent)-1]
}

func TestCheckAndAlert_BelowThreshold_NoEmail(t *testing.T) {
	store := &mockAlertStore{
		usage:     map[string]int64{"group-a": 800},
		emails:    map[string]string{"group-a": "owner@example.com"},
		alertSent: make(map[string]time.Time),
	}
	mailer := &mockMailer{}

	mgr := NewManager(store, mailer, Config{
		ThresholdPercent: 95,
		MaxBytes:         1000,
		AlertCooldown:    3600,
	})

	mgr.CheckAndAlert(context.Background(), "group-a", 800)
	time.Sleep(50 * time.Millisecond)

	if mailer.count() != 0 {
		t.Errorf("expected no email sent, got %d emails", mailer.count())
	}
}

func TestCheckAndAlert_AboveThreshold_SendsEmail(t *testing.T) {
	store := &mockAlertStore{
		usage:     map[string]int64{"group-a": 900},
		emails:    map[string]string{"group-a": "owner@example.com"},
		alertSent: make(map[string]time.Time),
	}
	mailer := &mockMailer{waitChan: make(chan struct{})}

	mgr := NewManager(store, mailer, Config{
		ThresholdPercent: 95,
		MaxBytes:         1000,
		AlertCooldown:    3600,
	})

	mgr.CheckAndAlert(context.Background(), "group-a", 960)
	select {
	case <-mailer.waitChan:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("timeout waiting for email")
	}

	if mailer.count() != 1 {
		t.Errorf("expected 1 email sent, got %d", mailer.count())
	}

	email := mailer.lastEmail()
	if len(email.To) != 1 || email.To[0] != "owner@example.com" {
		t.Errorf("expected email to owner@example.com, got %v", email.To)
	}
	if email.Subject == "" {
		t.Error("expected non-empty subject")
	}
	if email.Body == "" {
		t.Error("expected non-empty body")
	}
}

func TestCheckAndAlert_NoEmailConfigured_NoEmail(t *testing.T) {
	store := &mockAlertStore{
		usage:     map[string]int64{"group-a": 900},
		emails:    map[string]string{},
		alertSent: make(map[string]time.Time),
	}
	mailer := &mockMailer{}

	mgr := NewManager(store, mailer, Config{
		ThresholdPercent: 95,
		MaxBytes:         1000,
		AlertCooldown:    3600,
	})

	mgr.CheckAndAlert(context.Background(), "group-a", 960)
	time.Sleep(50 * time.Millisecond)

	if mailer.count() != 0 {
		t.Errorf("expected no email sent, got %d", mailer.count())
	}
}

func TestCheckAndAlert_Cooldown_PreventsDuplicate(t *testing.T) {
	store := &mockAlertStore{
		usage:     map[string]int64{"group-a": 900},
		emails:    map[string]int64{"group-a": "owner@example.com"},
		alertSent: make(map[string]time.Time),
	}
	firstChan := make(chan struct{})
	mailer := &mockMailer{waitChan: firstChan}

	mgr := NewManager(store, mailer, Config{
		ThresholdPercent: 95,
		MaxBytes:         1000,
		AlertCooldown:    3600,
	})

	mgr.CheckAndAlert(context.Background(), "group-a", 960)
	select {
	case <-firstChan:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("timeout waiting for first email")
	}

	mailer.waitChan = make(chan struct{})
	mgr.CheckAndAlert(context.Background(), "group-a", 970)
	time.Sleep(100 * time.Millisecond)

	if mailer.count() != 1 {
		t.Errorf("expected only 1 email after second call (cooldown), got %d", mailer.count())
	}
}

func TestCheckAndAlert_AboveExactThreshold(t *testing.T) {
	store := &mockAlertStore{
		usage:     map[string]int64{"group-a": 949},
		emails:    map[string]string{"group-a": "owner@example.com"},
		alertSent: make(map[string]time.Time),
	}
	mailer := &mockMailer{waitChan: make(chan struct{})}

	mgr := NewManager(store, mailer, Config{
		ThresholdPercent: 95,
		MaxBytes:         1000,
		AlertCooldown:    3600,
	})

	mgr.CheckAndAlert(context.Background(), "group-a", 950)
	select {
	case <-mailer.waitChan:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("timeout waiting for email")
	}

	if mailer.count() != 1 {
		t.Errorf("expected 1 email at exactly 95%%, got %d", mailer.count())
	}
}

func TestCheckAndAlert_DifferentGroups_Independent(t *testing.T) {
	store := &mockAlertStore{
		usage:     map[string]int64{"group-a": 900, "group-b": 900},
		emails:    map[string]string{"group-a": "a@example.com", "group-b": "b@example.com"},
		alertSent: make(map[string]time.Time),
	}
	mailer := &mockMailer{}

	mgr := NewManager(store, mailer, Config{
		ThresholdPercent: 95,
		MaxBytes:         1000,
		AlertCooldown:    3600,
	})

	done := make(chan struct{}, 2)
	mailer.mu.Lock()
	origCount := len(mailer.sent)
	mailer.mu.Unlock()

	go func() {
		ch := make(chan struct{})
		mailer.mu.Lock()
		mailer.waitChan = ch
		mailer.mu.Unlock()
		mgr.CheckAndAlert(context.Background(), "group-a", 960)
		select {
		case <-ch:
		case <-time.After(500 * time.Millisecond):
		}
		done <- struct{}{}
	}()

	go func() {
		ch := make(chan struct{})
		mailer.mu.Lock()
		mailer.waitChan = ch
		mailer.mu.Unlock()
		mgr.CheckAndAlert(context.Background(), "group-b", 970)
		select {
		case <-ch:
		case <-time.After(500 * time.Millisecond):
		}
		done <- struct{}{}
	}()

	<-done
	<-done

	mailer.mu.Lock()
	count := len(mailer.sent) - origCount
	mailer.mu.Unlock()

	if count != 2 {
		t.Errorf("expected 2 emails for 2 different groups, got %d", count)
	}
}

func TestCheckAndAlert_StoreError_HandledGracefully(t *testing.T) {
	store := &mockAlertStore{
		usage:     map[string]int64{"group-a": 900},
		emails:    map[string]string{"group-a": "owner@example.com"},
		alertSent: make(map[string]time.Time),
		getErr:    errors.New("redis down"),
	}
	mailer := &mockMailer{}

	mgr := NewManager(store, mailer, Config{
		ThresholdPercent: 95,
		MaxBytes:         1000,
		AlertCooldown:    3600,
	})

	mgr.CheckAndAlert(context.Background(), "group-a", 960)
	time.Sleep(50 * time.Millisecond)

	if mailer.count() != 0 {
		t.Errorf("expected no email on store error, got %d", mailer.count())
	}
}

func TestCheckAndAlert_MailerError_HandledGracefully(t *testing.T) {
	store := &mockAlertStore{
		usage:     map[string]int64{"group-a": 900},
		emails:    map[string]string{"group-a": "owner@example.com"},
		alertSent: make(map[string]time.Time),
	}
	mailer := &mockMailer{sendErr: errors.New("smtp down")}

	mgr := NewManager(store, mailer, Config{
		ThresholdPercent: 95,
		MaxBytes:         1000,
		AlertCooldown:    3600,
	})

	mgr.CheckAndAlert(context.Background(), "group-a", 960)
	time.Sleep(50 * time.Millisecond)
}

func TestCheckAndAlert_DefaultThreshold(t *testing.T) {
	store := &mockAlertStore{
		usage:     map[string]int64{"group-a": 900},
		emails:    map[string]string{"group-a": "owner@example.com"},
		alertSent: make(map[string]time.Time),
	}
	mailer := &mockMailer{waitChan: make(chan struct{})}

	mgr := NewManager(store, mailer, Config{
		MaxBytes: 1000,
	})

	mgr.CheckAndAlert(context.Background(), "group-a", 960)
	select {
	case <-mailer.waitChan:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("timeout waiting for email with default threshold")
	}

	if mailer.count() != 1 {
		t.Errorf("expected 1 email with default threshold, got %d", mailer.count())
	}
}

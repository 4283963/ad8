package quota

import (
	"context"
	"errors"
	"sync"
	"testing"
)

type mockStore struct {
	mu          sync.Mutex
	usage       map[string]int64
	getErr      error
	incrErr     error
	decrErr     error
	atomicErr   error
}

func (m *mockStore) GetUsage(_ context.Context, groupID string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.getErr != nil {
		return 0, m.getErr
	}
	return m.usage[groupID], nil
}

func (m *mockStore) IncrUsage(_ context.Context, groupID string, size int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.incrErr != nil {
		return m.incrErr
	}
	m.usage[groupID] += size
	return nil
}

func (m *mockStore) DecrUsage(_ context.Context, groupID string, size int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.decrErr != nil {
		return m.decrErr
	}
	m.usage[groupID] -= size
	return nil
}

func (m *mockStore) CheckAndReserveAtomic(_ context.Context, groupID string, fileSize int64, maxBytes int64) (bool, int64, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.atomicErr != nil {
		return false, 0, 0, m.atomicErr
	}
	current := m.usage[groupID]
	after := current + fileSize
	if after > maxBytes {
		return false, current, after, nil
	}
	m.usage[groupID] = after
	return true, current, after, nil
}

func TestCheck_WithinQuota(t *testing.T) {
	store := &mockStore{usage: map[string]int64{"group-a": 100}}
	checker := NewChecker(store, 1000)

	result, err := checker.Check(context.Background(), "group-a", 200)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !result.Allowed {
		t.Error("expected Allowed=true, got false")
	}
	if result.CurrentUse != 100 {
		t.Errorf("expected CurrentUse=100, got %d", result.CurrentUse)
	}
	if result.AfterUse != 300 {
		t.Errorf("expected AfterUse=300, got %d", result.AfterUse)
	}
}

func TestCheck_ExceedsQuota_FuseBlown(t *testing.T) {
	store := &mockStore{usage: map[string]int64{"group-a": 900}}
	checker := NewChecker(store, 1000)

	result, err := checker.Check(context.Background(), "group-a", 200)
	if !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("expected ErrQuotaExceeded, got %v", err)
	}
	if result.Allowed {
		t.Error("expected Allowed=false, got true")
	}
	if result.CurrentUse != 900 {
		t.Errorf("expected CurrentUse=900, got %d", result.CurrentUse)
	}
	if result.AfterUse != 1100 {
		t.Errorf("expected AfterUse=1100, got %d", result.AfterUse)
	}
}

func TestCheck_ExactlyAtQuota(t *testing.T) {
	store := &mockStore{usage: map[string]int64{"group-a": 800}}
	checker := NewChecker(store, 1000)

	result, err := checker.Check(context.Background(), "group-a", 200)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !result.Allowed {
		t.Error("expected Allowed=true (exactly at quota), got false")
	}
	if result.AfterUse != 1000 {
		t.Errorf("expected AfterUse=1000, got %d", result.AfterUse)
	}
}

func TestCheck_NewGroup_NoPriorUsage(t *testing.T) {
	store := &mockStore{usage: map[string]int64{}}
	checker := NewChecker(store, 1000)

	result, err := checker.Check(context.Background(), "group-b", 500)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !result.Allowed {
		t.Error("expected Allowed=true, got false")
	}
	if result.CurrentUse != 0 {
		t.Errorf("expected CurrentUse=0, got %d", result.CurrentUse)
	}
	if result.AfterUse != 500 {
		t.Errorf("expected AfterUse=500, got %d", result.AfterUse)
	}
}

func TestCheck_NewGroup_ExceedsQuota(t *testing.T) {
	store := &mockStore{usage: map[string]int64{}}
	checker := NewChecker(store, 1000)

	result, err := checker.Check(context.Background(), "group-c", 2000)
	if !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("expected ErrQuotaExceeded, got %v", err)
	}
	if result.Allowed {
		t.Error("expected Allowed=false, got true")
	}
	if result.AfterUse != 2000 {
		t.Errorf("expected AfterUse=2000, got %d", result.AfterUse)
	}
}

func TestCheck_NegativeFileSize(t *testing.T) {
	store := &mockStore{usage: map[string]int64{}}
	checker := NewChecker(store, 1000)

	_, err := checker.Check(context.Background(), "group-a", -1)
	if err == nil {
		t.Fatal("expected error for negative file size")
	}
}

func TestCheck_GetUsageError(t *testing.T) {
	store := &mockStore{getErr: errors.New("redis connection lost")}
	checker := NewChecker(store, 1000)

	_, err := checker.Check(context.Background(), "group-a", 100)
	if err == nil {
		t.Fatal("expected error from GetUsage failure")
	}
}

func TestCheckAndReserve_Success(t *testing.T) {
	store := &mockStore{usage: map[string]int64{"group-a": 100}}
	checker := NewChecker(store, 1000)

	result, err := checker.CheckAndReserve(context.Background(), "group-a", 200)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !result.Allowed {
		t.Error("expected Allowed=true, got false")
	}
	if store.usage["group-a"] != 300 {
		t.Errorf("expected reserved usage=300, got %d", store.usage["group-a"])
	}
}

func TestCheckAndReserve_FuseBlown(t *testing.T) {
	store := &mockStore{usage: map[string]int64{"group-a": 900}}
	checker := NewChecker(store, 1000)

	_, err := checker.CheckAndReserve(context.Background(), "group-a", 200)
	if !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("expected ErrQuotaExceeded, got %v", err)
	}
	if store.usage["group-a"] != 900 {
		t.Errorf("expected usage unchanged at 900, got %d", store.usage["group-a"])
	}
}

func TestCheckAndReserve_AtomicError(t *testing.T) {
	store := &mockStore{
		usage:     map[string]int64{"group-a": 100},
		atomicErr: errors.New("redis script failed"),
	}
	checker := NewChecker(store, 1000)

	_, err := checker.CheckAndReserve(context.Background(), "group-a", 200)
	if err == nil {
		t.Fatal("expected error from atomic operation failure")
	}
}

func TestCheckAndReserve_NegativeFileSize(t *testing.T) {
	store := &mockStore{usage: map[string]int64{}}
	checker := NewChecker(store, 1000)

	_, err := checker.CheckAndReserve(context.Background(), "group-a", -1)
	if err == nil {
		t.Fatal("expected error for negative file size")
	}
}

func TestRollback_Success(t *testing.T) {
	store := &mockStore{usage: map[string]int64{"group-a": 300}}
	checker := NewChecker(store, 1000)

	err := checker.Rollback(context.Background(), "group-a", 200)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if store.usage["group-a"] != 100 {
		t.Errorf("expected usage=100 after rollback, got %d", store.usage["group-a"])
	}
}

func TestRollback_DecrError(t *testing.T) {
	store := &mockStore{
		usage:   map[string]int64{"group-a": 300},
		decrErr: errors.New("redis write failed"),
	}
	checker := NewChecker(store, 1000)

	err := checker.Rollback(context.Background(), "group-a", 200)
	if err == nil {
		t.Fatal("expected error from DecrUsage failure")
	}
}

func TestRollback_NegativeFileSize(t *testing.T) {
	store := &mockStore{usage: map[string]int64{"group-a": 300}}
	checker := NewChecker(store, 1000)

	err := checker.Rollback(context.Background(), "group-a", -1)
	if err == nil {
		t.Fatal("expected error for negative file size")
	}
}

func TestConcurrentReserve_NoOverCommit(t *testing.T) {
	store := &mockStore{usage: map[string]int64{"group-a": 800}}
	checker := NewChecker(store, 1000)

	const goroutines = 10
	var wg sync.WaitGroup
	var allowedCount int
	var mu sync.Mutex

	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := checker.CheckAndReserve(context.Background(), "group-a", 100)
			if err == nil && result.Allowed {
				mu.Lock()
				allowedCount++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	if allowedCount > 2 {
		t.Errorf("expected at most 2 concurrent reserves to succeed (800→900→1000), but %d succeeded", allowedCount)
	}

	store.mu.Lock()
	finalUsage := store.usage["group-a"]
	store.mu.Unlock()
	if finalUsage > 1000 {
		t.Errorf("quota exceeded: final usage=%d > max=%d", finalUsage, 1000)
	}
}

func TestConcurrentReserve_ExactFit(t *testing.T) {
	store := &mockStore{usage: map[string]int64{"group-a": 0}}
	checker := NewChecker(store, 1000)

	const goroutines = 5
	var wg sync.WaitGroup

	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			checker.CheckAndReserve(context.Background(), "group-a", 200)
		}()
	}
	wg.Wait()

	store.mu.Lock()
	finalUsage := store.usage["group-a"]
	store.mu.Unlock()

	if finalUsage > 1000 {
		t.Errorf("quota exceeded: final usage=%d > max=%d", finalUsage, 1000)
	}
	if finalUsage != 1000 {
		t.Logf("note: final usage=%d (may be less if some lost race)", finalUsage)
	}
}

func TestRollbackAfterReserve(t *testing.T) {
	store := &mockStore{usage: map[string]int64{"group-a": 0}}
	checker := NewChecker(store, 1000)

	result, err := checker.CheckAndReserve(context.Background(), "group-a", 500)
	if err != nil {
		t.Fatalf("reserve failed: %v", err)
	}
	if result.AfterUse != 500 {
		t.Errorf("expected AfterUse=500, got %d", result.AfterUse)
	}

	err = checker.Rollback(context.Background(), "group-a", 500)
	if err != nil {
		t.Fatalf("rollback failed: %v", err)
	}

	store.mu.Lock()
	finalUsage := store.usage["group-a"]
	store.mu.Unlock()
	if finalUsage != 0 {
		t.Errorf("expected usage=0 after rollback, got %d", finalUsage)
	}
}

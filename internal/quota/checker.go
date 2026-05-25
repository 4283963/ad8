package quota

import (
	"context"
	"errors"
	"fmt"
)

type Store interface {
	GetUsage(ctx context.Context, groupID string) (int64, error)
	IncrUsage(ctx context.Context, groupID string, size int64) error
	DecrUsage(ctx context.Context, groupID string, size int64) error
	CheckAndReserveAtomic(ctx context.Context, groupID string, fileSize int64, maxBytes int64) (allowed bool, currentUse int64, afterUse int64, err error)
}

type AlertHook func(ctx context.Context, groupID string, afterUse int64)

type Checker struct {
	store    Store
	maxBytes int64
	alertHook AlertHook
}

type Result struct {
	Allowed    bool
	CurrentUse int64
	MaxBytes   int64
	FileSize   int64
	AfterUse   int64
}

var ErrQuotaExceeded = errors.New("quota exceeded")

func NewChecker(store Store, maxBytes int64) *Checker {
	return &Checker{
		store:    store,
		maxBytes: maxBytes,
	}
}

func (c *Checker) SetAlertHook(hook AlertHook) {
	c.alertHook = hook
}

func (c *Checker) Check(ctx context.Context, groupID string, fileSize int64) (Result, error) {
	if fileSize < 0 {
		return Result{}, fmt.Errorf("file size cannot be negative")
	}

	currentUsage, err := c.store.GetUsage(ctx, groupID)
	if err != nil {
		return Result{}, fmt.Errorf("failed to get current usage: %w", err)
	}

	afterUse := currentUsage + fileSize

	if afterUse > c.maxBytes {
		return Result{
			Allowed:    false,
			CurrentUse: currentUsage,
			MaxBytes:   c.maxBytes,
			FileSize:   fileSize,
			AfterUse:   afterUse,
		}, ErrQuotaExceeded
	}

	return Result{
		Allowed:    true,
		CurrentUse: currentUsage,
		MaxBytes:   c.maxBytes,
		FileSize:   fileSize,
		AfterUse:   afterUse,
	}, nil
}

func (c *Checker) CheckAndReserve(ctx context.Context, groupID string, fileSize int64) (Result, error) {
	if fileSize < 0 {
		return Result{}, fmt.Errorf("file size cannot be negative")
	}

	allowed, currentUse, afterUse, err := c.store.CheckAndReserveAtomic(ctx, groupID, fileSize, c.maxBytes)
	if err != nil {
		return Result{}, fmt.Errorf("failed to check and reserve quota: %w", err)
	}

	result := Result{
		Allowed:    allowed,
		CurrentUse: currentUse,
		MaxBytes:   c.maxBytes,
		FileSize:   fileSize,
		AfterUse:   afterUse,
	}

	if !allowed {
		return result, ErrQuotaExceeded
	}

	if c.alertHook != nil {
		c.alertHook(ctx, groupID, result.AfterUse)
	}

	return result, nil
}

func (c *Checker) Rollback(ctx context.Context, groupID string, fileSize int64) error {
	if fileSize < 0 {
		return fmt.Errorf("file size cannot be negative")
	}
	if err := c.store.DecrUsage(ctx, groupID, fileSize); err != nil {
		return fmt.Errorf("failed to rollback quota: %w", err)
	}
	return nil
}

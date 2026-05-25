package redisclient

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

type Client struct {
	rdb *redis.Client
}

type Config struct {
	Addr     string
	Password string
	DB       int
}

func New(cfg Config) *Client {
	rdb := redis.NewClient(&redis.Options{
		Addr:     cfg.Addr,
		Password: cfg.Password,
		DB:       cfg.DB,
	})
	return &Client{rdb: rdb}
}

func (c *Client) Close() error {
	return c.rdb.Close()
}

func (c *Client) Ping(ctx context.Context) error {
	return c.rdb.Ping(ctx).Err()
}

func usageKey(groupID string) string {
	return fmt.Sprintf("quota:usage:%s", groupID)
}

func (c *Client) GetUsage(ctx context.Context, groupID string) (int64, error) {
	val, err := c.rdb.Get(ctx, usageKey(groupID)).Int64()
	if err == redis.Nil {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("redis get usage failed: %w", err)
	}
	return val, nil
}

func (c *Client) IncrUsage(ctx context.Context, groupID string, size int64) error {
	key := usageKey(groupID)
	_, err := c.rdb.IncrBy(ctx, key, size).Result()
	if err != nil {
		return fmt.Errorf("redis incr usage failed: %w", err)
	}
	return nil
}

func (c *Client) DecrUsage(ctx context.Context, groupID string, size int64) error {
	key := usageKey(groupID)
	_, err := c.rdb.DecrBy(ctx, key, size).Result()
	if err != nil {
		return fmt.Errorf("redis decr usage failed: %w", err)
	}
	return nil
}

func (c *Client) SetUsage(ctx context.Context, groupID string, size int64, ttl time.Duration) error {
	key := usageKey(groupID)
	if ttl > 0 {
		return c.rdb.Set(ctx, key, size, ttl).Err()
	}
	return c.rdb.Set(ctx, key, size, 0).Err()
}

var checkAndReserveScript = redis.NewScript(`
local key = KEYS[1]
local file_size = tonumber(ARGV[1])
local max_bytes = tonumber(ARGV[2])

local current = redis.call('GET', key)
if current == false then
	current = 0
else
	current = tonumber(current)
end

local after = current + file_size

if after > max_bytes then
	return {0, current, after}
end

redis.call('INCRBY', key, file_size)
return {1, current, after}
`)

func (c *Client) CheckAndReserveAtomic(ctx context.Context, groupID string, fileSize int64, maxBytes int64) (allowed bool, currentUse int64, afterUse int64, err error) {
	key := usageKey(groupID)
	res, err := checkAndReserveScript.Run(ctx, c.rdb, []string{key}, fileSize, maxBytes).Slice()
	if err != nil {
		return false, 0, 0, fmt.Errorf("atomic check-and-reserve failed: %w", err)
	}

	allowedVal, _ := res[0].(int64)
	currentUse, _ = res[1].(int64)
	afterUse, _ = res[2].(int64)

	return allowedVal == 1, currentUse, afterUse, nil
}

func emailKey(groupID string) string {
	return fmt.Sprintf("quota:email:%s", groupID)
}

func (c *Client) GetEmail(ctx context.Context, groupID string) (string, error) {
	val, err := c.rdb.Get(ctx, emailKey(groupID)).Result()
	if err == redis.Nil {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("redis get email failed: %w", err)
	}
	return val, nil
}

func (c *Client) SetEmail(ctx context.Context, groupID, email string) error {
	return c.rdb.Set(ctx, emailKey(groupID), email, 0).Err()
}

func alertKey(groupID string) string {
	return fmt.Sprintf("quota:alert:%s", groupID)
}

func (c *Client) TrySetAlertSent(ctx context.Context, groupID string, ttlSeconds int) (bool, error) {
	key := alertKey(groupID)
	ok, err := c.rdb.SetNX(ctx, key, "1", time.Duration(ttlSeconds)*time.Second).Result()
	if err != nil {
		return false, fmt.Errorf("redis setnx alert failed: %w", err)
	}
	return ok, nil
}

func (c *Client) ClearAlertSent(ctx context.Context, groupID string) error {
	return c.rdb.Del(ctx, alertKey(groupID)).Err()
}

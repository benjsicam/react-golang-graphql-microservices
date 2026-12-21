// Package entitycache is a read-through cache of records by id in Redis, shared by every replica of a service.
//
// Reads fail open: when Redis is down or slow, they read the database. Writes that change or delete cached records
// fail closed: they first mark the records in Redis (WriteGuard) and do not happen when they cannot, so that a record
// is never cached older than its last write, whichever replica wrote it. While a record is marked, reads go to the
// database and do not cache it.
package entitycache

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/benjsicam/react-golang-graphql-microservices/internal/logging"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/rpcerr"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/telemetry"
)

// DefaultTTL is how long a record stays cached, unless CACHE_TTL_SECONDS says otherwise.
const DefaultTTL = 300 * time.Second

// WriteGuard is how long, after a write starts and again once it ends, the written records are not cached again:
// longer than a write or a read of the database can take, so that a read that started before the write cannot cache
// what it read once the write is done, even if the renewal after the write fails.
const WriteGuard = 60 * time.Second

// Marks a record that is being written. Never a cached record, which is a JSON object.
const writeGuard = ""

// Part of every key: a change to what is cached changes it, so that replicas of two versions never read each other's
// records during a rollout.
const keyVersion = "v1"

// Record is a record as it is cached: a JSON object with an "id".
type Record = map[string]any

// Loader reads the records of these ids from the database. Records that do not exist are left out.
type Loader func(ctx context.Context, ids []string) ([]Record, error)

// Cache is the cache of a service's records.
type Cache struct {
	redis       redis.UniversalClient
	prefix      string
	ttl         time.Duration
	logger      *slog.Logger
	unavailable atomic.Bool
}

// Options configure the Redis connection of a cache.
type Options struct {
	Addr     string
	Password string
	// The service's name, which prefixes every key
	Service string
	TTL     time.Duration
}

// New is a cache in the Redis at options.Addr. The service starts and serves without Redis: reads then go to the
// database, and only the writes that must invalidate a cached record wait for it.
func New(options Options, logger *slog.Logger) *Cache {
	client := redis.NewClient(&redis.Options{
		Addr:     options.Addr,
		Password: options.Password,
		// A cache that is slow to answer is skipped, not waited for
		DialTimeout:  500 * time.Millisecond,
		ReadTimeout:  500 * time.Millisecond,
		WriteTimeout: 500 * time.Millisecond,
		MaxRetries:   1,
	})

	if err := telemetry.InstrumentRedis(client); err != nil {
		logger.Warn("Redis commands not traced", logging.Err(err))
	}

	return NewWithClient(client, options.Service, options.TTL, logger)
}

// NewWithClient is a cache on a Redis client.
func NewWithClient(client redis.UniversalClient, service string, ttl time.Duration, logger *slog.Logger) *Cache {
	if ttl <= 0 {
		ttl = DefaultTTL
	}

	return &Cache{redis: client, prefix: service + ":", ttl: ttl, logger: logger}
}

// Close closes the connection to Redis.
func (c *Cache) Close() error {
	return c.redis.Close()
}

// Read is the cached record of the entity with this id, or else the one load reads, which is then cached unless it
// is missing or being written. Nil when there is none.
func (c *Cache) Read(ctx context.Context, entity, id string, load func(ctx context.Context) (Record, error)) (Record, error) {
	records, err := c.ReadMany(ctx, entity, []string{id}, func(ctx context.Context, _ []string) ([]Record, error) {
		record, err := load(ctx)
		if err != nil || record == nil {
			return nil, err
		}

		return []Record{record}, nil
	})
	if err != nil || len(records) == 0 {
		return nil, err
	}

	return records[0], nil
}

// ReadMany is the records of these ids: those the cache holds, and the others from one call to load, which are then
// cached unless they are being written. Records that do not exist are left out. In no particular order.
func (c *Cache) ReadMany(ctx context.Context, entity string, ids []string, load Loader) ([]Record, error) {
	if len(ids) == 0 {
		return nil, nil
	}

	keys := make([]string, len(ids))
	for i, id := range ids {
		keys[i] = c.key(entity, id)
	}

	values, err := c.redis.MGet(ctx, keys...).Result()
	if err != nil {
		c.down(err, "Cache unavailable: reading from the database")

		return load(ctx, ids)
	}

	c.up()

	records := make([]Record, 0, len(ids))
	missing := make([]string, 0, len(ids))
	// Only after a miss: not while a record is being written
	fillable := make(map[string]bool, len(ids))

	for i, id := range ids {
		var value any
		if i < len(values) {
			value = values[i]
		}

		text, ok := value.(string)

		switch {
		case !ok:
			missing = append(missing, id)
			fillable[id] = true
		case text == writeGuard:
			missing = append(missing, id)
		default:
			var record Record
			if json.Unmarshal([]byte(text), &record) == nil {
				records = append(records, record)
			} else {
				missing = append(missing, id)
			}
		}
	}

	if len(missing) == 0 {
		return records, nil
	}

	loaded, err := load(ctx, missing)
	if err != nil {
		return nil, err
	}

	fill := make([]Record, 0, len(loaded))
	for _, record := range loaded {
		if id, _ := record["id"].(string); fillable[id] {
			fill = append(fill, record)
		}
	}

	c.set(ctx, entity, fill)

	return append(records, loaded...), nil
}

// Write runs a write that changes or deletes the records of these ids, and uncaches them. The write does not run if
// they cannot be uncached: UNAVAILABLE.
func Write[T any](ctx context.Context, c *Cache, entity string, ids []string, write func(ctx context.Context) (T, error)) (T, error) {
	if len(ids) == 0 {
		return write(ctx)
	}

	if err := c.guard(ctx, entity, ids); err != nil {
		var zero T

		return zero, rpcerr.Unavailable(err)
	}

	result, err := write(ctx)

	// Again, in case the write took long: a read that started during the write must not cache what it read. Not
	// cancelled with the call, which may have been.
	if guardErr := c.guard(context.WithoutCancel(ctx), entity, ids); guardErr != nil {
		c.logger.WarnContext(ctx, "Cache write guard not renewed", "entity", entity, logging.Err(guardErr))
	}

	return result, err
}

func (c *Cache) key(entity, id string) string {
	return c.prefix + entity + ":" + keyVersion + ":" + id
}

func (c *Cache) set(ctx context.Context, entity string, records []Record) {
	if len(records) == 0 {
		return
	}

	_, err := c.redis.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		for _, record := range records {
			id, _ := record["id"].(string)

			data, err := json.Marshal(record)
			if err != nil {
				return err
			}

			// NX: a write that started since the miss has marked the key, and wins
			pipe.SetArgs(ctx, c.key(entity, id), data, redis.SetArgs{Mode: "NX", TTL: c.ttl})
		}

		return nil
	})
	if err != nil && !errors.Is(err, redis.Nil) {
		c.logger.WarnContext(ctx, "Cache fill failed", logging.Err(err))
	}
}

func (c *Cache) guard(ctx context.Context, entity string, ids []string) error {
	_, err := c.redis.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		for _, id := range ids {
			pipe.Set(ctx, c.key(entity, id), writeGuard, WriteGuard)
		}

		return nil
	})
	if err != nil {
		c.down(err, "Cache unavailable: writes that change cached records are refused")

		return errors.New(rpcerr.CacheUnavailable) //nolint:staticcheck // the sentence clients see
	}

	c.up()

	return nil
}

// One line when the cache goes away and one when it is back, rather than one for each failed call.
func (c *Cache) down(err error, message string) {
	if c.unavailable.CompareAndSwap(false, true) {
		c.logger.Warn(message, logging.Err(err))
	}
}

func (c *Cache) up() {
	if c.unavailable.CompareAndSwap(true, false) {
		c.logger.Info("Cache available again")
	}
}

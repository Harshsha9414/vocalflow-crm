package voice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// CASScript writes the state only when the stored version matches. Version
// lives inside the JSON document, so the comparison and the write have to happen
// atomically inside Redis; a GET-then-SET from Go would race between two
// sockets of the same session.
//
// KEYS[1] state key
// ARGV[1] expected version ("0" means "the key must not exist")
// ARGV[2] new document
// ARGV[3] TTL in seconds
var CASScript = redis.NewScript(`
local cur = redis.call('GET', KEYS[1])
local expected = tonumber(ARGV[1])
if not cur then
  if expected ~= 0 then return 0 end
else
  local ok, decoded = pcall(cjson.decode, cur)
  if not ok or not decoded['version'] then return -1 end
  if tonumber(decoded['version']) ~= expected then return 0 end
end
redis.call('SET', KEYS[1], ARGV[2], 'EX', ARGV[3])
return 1
`)

// RedisStore is the production Store. A session survives a WebSocket reconnect
// and is visible to every API replica.
type RedisStore struct {
	rdb *redis.Client
	ttl time.Duration
	key func(sessionID string) string
}

func NewRedisStore(rdb *redis.Client, ttl time.Duration) *RedisStore {
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	return &RedisStore{
		rdb: rdb,
		ttl: ttl,
		key: func(sessionID string) string { return "voice:turns:" + sessionID },
	}
}

func (r *RedisStore) Load(ctx context.Context, sessionID string) (State, error) {
	raw, err := r.rdb.Get(ctx, r.key(sessionID)).Bytes()
	if errors.Is(err, redis.Nil) {
		return State{}, ErrNoSession
	}
	if err != nil {
		return State{}, fmt.Errorf("voice: redis load: %w", err)
	}
	var st State
	if err := json.Unmarshal(raw, &st); err != nil {
		return State{}, fmt.Errorf("voice: decode session state: %w", err)
	}
	return st, nil
}

func (r *RedisStore) SaveCAS(ctx context.Context, sessionID string, st State, expectVersion int64) error {
	raw, err := json.Marshal(st)
	if err != nil {
		return fmt.Errorf("voice: encode session state: %w", err)
	}
	res, err := CASScript.Run(ctx, r.rdb,
		[]string{r.key(sessionID)},
		expectVersion, raw, int(r.ttl.Seconds()),
	).Int()
	if err != nil {
		return fmt.Errorf("voice: redis cas: %w", err)
	}
	switch res {
	case 1:
		return nil
	case 0:
		return ErrVersionConflict
	default:
		return fmt.Errorf("voice: session state is corrupt; refusing to overwrite")
	}
}

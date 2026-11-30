package store

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// ConnectMongo dials and waits for a primary. The retry loop matters because a
// replica set needs an election after rs.initiate(), and we would rather wait
// than crash-loop the container.
func ConnectMongo(ctx context.Context, uri string) (*mongo.Client, error) {
	opts := options.Client().ApplyURI(uri).SetServerSelectionTimeout(3 * time.Second)

	client, err := mongo.Connect(ctx, opts)
	if err != nil {
		return nil, fmt.Errorf("store: connect mongo: %w", err)
	}

	var lastErr error
	for attempt := 1; attempt <= 30; attempt++ {
		pingCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		err := client.Ping(pingCtx, nil)
		cancel()
		if err == nil {
			slog.Info("mongo connected", "attempt", attempt)
			return client, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			break
		}
		time.Sleep(time.Second)
	}

	_ = client.Disconnect(context.Background())
	return nil, fmt.Errorf("store: mongo never became ready: %w", lastErr)
}

func ConnectRedis(ctx context.Context, rawURL string) (*redis.Client, error) {
	opt, err := redis.ParseURL(rawURL)
	if err != nil {
		return nil, fmt.Errorf("store: parse redis url: %w", err)
	}
	rdb := redis.NewClient(opt)

	var lastErr error
	for attempt := 1; attempt <= 20; attempt++ {
		pingCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		err := rdb.Ping(pingCtx).Err()
		cancel()
		if err == nil {
			slog.Info("redis connected", "attempt", attempt)
			return rdb, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}

	_ = rdb.Close()
	return nil, fmt.Errorf("store: redis never became ready: %w", lastErr)
}

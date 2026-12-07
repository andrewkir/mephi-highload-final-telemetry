package main

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/redis/go-redis/v9"
)

const stream = "telemetry:events"
const snapshot = "telemetry:analysis"

var empty = errors.New("no samples")

type store struct{ db *redis.Client }

var publish = redis.NewScript(`
local head=redis.call('XREVRANGE',KEYS[1],'+','-','COUNT',1)
if #head>0 and head[1][1]==ARGV[1] then
 redis.call('HSET',KEYS[2],'id',ARGV[1],'json',ARGV[2])
 redis.call('EXPIRE',KEYS[2],600)
end
return 1`)

func (s store) append(ctx context.Context, sample Sample) (Analysis, error) {
	encoded, err := json.Marshal(sample)
	if err != nil {
		return Analysis{}, err
	}
	var history *redis.XMessageSliceCmd
	_, err = s.db.TxPipelined(ctx, func(p redis.Pipeliner) error {
		p.XAdd(ctx, &redis.XAddArgs{Stream: stream, MaxLen: window + 1, Values: map[string]any{"json": string(encoded)}})
		history = p.XRevRangeN(ctx, stream, "+", "-", window+1)
		return nil
	})
	if err != nil {
		return Analysis{}, err
	}
	entries := history.Val()
	a, err := decodeWindow(entries)
	if err != nil {
		return a, err
	}
	blob, err := json.Marshal(a)
	if err != nil {
		return a, err
	}
	err = publish.Run(ctx, s.db, []string{stream, snapshot}, entries[0].ID, blob).Err()
	return a, err
}
func decodeWindow(entries []redis.XMessage) (Analysis, error) {
	if len(entries) == 0 {
		return Analysis{}, empty
	}
	rows := make([]Sample, len(entries))
	for i, e := range entries {
		value, ok := e.Values["json"].(string)
		if !ok {
			return Analysis{}, errors.New("invalid Redis stream entry")
		}
		if err := json.Unmarshal([]byte(value), &rows[i]); err != nil {
			return Analysis{}, err
		}
	}
	return analyze(rows), nil
}

var lookup = redis.NewScript(`
local head=redis.call('XREVRANGE',KEYS[1],'+','-','COUNT',1)
if #head>0 and redis.call('HGET',KEYS[2],'id')==head[1][1] then
 return redis.call('HGET',KEYS[2],'json')
end
return false`)

func (s store) latest(ctx context.Context, cached bool) (Analysis, error) {
	if cached {
		blob, err := lookup.Run(ctx, s.db, []string{stream, snapshot}).Text()
		if err == nil {
			var a Analysis
			err = json.Unmarshal([]byte(blob), &a)
			return a, err
		}
		if !errors.Is(err, redis.Nil) {
			return Analysis{}, err
		}
	}
	entries, err := s.db.XRevRangeN(ctx, stream, "+", "-", int64(window+1)).Result()
	if err != nil {
		return Analysis{}, err
	}
	return decodeWindow(entries)
}

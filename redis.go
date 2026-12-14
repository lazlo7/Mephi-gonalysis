package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"strings"

	"github.com/redis/go-redis/v9"
)

const (
	samplesKey = "gonalysis:samples"
	versionKey = "gonalysis:version"
	cacheKey   = "gonalysis:analysis"
)

type analyzer struct {
	db    *redis.Client
	cache bool
	jobs  chan job
}

// A newer sample may arrive while Go computes the forecast.
var cacheIfCurrent = redis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
    return redis.call("SET", KEYS[2], ARGV[2], "EX", 60)
end
return 0
`)

// A nil sample reads the latest analysis without advancing the window.
func (a *analyzer) process(ctx context.Context, sample *metricRequest) (analysis, error) {
	var result analysis
	if sample == nil && a.cache {
		data, err := a.db.Get(ctx, cacheKey).Bytes()
		if err == nil {
			cacheHits.Inc()
			err = json.Unmarshal(data, &result)
			return result, err
		}
		if err != redis.Nil {
			return result, err
		}
		cacheMisses.Inc()
	}

	samples, version, err := a.snapshot(ctx, sample)
	if err != nil || len(samples) == 0 {
		return result, err
	}
	reply := make(chan analysis)
	a.jobs <- job{samples: samples, result: reply}
	result = <-reply

	if a.cache {
		data, err := json.Marshal(result)
		if err != nil {
			return result, err
		}
		keys := []string{versionKey, cacheKey}
		if err := cacheIfCurrent.Run(ctx, a.db, keys, version, data).Err(); err != nil {
			log.Printf("Caching analysis: %v", err)
		}
	}
	return result, nil
}

// Append, invalidate and read the snapshot in one Redis transaction.
func (a *analyzer) snapshot(ctx context.Context, sample *metricRequest) ([]metricRequest, string, error) {
	tx := a.db.TxPipeline()
	if sample != nil {
		data, err := json.Marshal(sample)
		if err != nil {
			return nil, "", err
		}
		tx.RPush(ctx, samplesKey, data)
		tx.LTrim(ctx, samplesKey, -windowSize-1, -1)
		tx.Incr(ctx, versionKey)
		tx.Del(ctx, cacheKey)
	}
	rows := tx.LRange(ctx, samplesKey, -windowSize-1, -1)
	version := tx.Get(ctx, versionKey)
	if _, err := tx.Exec(ctx); err != nil {
		if err == redis.Nil && len(rows.Val()) == 0 {
			return nil, "", nil
		}
		return nil, "", err
	}

	// Decode the whole window once, keeping the existing Redis row format.
	data := "[" + strings.Join(rows.Val(), ",") + "]"
	samples := make([]metricRequest, 0, len(rows.Val()))
	if err := json.Unmarshal([]byte(data), &samples); err != nil || len(samples) != len(rows.Val()) {
		return nil, "", errors.New("invalid window in Redis")
	}
	for _, m := range samples {
		if m.CPU == nil || m.RPS == nil {
			return nil, "", errors.New("invalid sample in Redis")
		}
	}
	return samples, version.Val(), nil
}

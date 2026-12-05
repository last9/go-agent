package redis_test

import (
	goredis "github.com/redis/go-redis/v9"

	last9redis "github.com/last9/go-agent/integrations/redis"
)

// The helpers predate instrumentation options; callers may hold them as
// function values, so their types must not change.
var (
	_ func(*goredis.Options) (*goredis.Client, error)               = last9redis.NewClient
	_ func(*goredis.ClusterOptions) (*goredis.ClusterClient, error) = last9redis.NewClusterClient
	_ func(*goredis.Client) error                                   = last9redis.Instrument
	_ func(*goredis.ClusterClient) error                            = last9redis.InstrumentCluster
)

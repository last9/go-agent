// Package redis provides instrumented Redis client helpers for Last9
package redis

import (
	"context"
	"fmt"
	"log"

	"github.com/redis/go-redis/extra/redisotel/v9"
	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/otel"
)

// Option customises the Redis instrumentation.
type Option func(*config)

type config struct {
	maintenanceSpans bool
}

// WithMaintenanceSpans controls spans for connection-maintenance commands
// (ping, hello, auth, select, client setname, cluster slots, cluster shards)
// and connection dials. They are off by default: they run in the background
// without a parent span and would each become a separate root trace.
func WithMaintenanceSpans(enabled bool) Option {
	return func(c *config) { c.maintenanceSpans = enabled }
}

// tracingSetup returns the redisotel options for opts and, unless maintenance
// spans are enabled, the hook that must be added before the redisotel hook
// so it can mark maintenance commands first.
func tracingSetup(opts []Option) ([]redisotel.TracingOption, redis.Hook) {
	var c config
	for _, opt := range opts {
		opt(&c)
	}
	if c.maintenanceSpans {
		return nil, nil
	}
	provider := suppressingTracerProvider{TracerProvider: otel.GetTracerProvider()}
	return []redisotel.TracingOption{redisotel.WithTracerProvider(provider)}, maintenanceHook{}
}

// NewClient creates a new Redis client with Last9 instrumentation.
// Returns both the client and any instrumentation error.
// The client is always returned and usable even if instrumentation fails.
//
// Example usage:
//
//	rdb, err := redis.NewClient(&redis.Options{
//	    Addr:     "localhost:6379",
//	    Password: "", // no password
//	    DB:       0,  // default DB
//	})
//	if err != nil {
//	    log.Printf("Warning: Redis instrumentation failed: %v", err)
//	    // Client is still usable, just without instrumentation
//	}
//	defer rdb.Close()
//
//	// Use normally - commands are traced if instrumentation succeeded
//	err = rdb.Set(ctx, "key", "value", 0).Err()
func NewClient(opts *redis.Options) (*redis.Client, error) {
	return NewClientWithOptions(opts)
}

// NewClientWithOptions is NewClient with instrumentation options, such as
// WithMaintenanceSpans.
func NewClientWithOptions(opts *redis.Options, instrumentationOpts ...Option) (*redis.Client, error) {
	client := redis.NewClient(opts)
	err := setupInstrumentation(client, instrumentationOpts)
	if err != nil {
		log.Printf("[Last9 Agent] Warning: Failed to instrument Redis client: %v (client still usable)", err)
	}
	return client, err
}

// NewClusterClient creates a new Redis cluster client with Last9 instrumentation.
// Returns both the client and any instrumentation error.
// The client is always returned and usable even if instrumentation fails.
//
// Example:
//
//	rdb, err := redis.NewClusterClient(&redis.ClusterOptions{
//	    Addrs: []string{":7000", ":7001", ":7002"},
//	})
//	if err != nil {
//	    log.Printf("Warning: Redis cluster instrumentation failed: %v", err)
//	}
//	defer rdb.Close()
func NewClusterClient(opts *redis.ClusterOptions) (*redis.ClusterClient, error) {
	return NewClusterClientWithOptions(opts)
}

// NewClusterClientWithOptions is NewClusterClient with instrumentation
// options, such as WithMaintenanceSpans.
func NewClusterClientWithOptions(opts *redis.ClusterOptions, instrumentationOpts ...Option) (*redis.ClusterClient, error) {
	client := redis.NewClusterClient(opts)
	err := setupClusterInstrumentation(client, instrumentationOpts)
	if err != nil {
		log.Printf("[Last9 Agent] Warning: Failed to instrument Redis cluster client: %v (client still usable)", err)
	}
	return client, err
}

// Instrument adds Last9 instrumentation to an existing Redis client.
// Use this if you need to instrument a client created elsewhere.
//
// Example:
//
//	rdb := redis.NewClient(opts)
//	redis.Instrument(rdb)
func Instrument(client *redis.Client) error {
	return InstrumentWithOptions(client)
}

// InstrumentWithOptions is Instrument with instrumentation options, such as
// WithMaintenanceSpans.
func InstrumentWithOptions(client *redis.Client, opts ...Option) error {
	return setupInstrumentation(client, opts)
}

// InstrumentCluster adds Last9 instrumentation to an existing Redis cluster client.
func InstrumentCluster(client *redis.ClusterClient) error {
	return InstrumentClusterWithOptions(client)
}

// InstrumentClusterWithOptions is InstrumentCluster with instrumentation
// options, such as WithMaintenanceSpans.
func InstrumentClusterWithOptions(client *redis.ClusterClient, opts ...Option) error {
	return setupClusterInstrumentation(client, opts)
}

// setupInstrumentation configures tracing for a Redis client
func setupInstrumentation(client *redis.Client, opts []Option) error {
	tracingOpts, hook := tracingSetup(opts)
	if hook != nil {
		client.AddHook(hook)
	}
	if err := redisotel.InstrumentTracing(client, tracingOpts...); err != nil {
		return fmt.Errorf("failed to instrument Redis tracing: %w", err)
	}

	// Optional: instrument metrics
	if err := redisotel.InstrumentMetrics(client); err != nil {
		log.Printf("[Last9 Agent] Warning: failed to instrument Redis metrics: %v", err)
	}

	return nil
}

// setupClusterInstrumentation configures tracing for a Redis cluster client
func setupClusterInstrumentation(client *redis.ClusterClient, opts []Option) error {
	tracingOpts, hook := tracingSetup(opts)
	if hook != nil {
		// Registered before redisotel's hooks so it runs first, on the
		// cluster client and on every node client it creates.
		client.AddHook(hook)
		client.OnNewNode(func(node *redis.Client) { node.AddHook(hook) })
	}
	if err := redisotel.InstrumentTracing(client, tracingOpts...); err != nil {
		return fmt.Errorf("failed to instrument Redis cluster tracing: %w", err)
	}

	// Optional: instrument metrics
	if err := redisotel.InstrumentMetrics(client); err != nil {
		log.Printf("[Last9 Agent] Warning: failed to instrument Redis cluster metrics: %v", err)
	}

	return nil
}

// Ping tests the Redis connection
func Ping(ctx context.Context, client *redis.Client) error {
	return client.Ping(ctx).Err()
}

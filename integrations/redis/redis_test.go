package redis_test

import (
	"context"
	"errors"
	"net"
	"testing"

	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	last9redis "github.com/last9/go-agent/integrations/redis"
)

// newClient returns an instrumented client whose dials always fail, so
// commands produce spans without a Redis server.
func newClient(t *testing.T, opts ...last9redis.Option) (*goredis.Client, *tracetest.SpanRecorder) {
	t.Helper()
	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	prev := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	t.Cleanup(func() {
		otel.SetTracerProvider(prev)
		_ = tp.Shutdown(context.Background())
	})

	client, err := last9redis.NewClientWithOptions(&goredis.Options{
		Addr:       "redis.invalid:6379",
		MaxRetries: -1,
		Dialer: func(context.Context, string, string) (net.Conn, error) {
			return nil, errors.New("no redis in unit tests")
		},
	}, opts...)
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return client, recorder
}

func spanNames(recorder *tracetest.SpanRecorder) []string {
	var names []string
	for _, s := range recorder.Ended() {
		names = append(names, s.Name())
	}
	return names
}

func TestNewClient_MaintenanceCommandsProduceNoSpansByDefault(t *testing.T) {
	client, recorder := newClient(t)
	ctx := context.Background()

	_ = client.Ping(ctx).Err()
	_ = client.ClusterSlots(ctx).Err()
	_ = client.ClusterShards(ctx).Err()
	_ = client.Do(ctx, "hello", "3").Err()
	_ = client.Do(ctx, "client", "setname", "worker").Err()
	_, _ = client.Pipelined(ctx, func(pipe goredis.Pipeliner) error {
		pipe.Auth(ctx, "secret")
		pipe.Select(ctx, 1)
		return nil
	})

	assert.Empty(t, spanNames(recorder), "maintenance commands and dials must not be traced")
}

func TestNewClient_RegularCommandsStillTraced(t *testing.T) {
	client, recorder := newClient(t)
	ctx := context.Background()

	_ = client.Get(ctx, "k").Err()
	_ = client.Set(ctx, "k", "v", 0).Err()
	_, _ = client.Pipelined(ctx, func(pipe goredis.Pipeliner) error {
		pipe.Get(ctx, "a")
		pipe.Ping(ctx)
		return nil
	})

	names := spanNames(recorder)
	assert.Contains(t, names, "get")
	assert.Contains(t, names, "set")
	assert.Contains(t, names, "redis.pipeline get ping", "mixed pipelines are traced")
	assert.NotContains(t, names, "redis.dial")
}

func TestNewClient_WithMaintenanceSpansRestoresThem(t *testing.T) {
	client, recorder := newClient(t, last9redis.WithMaintenanceSpans(true))
	ctx := context.Background()

	_ = client.Ping(ctx).Err()
	_ = client.ClusterSlots(ctx).Err()

	names := spanNames(recorder)
	assert.Contains(t, names, "ping")
	assert.Contains(t, names, "cluster slots")
	assert.Contains(t, names, "redis.dial")
}

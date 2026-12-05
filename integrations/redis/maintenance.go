package redis

import (
	"context"
	"net"
	"strings"

	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"
)

// Connection-maintenance commands run in the background with no parent span,
// so each would become its own root trace.
//
// redisotel v9.7.0 has no command filter, so filtering takes two pieces:
// maintenanceHook, added before the redisotel hook so it runs first, marks
// the context of maintenance commands and dials; suppressingTracerProvider,
// handed to redisotel, returns a no-op span for marked contexts.

type suppressKey struct{}

func suppressSpans(ctx context.Context) context.Context {
	return context.WithValue(ctx, suppressKey{}, true)
}

func spansSuppressed(ctx context.Context) bool {
	suppressed, _ := ctx.Value(suppressKey{}).(bool)
	return suppressed
}

// isMaintenanceCommand reports whether cmd only maintains the connection.
func isMaintenanceCommand(cmd redis.Cmder) bool {
	switch cmd.Name() {
	case "ping", "hello", "auth", "select":
		return true
	case "cluster":
		sub := subcommand(cmd)
		return sub == "slots" || sub == "shards"
	case "client":
		return subcommand(cmd) == "setname"
	}
	return false
}

func subcommand(cmd redis.Cmder) string {
	args := cmd.Args()
	if len(args) < 2 {
		return ""
	}
	sub, _ := args[1].(string)
	return strings.ToLower(sub)
}

type maintenanceHook struct{}

func (maintenanceHook) DialHook(next redis.DialHook) redis.DialHook {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		return next(suppressSpans(ctx), network, addr)
	}
}

func (maintenanceHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if isMaintenanceCommand(cmd) {
			ctx = suppressSpans(ctx)
		}
		return next(ctx, cmd)
	}
}

// ProcessPipelineHook suppresses a pipeline only when every command in it is
// maintenance, so a mixed pipeline keeps its span.
func (maintenanceHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		for _, cmd := range cmds {
			if !isMaintenanceCommand(cmd) {
				return next(ctx, cmds)
			}
		}
		return next(suppressSpans(ctx), cmds)
	}
}

type suppressingTracerProvider struct {
	trace.TracerProvider
}

func (p suppressingTracerProvider) Tracer(name string, opts ...trace.TracerOption) trace.Tracer {
	return suppressingTracer{Tracer: p.TracerProvider.Tracer(name, opts...)}
}

type suppressingTracer struct {
	trace.Tracer
}

var noopTracer = noop.NewTracerProvider().Tracer("")

func (t suppressingTracer) Start(ctx context.Context, name string, opts ...trace.SpanStartOption) (context.Context, trace.Span) {
	if spansSuppressed(ctx) {
		return noopTracer.Start(ctx, name, opts...)
	}
	return t.Tracer.Start(ctx, name, opts...)
}

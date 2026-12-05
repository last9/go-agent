# Last9 Go Agent

<p>
  <a href="https://pkg.go.dev/github.com/last9/go-agent"><img src="https://pkg.go.dev/badge/github.com/last9/go-agent.svg" alt="Go Reference"></a>
  <a href="https://github.com/last9/go-agent/releases"><img src="https://img.shields.io/github/v/release/last9/go-agent" alt="Release"></a>
  <a href="https://github.com/last9/go-agent/actions/workflows/ci.yml"><img src="https://github.com/last9/go-agent/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
</p>

<p>
Last9 Go Agent provides distributed traces, runtime metrics, and log-trace correlation. One call to <code>agent.Start()</code> replaces the OpenTelemetry SDK setup boilerplate, and each framework integration is a drop-in replacement for the standard constructor.
</p>

<p>
This is the SDK path: works anywhere Go runs — VMs, bare metal, Lambda, local development. If you're on Kubernetes and want zero-code instrumentation, the <a href="https://github.com/last9/last9-k8s-observability-installer">eBPF operator</a> is the right tool. Both can coexist: eBPF for base HTTP and DB coverage, this SDK for custom business spans.
</p>

## Table of Contents

- [Quick Start](#quick-start)
- [Framework Support](#framework-support)
- [Database Support](#database-support)
- [GraphQL Support](#graphql-support)
- [Custom Business Spans](#custom-business-spans)
- [ORM Support (GORM)](#orm-support-gorm)
- [MongoDB](#mongodb)
- [Redis](#redis)
- [Kafka](#kafka)
- [SQS](#sqs)
- [HTTP Client](#http-client)
- [Log-Trace Correlation](#log-trace-correlation)
- [Metrics](#metrics)
- [Route Exclusion](#route-exclusion)
- [HTTP Body Capture](#http-body-capture)
- [Code Call-Site Attributes](#code-call-site-attributes)
- [Configuration](#configuration)
- [Testing](#testing)

## Quick Start

```bash
go get github.com/last9/go-agent
```

Set your environment variables:

```bash
export OTEL_EXPORTER_OTLP_ENDPOINT="<your last9 otlp endpoint>"
export OTEL_EXPORTER_OTLP_HEADERS="Authorization=Basic <your last9 token>"
export OTEL_SERVICE_NAME="my-service"
```

Add two lines to `main.go`:

```go
func main() {
    agent.Start()
    defer agent.Shutdown()

    // your application code, unchanged
}
```

Traces and metrics now export to your configured endpoint.

## Framework Support

<p>
Every web framework integration is a drop-in replacement for the standard constructor. You change the import and the instantiation call — nothing else in your application changes.
</p>

### net/http

```go
import nethttpagent "github.com/last9/go-agent/instrumentation/nethttp"

mux := nethttpagent.NewServeMux()
mux.HandleFunc("/users", usersHandler)
http.ListenAndServe(":8080", mux)

// Or wrap an existing handler
http.ListenAndServe(":8080", nethttpagent.WrapHandler(existingMux))

// Or wrap individual handlers
http.Handle("/ping", nethttpagent.Handler(pingHandler, "/ping"))

// Or use the drop-in ListenAndServe
nethttpagent.ListenAndServe(":8080", mux)
```

### Gin

```go
import ginagent "github.com/last9/go-agent/instrumentation/gin"

r := ginagent.Default()   // includes logging & recovery
r := ginagent.New()       // minimal

// Or add to an existing router
r := gin.New()
r.Use(ginagent.Middleware())
```

### Chi

```go
import chiagent "github.com/last9/go-agent/instrumentation/chi"

r := chiagent.New()

// Or instrument an existing router — add AFTER defining routes
// so the middleware can capture the matched route pattern
r := chi.NewRouter()
r.Get("/users/{id}", handler)
chiagent.Use(r)
```

### Echo

```go
import echoagent "github.com/last9/go-agent/instrumentation/echo"

e := echoagent.New()
```

### Gorilla Mux

```go
import gorillaagent "github.com/last9/go-agent/instrumentation/gorilla"

r := gorillaagent.NewRouter()
r.HandleFunc("/ping", handler).Methods("GET")
```

### gRPC

```go
import grpcagent "github.com/last9/go-agent/instrumentation/grpc"

// Server
lis, _ := net.Listen("tcp", ":50051")
s := grpcagent.NewServer()
pb.RegisterGreeterServer(s, &server{})
s.Serve(lis)

// Client
conn, _ := grpc.NewClient("localhost:50051",
    grpc.WithTransportCredentials(insecure.NewCredentials()),
    grpcagent.NewClientDialOption(),
)
```

### gRPC-Gateway

```go
import (
    "github.com/last9/go-agent"
    "github.com/last9/go-agent/instrumentation/grpcgateway"
)

grpcServer := grpcgateway.NewGrpcServer()
pb.RegisterYourServiceServer(grpcServer, &server{})

gwMux := grpcgateway.NewGatewayMux()

conn, _ := grpc.NewClient("localhost:50051",
    grpc.WithTransportCredentials(insecure.NewCredentials()),
    grpcgateway.NewDialOption(),
)

httpMux := http.NewServeMux()
httpMux.Handle("/", gwMux)
http.ListenAndServe(":8080", grpcgateway.WrapHTTPMux(httpMux, "my-gateway"))
```

<p>
The gRPC-Gateway HTTP layer automatically excludes high-volume infrastructure paths from tracing. Default exclusions: <code>/health</code>, <code>/healthz</code>, <code>/readyz</code>, <code>/livez</code>, <code>/metrics</code> (exact match), and prefix matches for <code>/actuator/</code> and <code>/eureka/apps/</code>. User-configured <code>LAST9_EXCLUDED_PATHS</code> and related variables apply on top of these defaults.
</p>

### fasthttp

```go
import fasthttpagent "github.com/last9/go-agent/instrumentation/fasthttp"

handler := func(ctx *fasthttp.RequestCtx) {
    ctx.WriteString("hello")
}
fasthttp.ListenAndServe(":8080", fasthttpagent.Middleware(handler))

// Access the active span context inside a handler
func myHandler(ctx *fasthttp.RequestCtx) {
    otelCtx := fasthttpagent.ContextFromRequest(ctx)
    _, span := otel.Tracer("my-service").Start(otelCtx, "my-op")
    defer span.End()
}
```

### Iris

```go
import irisagent "github.com/last9/go-agent/instrumentation/iris"

app := irisagent.New()   // drop-in for iris.New()
app.Get("/ping", func(ctx iris.Context) {
    ctx.WriteString("pong")
})
app.Listen(":8080")

// Or add to an existing application
app := iris.New()
app.Use(irisagent.Middleware())
```

### Beego

```go
import beegoagent "github.com/last9/go-agent/instrumentation/beego"

app := beegoagent.New()
app.Get("/ping", func(ctx *context.Context) {
    ctx.Output.Body([]byte("pong"))
})
app.Run()

// Or add to an existing server
app := web.NewHttpSever()
app.InsertFilterChain("/*", beegoagent.Middleware())
```

## Database Support

<p>
SQL tracing uses <code>database.Open()</code> instead of <code>sql.Open()</code>. Every query gets a span. Connection pool metrics are collected automatically. The agent extracts host, port, user, and database name from your DSN and stamps them onto spans as OTel semantic convention attributes.
</p>

```go
import "github.com/last9/go-agent/integrations/database"

db, err := database.Open(database.Config{
    DriverName:   "postgres",
    DSN:          "postgres://user:pass@localhost/mydb",
    DatabaseName: "mydb",
})
defer db.Close()

// Use db normally — all queries are automatically traced
rows, err := db.Query("SELECT * FROM users")
```

```go
// Panic on error variant for quick initialization
db := database.MustOpen(database.Config{
    DriverName:   "postgres",
    DSN:          os.Getenv("DATABASE_URL"),
    DatabaseName: "mydb",
})
```

Supported drivers: `postgres`, `pgx`, `mysql`, `sqlite`, `sqlite3`.

### Manual Wrapper Spans

<p>
When you create spans around repository methods, they won't inherit the connection attributes auto-generated by the SQL layer. Use <code>ParseDSNAttributes</code> to stamp them yourself:
</p>

```go
import "github.com/last9/go-agent/integrations/database"

func (r *UserRepo) FindByID(ctx context.Context, id int) (*User, error) {
    ctx, span := tracer.Start(ctx, "FindByID")
    defer span.End()

    span.SetAttributes(database.ParseDSNAttributes(r.dsn, "mysql")...)

    // ... run query
}
```

## GraphQL Support

<p>
The <code>gqlgen</code> package instruments <a href="https://github.com/99designs/gqlgen"><code>99designs/gqlgen</code></a> servers. Every GraphQL operation (query or mutation) gets one INTERNAL span, named after the operation (e.g. <code>query GetUser</code>) and carrying OTel semantic convention attributes (<code>graphql.operation.name</code>, <code>graphql.operation.type</code>). GraphQL-level errors — responses with a populated <code>errors</code> array, which gqlgen returns with HTTP 200 — mark the span as errored and set <code>graphql.error.count</code> and <code>error.type</code>. Field-level resolver spans and GraphQL subscriptions are not instrumented.
</p>

<p>
Wire this alongside your HTTP framework instrumentation so the GraphQL span nests under the SERVER span for the <code>/graphql</code> request. The gqlgen extension does not replace HTTP middleware — it adds operation-level detail inside an already-traced request.
</p>

<p>
If you configure the agent using <code>agent.Start(...)</code> functional options, call <code>agent.Start(...)</code> before <code>gqlgenagent.Use(...)</code>. <code>Use</code> will auto-start the agent (using env-defaults) if it’s not initialized yet, and subsequent <code>agent.Start(opts...)</code> calls won’t take effect.
</p>

```go
import (
    "github.com/go-chi/chi/v5"
    "github.com/99designs/gqlgen/graphql/handler"
    chiagent "github.com/last9/go-agent/instrumentation/chi"
    gqlgenagent "github.com/last9/go-agent/instrumentation/gqlgen"
)

r := chi.NewRouter()
srv := handler.NewDefaultServer(schema)
gqlgenagent.Use(srv, gqlgenagent.Config{})
r.Handle("/graphql", srv)
http.ListenAndServe(":8080", chiagent.Use(r))
```

<p>
<code>Config.IncludeQueryDocument</code> is opt-in and disabled by default. When <code>true</code>, it includes both the raw GraphQL query document text (<code>graphql.document</code>) <em>and</em> raw GraphQL error message text on the span — GraphQL resolver and validation errors routinely echo back the input that caused them (emails, IDs, other user-supplied values), so both are gated behind the same flag. Disable in production environments that handle PII or sensitive data. <code>graphql.operation.name</code>/<code>type</code> and the always-on <code>graphql.error.count</code>/<code>error.type</code> attributes are unaffected by this flag — they carry no query content.
</p>

```go
gqlgenagent.Use(srv, gqlgenagent.Config{
    IncludeQueryDocument: true, // include raw query text and error messages — non-production only
})
```

<p>
If you want the HTTP request span itself to be named after the GraphQL operation, set <code>Config.IncludeOperationInServerSpanName=true</code>. This renames the active parent span (typically your framework's HTTP SERVER span) to <code>query GetUser</code>/<code>mutation CreateUser</code> and also stamps <code>graphql.operation.*</code> attributes onto that parent span. This can increase span-name cardinality; prefer leaving it off unless you explicitly want operation-level naming at the request level.
</p>

```go
gqlgenagent.Use(srv, gqlgenagent.Config{
    IncludeOperationInServerSpanName: true, // rename parent HTTP span to the GraphQL operation name
})
```

## Custom Business Spans

Framework and datastore instrumentation create spans at transport and I/O
boundaries. To make domain-layer work visible between those boundaries, wrap
business methods with the tracing helpers from the root package. The context
received by the callback must be passed to downstream calls so their spans nest
under the business span.

```go
import (
    "context"

    agent "github.com/last9/go-agent"
)

type tracedLeaderboardStore struct {
    next LeaderboardStore
}

func (s *tracedLeaderboardStore) GetLeaderboard(
    ctx context.Context,
    leagueID string,
) (*Leaderboard, error) {
    return agent.TraceFunctionWithResult(
        ctx,
        "LeaderboardStore.GetLeaderboard",
        func(ctx context.Context) (*Leaderboard, error) {
            return s.next.GetLeaderboard(ctx, leagueID)
        },
    )
}
```

`TraceFunction` covers methods that return only an error, while
`TraceFunctionWithResult` covers a result plus an error. Both create INTERNAL
spans, end them automatically, and record returned errors. For methods with
other signatures or spans that need custom attributes, use `StartSpan` and end
the returned span explicitly:

```go
ctx, span := agent.StartSpan(ctx, "LeaderboardStore.GetLeaderboard")
defer span.End()
```

For large interface surfaces, generated decorators can apply these helpers at
the interface boundary. The agent does not generate decorators or instrument
arbitrary function calls automatically.

## ORM Support (GORM)

<p>
For GORM v2, use the official <a href="https://github.com/go-gorm/opentelemetry"><code>gorm.io/plugin/opentelemetry</code></a> tracing plugin directly. It is maintained by the GORM team, ships current OpenTelemetry semantic conventions, and emits connection-pool metrics. <code>go-agent</code> does not wrap or replace it.
</p>

<p>
Pair the upstream plugin with <code>database.Open</code> from this package and you get two-layer tracing per query: the GORM plugin emits an OTel span for the ORM operation, and <code>integrations/database</code> emits a child span for the wire-level SQL.
</p>

```go
import (
    agent "github.com/last9/go-agent"
    "github.com/last9/go-agent/integrations/database"
    _ "github.com/lib/pq"
    "gorm.io/driver/postgres"
    "gorm.io/gorm"
    "gorm.io/plugin/opentelemetry/tracing"
)

func main() {
    agent.Start()
    defer agent.Shutdown()

    sqlDB, err := database.Open(database.Config{
        DriverName: "postgres",
        DSN:        os.Getenv("DATABASE_URL"),
    })
    if err != nil {
        log.Fatal(err)
    }
    defer sqlDB.Close()

    db, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{})
    if err != nil {
        log.Fatal(err)
    }

    if err := db.Use(tracing.NewPlugin()); err != nil {
        log.Fatal(err)
    }

    // Use db normally — pass request contexts via db.WithContext(ctx).
}
```

Trace shape:

```
Gin / HTTP server span
  └─ select users  (gorm.io/plugin/opentelemetry — db.system.name, db.query.text, db.collection.name)
        └─ SELECT  (integrations/database — wire-level SQL, rows affected)
```

A complete docker-compose example with Postgres lives at [opentelemetry-examples/go/gorm](https://github.com/last9/opentelemetry-examples/tree/main/go/gorm).

## MongoDB

```go
import mongoagent "github.com/last9/go-agent/integrations/mongodb"

client, err := mongoagent.NewClient(mongoagent.Config{
    URI: "mongodb://localhost:27017/mydb",
})
defer client.Disconnect(context.Background())

col := client.Database("mydb").Collection("users")
col.InsertOne(ctx, bson.M{"name": "Alice"})
```

Or instrument an existing options struct:

```go
opts := options.Client().ApplyURI(os.Getenv("MONGO_URI"))
client, err := mongoagent.Instrument(opts)
```

All CRUD operations, aggregation pipelines, and index operations are traced. Connection housekeeping (`hello`, `ping`, `isMaster`) and auth handshakes are silently skipped.

## Redis

```go
import redisagent "github.com/last9/go-agent/integrations/redis"

rdb := redisagent.NewClient(&redis.Options{
    Addr: "localhost:6379",
})

// All commands are automatically traced
err := rdb.Set(ctx, "key", "value", 0).Err()
val, err := rdb.Get(ctx, "key").Result()
```

```go
// Cluster support
rdb := redisagent.NewClusterClient(&redis.ClusterOptions{
    Addrs: []string{":7000", ":7001", ":7002"},
})
```

<p>
Connection-maintenance commands (<code>ping</code>, <code>hello</code>, <code>auth</code>, <code>select</code>, <code>client setname</code>, <code>cluster slots</code>, <code>cluster shards</code>) and dials run in the background without a parent span, so they are not traced by default. To trace them, pass <code>redisagent.WithMaintenanceSpans(true)</code> to the <code>WithOptions</code> variant of each helper: <code>NewClientWithOptions</code>, <code>NewClusterClientWithOptions</code>, <code>InstrumentWithOptions</code> or <code>InstrumentClusterWithOptions</code>. Metrics are unaffected.
</p>

## Kafka

### Producer

```go
import kafkaagent "github.com/last9/go-agent/integrations/kafka"

producer, err := kafkaagent.NewSyncProducer(kafkaagent.ProducerConfig{
    Brokers: []string{"localhost:9092"},
})
defer producer.Close()

partition, offset, err := producer.SendMessage(ctx, &sarama.ProducerMessage{
    Topic: "my-topic",
    Value: sarama.StringEncoder("Hello Kafka"),
})
```

### Consumer Group

```go
consumer, err := kafkaagent.NewConsumerGroup(kafkaagent.ConsumerConfig{
    Brokers: []string{"localhost:9092"},
    GroupID: "my-consumer-group",
})
defer consumer.Close()

handler := kafkaagent.WrapConsumerGroupHandler(&MyHandler{})
consumer.Consume(ctx, []string{"my-topic"}, handler)
```

<p>
Trace context is propagated from producer to consumer automatically. When you receive a message, its context already carries the producer's span as parent.
</p>

## SQS

`aws.InstrumentSDK` traces each SQS API call. The `sqs` package adds a CONSUMER span per processed message and carries trace context from producer to consumer in message attributes.

### Consumer

```go
import sqsagent "github.com/last9/go-agent/integrations/sqs"

out, err := client.ReceiveMessage(ctx, &sqs.ReceiveMessageInput{
    QueueUrl:              &queueURL,
    MessageAttributeNames: []string{"All"}, // needed to receive the trace context
    // needed for messaging.aws.sqs.message_group_id on FIFO queues
    MessageSystemAttributeNames: []types.MessageSystemAttributeName{types.MessageSystemAttributeNameAll},
})

// One "<queue> process" CONSUMER span per message; use the handler's ctx for downstream calls.
err = sqsagent.ProcessMessages(ctx, queueURL, out.Messages, func(ctx context.Context, msg types.Message) error {
    return handle(ctx, msg)
})
```

<p>
A failing handler marks its span as an error; the remaining messages are still processed and the errors are returned joined. The process span links to the producer's span; pass <code>sqsagent.WithParentFromMessage()</code> to make it the parent instead. For a custom loop, use <code>sqsagent.StartProcessSpan(ctx, queueURL, msg)</code> and end the span yourself.
</p>

<p>
The process and send spans use <code>messaging.system=aws_sqs</code> (OpenTelemetry semconv); the otelaws API-call spans report <code>AmazonSQS</code>, which comes from upstream otelaws.
</p>

### Producer

```go
_, err := sqsagent.SendMessage(ctx, client, &sqs.SendMessageInput{
    QueueUrl:    &queueURL,
    MessageBody: aws.String("hello"),
})
// or sqsagent.SendMessageBatch(ctx, client, batchInput)
```

<p>
Each call runs in a <code>&lt;queue&gt; send</code> PRODUCER span (one per batch for <code>SendMessageBatch</code>, marked Error if any entry comes back in <code>Failed</code>), a child of the span in <code>ctx</code> if there is one and the parent of the otelaws <code>SQS.SendMessage</code> span. Its context is added as <code>traceparent</code>/<code>tracestate</code>/<code>baggage</code> String attributes, keeping any keys you set, so the consumer's process span links to it. If that would exceed the SQS limit of 10 message attributes, the message is sent without it and a warning is logged once.
</p>

See [`examples/sqs-worker`](examples/sqs-worker) for a complete worker.

## HTTP Client

```go
import (
    "net/http/httptrace"
    httpagent "github.com/last9/go-agent/integrations/http"
    "go.opentelemetry.io/contrib/instrumentation/net/http/httptrace/otelhttptrace"
)

client := httpagent.NewClient(&http.Client{
    Timeout: 10 * time.Second,
})

ctx = httptrace.WithClientTrace(ctx, otelhttptrace.NewClientTrace(ctx))
req, _ := http.NewRequestWithContext(ctx, "GET", "https://api.example.com/data", nil)
resp, err := client.Do(req)
```

## Log-Trace Correlation

<p>
The agent injects <code>trace_id</code> and <code>span_id</code> into your log entries so you can jump from a log line directly to its trace. Works with both <code>log/slog</code> and Uber's <code>zap</code>.
</p>

### slog

```go
import slogagent "github.com/last9/go-agent/instrumentation/slog"

// One-line global setup
slogagent.SetDefault(os.Stdout, nil, nil)

// All *Context calls now include trace_id and span_id
slog.InfoContext(ctx, "processing request", "user_id", 42)
// Output: {"level":"INFO","msg":"processing request","user_id":42,"trace_id":"abc123...","span_id":"def456..."}
```

Or wrap an existing handler:

```go
base := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})
handler := slogagent.NewHandler(base, nil)
logger := slog.New(handler)
```

Custom attribute keys:

```go
handler := slogagent.NewJSONHandler(os.Stdout, nil, &slogagent.Options{
    TraceKey: "dd.trace_id",
    SpanKey:  "dd.span_id",
})
```

Trace fields are only injected when you use `*Context` methods (`InfoContext`, `ErrorContext`, etc.) with a context that holds an active span. Calls without context pass through unchanged.

### zap

```go
import zapagent "github.com/last9/go-agent/instrumentation/zap"

// Spread trace fields inline — no wrapper needed
logger.Info("request handled",
    zap.String("path", r.URL.Path),
    zapagent.TraceFields(ctx)...,
)
```

Or use the logger wrapper for context-aware methods:

```go
base, _ := zap.NewProduction()
logger := zapagent.New(base, nil)

logger.InfoContext(ctx, "user created", zap.String("user_id", "42"))
logger.ErrorContext(ctx, "payment failed", zap.Error(err))
```

## Metrics

<p>
Runtime, HTTP, gRPC, database, Kafka, and Redis metrics are collected automatically — no configuration required. For business metrics, the <code>metrics</code> package provides helpers for the four standard instrument types.
</p>

### Custom Metrics

```go
import "github.com/last9/go-agent/metrics"

// Counter — monotonically increasing
requestCounter := metrics.NewCounter(
    "app.requests.total",
    "Total number of requests processed",
    "{request}",
)
requestCounter.Inc(ctx, attribute.String("endpoint", "/api/users"))

// Histogram — distribution of values
latencyHistogram := metrics.NewHistogram(
    "app.processing.duration",
    "Processing duration in milliseconds",
    "ms",
)
latencyHistogram.Record(ctx, duration, attribute.String("operation", "compute"))

// Gauge — current value via async callback
workerGauge := metrics.NewGauge(
    "app.workers.active",
    "Number of active worker goroutines",
    "{worker}",
    func(ctx context.Context) int64 {
        return atomic.LoadInt64(&activeWorkers)
    },
)

// UpDownCounter — value that increases and decreases
queueSize := metrics.NewUpDownCounter(
    "app.queue.size",
    "Number of items in processing queue",
    "{item}",
)
queueSize.Add(ctx, 10, attribute.String("queue", "high-priority"))
queueSize.Add(ctx, -5, attribute.String("queue", "high-priority"))
```

Use standard UCUM units: `ms`/`s` for time, `By` for bytes, `{item}`/`{request}` for counts, `%` for percentages.

### Automatic Metrics Reference

| Source | Metrics |
|--------|---------|
| **Runtime** | the full OTel runtime suite (15+ metrics): heap alloc, goroutines, GC count, GC pause, and more |
| **HTTP/gRPC** | request duration, request/response size, active requests, RPC latency |
| **Database** | connection pool usage, idle, max, wait/use/idle times |
| **MongoDB** | operation count, error count, operation duration |
| **Kafka** | messages sent/received, errors, send/process latency, message size |
| **Redis** | pool usage, command duration, connection timeouts |

## Route Exclusion

<p>
Health checks and infrastructure endpoints are excluded from tracing by default. This works across all supported frameworks.
</p>

Default excluded paths: `/health`, `/healthz`, `/metrics`, `/ready`, `/live`, `/ping`, and glob variants like `/*/health`. The gRPC-Gateway integration uses the same defaults plus `/readyz`, `/livez`, `/actuator/**`, and `/eureka/apps/**`.

Configure via environment variables:

```bash
# Exact paths
export LAST9_EXCLUDED_PATHS="/health,/healthz,/status,/version"

# Prefix exclusions
export LAST9_EXCLUDED_PATH_PREFIXES="/internal/,/debug/"

# Glob patterns
export LAST9_EXCLUDED_PATH_PATTERNS="/*/health,/*/metrics"

# Trace everything — disable all defaults
export LAST9_EXCLUDED_PATHS=""
export LAST9_EXCLUDED_PATH_PATTERNS=""
```

Matching runs in order: exact path (O(1) map lookup) → prefix → glob. First match wins.

## HTTP Body Capture

<p>
The <code>httpcapture</code> middleware records HTTP request and response bodies onto the active OTel span as <code>http.request.body</code> and <code>http.response.body</code> attributes. It is framework-agnostic — a single <code>net/http</code> middleware that wraps any handler or router.
</p>

<p>
Body capture is opt-in and disabled by default. Enable it only after confirming your payloads do not contain PII or credentials. For production, prefer redacting sensitive fields at the collector layer using a transform processor rather than in the application.
</p>

```bash
go get github.com/last9/go-agent/instrumentation/httpcapture
```

Place `httpcapture.Middleware` **inside** your OTel tracing middleware so the span is already active in context:

### net/http

```go
import (
    nethttpagent "github.com/last9/go-agent/instrumentation/nethttp"
    "github.com/last9/go-agent/instrumentation/httpcapture"
)

mux := http.NewServeMux()
mux.HandleFunc("/api", myHandler)

// httpcapture wraps the mux; nethttp wraps httpcapture — span exists before httpcapture runs
http.ListenAndServe(":8080", nethttpagent.WrapHandler(httpcapture.Middleware(mux)))
```

### Gin

```go
import (
    ginagent "github.com/last9/go-agent/instrumentation/gin"
    "github.com/last9/go-agent/instrumentation/httpcapture"
)

r := ginagent.New()
r.POST("/api", myHandler)

http.ListenAndServe(":8080", httpcapture.Middleware(r))
```

### Echo

```go
import (
    echoagent "github.com/last9/go-agent/instrumentation/echo"
    "github.com/last9/go-agent/instrumentation/httpcapture"
)

e := echoagent.New()
e.POST("/api", myHandler)

http.ListenAndServe(":8080", httpcapture.Middleware(e))
```

### Configuration

Enable and tune body capture via environment variables:

```bash
# Enable body capture (default: false)
export LAST9_BODY_CAPTURE_ENABLED=true

# Maximum bytes captured per body (default: 8192)
export LAST9_BODY_CAPTURE_MAX_BYTES=4096

# Only capture bodies on error responses — status >= 400 (default: false)
# No allocation overhead on successful requests when enabled.
export LAST9_BODY_CAPTURE_ON_ERROR_ONLY=true

# Comma-separated Content-Type prefixes to capture
# (default: application/json,application/xml,text/plain)
export LAST9_BODY_CAPTURE_CONTENT_TYPES="application/json,text/plain"
```

Setting `LAST9_BODY_CAPTURE_CONTENT_TYPES=""` captures all content types. Setting `LAST9_BODY_CAPTURE_MAX_BYTES=0` records no bytes but the middleware overhead still applies — use `LAST9_BODY_CAPTURE_ENABLED=false` to disable entirely.

### Span Attributes

| Attribute | Description |
|-----------|-------------|
| `http.request.body` | Captured request body, truncated to `LAST9_BODY_CAPTURE_MAX_BYTES` |
| `http.response.body` | Captured response body, truncated to `LAST9_BODY_CAPTURE_MAX_BYTES` |

These attributes are not part of OTel semantic conventions; they follow the convention established by [last9/dotnet-otel-body-capture](https://github.com/last9/dotnet-otel-body-capture).

## Code Call-Site Attributes

<p>
The agent automatically stamps the source location of each span onto its attributes — no configuration required. <code>agent.Start()</code> registers a span processor that walks the call stack when a span begins and records where in your code it originated.
</p>

This applies to **Client**, **Producer**, and **Consumer** spans — the outbound calls (HTTP requests, DB queries, message publishes, queue consumes) where knowing the call site speeds up debugging. **Server** and **Internal** spans are skipped to keep overhead off the hot path. The processor reuses its stack-frame buffer via `sync.Pool` and adds no per-span heap allocation.

### Span Attributes

| Attribute | Description |
|-----------|-------------|
| `code.function` | Function that created the span |
| `code.filepath` | Source file path |
| `code.lineno` | Line number |

Attribute keys follow OTel semantic conventions (`semconv` v1.25.0). Stack frames inside the standard library, the OTel SDK, the agent itself, and instrumented drivers are skipped so the recorded location points at your application code.

## Configuration

| Variable | Required | Description |
|----------|----------|-------------|
| `OTEL_EXPORTER_OTLP_ENDPOINT` | Yes | Last9 OTLP endpoint |
| `OTEL_EXPORTER_OTLP_HEADERS` | Yes | Authorization header |
| `OTEL_SERVICE_NAME` | No | Service name (default: `unknown-service`) |
| `OTEL_SERVICE_VERSION` | No | Service version, e.g. git commit SHA |
| `OTEL_RESOURCE_ATTRIBUTES` | No | Additional attributes as `key=value` pairs |
| `OTEL_TRACES_SAMPLER` | No | Sampling strategy (default: `always_on`) |
| `LAST9_TRACE_SAMPLE_RATE` | No | Probabilistic sample rate, e.g. `0.1` for 10% |
| `LAST9_EXCLUDED_PATHS` | No | Exact paths excluded from tracing |
| `LAST9_EXCLUDED_PATH_PREFIXES` | No | Path prefixes excluded from tracing |
| `LAST9_EXCLUDED_PATH_PATTERNS` | No | Glob patterns excluded from tracing |
| `LAST9_BODY_CAPTURE_ENABLED` | No | Enable HTTP body capture (default: `false`) |
| `LAST9_BODY_CAPTURE_MAX_BYTES` | No | Max bytes captured per body (default: `8192`) |
| `LAST9_BODY_CAPTURE_ON_ERROR_ONLY` | No | Capture only on status >= 400 (default: `false`) |
| `LAST9_BODY_CAPTURE_CONTENT_TYPES` | No | Content-Type prefixes to capture (default: `application/json,application/xml,text/plain`) |

The agent automatically detects and records host info, OS, architecture, container ID, and process details as resource attributes. It also stamps `telemetry.distro.name=last9-go-agent` and `telemetry.distro.version` so telemetry from this agent is identifiable on the backend.

## Requirements

- Go 1.24 or later (required by OpenTelemetry Go 1.41+)
- OpenTelemetry Tracing/Metrics API 1.41.0
- Semantic Conventions v1.25.0

## Testing

```bash
# Unit tests — no Docker required
make test-unit

# Integration tests — requires Docker
make docker-up
make test-integration
make docker-down
```

Integration tests require Docker for Postgres, MySQL, Redis, and Kafka. Proto files for gRPC tests are generated via `buf`.

## Contributing

Open an issue first, then fork, branch, and submit a pull request. Run `golangci-lint run --timeout=5m ./...` before pushing.

## License

Apache License 2.0. See [LICENSE](LICENSE).

---

Built on [OpenTelemetry Go](https://github.com/open-telemetry/opentelemetry-go) and [opentelemetry-go-contrib](https://github.com/open-telemetry/opentelemetry-go-contrib).

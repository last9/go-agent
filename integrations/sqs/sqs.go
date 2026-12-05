// Package sqs provides OpenTelemetry instrumentation for Amazon SQS consumers
// and producers built on the AWS SDK for Go v2.
//
// The AWS API calls themselves (ReceiveMessage, SendMessage, DeleteMessage, ...)
// are traced by integrations/aws.InstrumentSDK. This package adds what the SDK
// middleware cannot see: a CONSUMER span around the processing of each message,
// and trace context propagation from producer to consumer through message
// attributes.
package sqs

import (
	"context"
	"errors"
	"log"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/sqs/types"
	agent "github.com/last9/go-agent"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	semconv "go.opentelemetry.io/otel/semconv/v1.25.0"
	"go.opentelemetry.io/otel/trace"
)

const instrumentationName = "github.com/last9/go-agent/integrations/sqs"

// Attribute keys not available in semconv v1.25.0.
var (
	messagingOperationTypeKey = attribute.Key("messaging.operation.type")
	messagingOperationNameKey = attribute.Key("messaging.operation.name")
	messageGroupIDKey         = attribute.Key("messaging.aws.sqs.message_group_id")
)

// Option customises the SQS instrumentation.
type Option func(*config)

type config struct {
	tracerProvider    trace.TracerProvider
	parentFromMessage bool
}

// WithTracerProvider sets the TracerProvider used to create spans.
// Defaults to the global provider.
func WithTracerProvider(tp trace.TracerProvider) Option {
	return func(c *config) { c.tracerProvider = tp }
}

// WithParentFromMessage makes the producer's span, extracted from the message
// attributes, the parent of the process span. By default the process span is
// a child of the caller's context and only links to the producer's span, as
// the messaging semantic conventions recommend for batch receives.
func WithParentFromMessage() Option {
	return func(c *config) { c.parentFromMessage = true }
}

func newConfig(opts []Option) *config {
	c := &config{}
	for _, opt := range opts {
		opt(c)
	}
	if c.tracerProvider == nil {
		c.tracerProvider = otel.GetTracerProvider()
	}
	return c
}

// ProcessMessages runs handler for each message inside its own CONSUMER span
// named "<queue name> process", passing the span's context to the handler.
// Downstream calls made with that context become children of the span.
//
// A failing handler marks its span as an error; the remaining messages are
// still processed and all handler errors are returned joined.
//
//	out, err := client.ReceiveMessage(ctx, &sqs.ReceiveMessageInput{
//	    QueueUrl:              &queueURL,
//	    MessageAttributeNames: []string{"All"},
//	})
//	err = sqs.ProcessMessages(ctx, queueURL, out.Messages, handle)
func ProcessMessages(ctx context.Context, queueURL string, msgs []types.Message,
	handler func(ctx context.Context, msg types.Message) error, opts ...Option) error {
	var errs []error
	for _, msg := range msgs {
		msgCtx, span := StartProcessSpan(ctx, queueURL, msg, opts...)
		if err := handler(msgCtx, msg); err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
			errs = append(errs, err)
		}
		span.End()
	}
	return errors.Join(errs...)
}

// StartProcessSpan starts the CONSUMER span for processing msg, for callers
// that run their own per-message loop. The caller must end the span.
//
//	for _, msg := range out.Messages {
//	    ctx, span := sqs.StartProcessSpan(ctx, queueURL, msg)
//	    err := handle(ctx, msg)
//	    span.End()
//	}
func StartProcessSpan(ctx context.Context, queueURL string, msg types.Message, opts ...Option) (context.Context, trace.Span) {
	ensureAgent()
	cfg := newConfig(opts)
	queue := queueName(queueURL)

	attrs := []attribute.KeyValue{
		semconv.MessagingSystemAWSSqs,
		semconv.MessagingDestinationNameKey.String(queue),
		messagingOperationTypeKey.String("process"),
		messagingOperationNameKey.String("process"),
	}
	if msg.MessageId != nil {
		attrs = append(attrs, semconv.MessagingMessageIDKey.String(*msg.MessageId))
	}
	if groupID := msg.Attributes[string(types.MessageSystemAttributeNameMessageGroupId)]; groupID != "" {
		attrs = append(attrs, messageGroupIDKey.String(groupID))
	}

	spanOpts := []trace.SpanStartOption{
		trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(attrs...),
	}
	// Clear the caller's span first so a message without trace context is
	// not mistaken for one sent from the poll loop's span. The span starts
	// from the extracted context so the handler also keeps everything else
	// the propagator restored, such as baggage.
	extracted := otel.GetTextMapPropagator().Extract(
		trace.ContextWithSpanContext(ctx, trace.SpanContext{}), messageAttributeCarrier(msg.MessageAttributes))
	if producer := trace.SpanContextFromContext(extracted); producer.IsValid() && cfg.parentFromMessage {
		ctx = extracted
	} else {
		if producer.IsValid() {
			spanOpts = append(spanOpts, trace.WithLinks(trace.Link{SpanContext: producer}))
		}
		ctx = trace.ContextWithSpan(extracted, trace.SpanFromContext(ctx))
	}

	return cfg.tracerProvider.Tracer(instrumentationName).Start(ctx, queue+" process", spanOpts...)
}

// queueName returns the last path segment of an SQS queue URL.
func queueName(queueURL string) string {
	trimmed := strings.TrimRight(queueURL, "/")
	return trimmed[strings.LastIndex(trimmed, "/")+1:]
}

func ensureAgent() {
	if !agent.IsInitialized() {
		if err := agent.Start(); err != nil {
			log.Printf("[Last9 Agent] Warning: Failed to auto-start agent for SQS instrumentation: %v", err)
		}
	}
}

// messageAttributeCarrier reads trace context from SQS string message attributes.
type messageAttributeCarrier map[string]types.MessageAttributeValue

func (c messageAttributeCarrier) Get(key string) string {
	if v, ok := c[key]; ok && v.StringValue != nil {
		return *v.StringValue
	}
	return ""
}

func (c messageAttributeCarrier) Set(string, string) {}

func (c messageAttributeCarrier) Keys() []string {
	keys := make([]string, 0, len(c))
	for k := range c {
		keys = append(keys, k)
	}
	return keys
}

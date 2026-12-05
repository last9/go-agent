package sqs

import (
	"context"
	"fmt"
	"log"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/aws/aws-sdk-go-v2/service/sqs/types"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	semconv "go.opentelemetry.io/otel/semconv/v1.25.0"
	"go.opentelemetry.io/otel/trace"
)

// maxMessageAttributes is the SQS limit on message attributes per message.
const maxMessageAttributes = 10

var warnAttributeLimitOnce sync.Once

// SendMessage sends the message inside a "<queue name> send" PRODUCER span
// and injects that span's context into the message attributes, so the
// consumer's process span links to (or, with WithParentFromMessage, is a
// child of) it. The caller's input is not modified.
//
// The span is a child of the span in ctx, if any, and the API call runs in
// its context, so the CLIENT span from integrations/aws.InstrumentSDK
// becomes its child.
//
// Unlike the consumer helpers, it does not auto-start the agent: it uses the
// global providers as they are, and starting the agent here would replace a
// caller's own providers.
func SendMessage(ctx context.Context, client *sqs.Client, in *sqs.SendMessageInput, optFns ...func(*sqs.Options)) (*sqs.SendMessageOutput, error) {
	if in == nil {
		return client.SendMessage(ctx, in, optFns...)
	}
	ctx, span := startSendSpan(ctx, aws.ToString(in.QueueUrl))
	defer span.End()

	withContext := *in
	withContext.MessageAttributes = injectTraceContext(ctx, in.MessageAttributes)
	out, err := client.SendMessage(ctx, &withContext, optFns...)
	if err != nil {
		recordSendError(span, err)
	} else if out != nil && out.MessageId != nil {
		span.SetAttributes(semconv.MessagingMessageIDKey.String(*out.MessageId))
	}
	return out, err
}

// SendMessageBatch sends the batch inside one "<queue name> send" PRODUCER
// span and injects that span's context into the message attributes of every
// entry. The caller's input is not modified. The span's status is Error if
// the call fails or any entry is returned in Failed. Like SendMessage, it
// does not auto-start the agent.
func SendMessageBatch(ctx context.Context, client *sqs.Client, in *sqs.SendMessageBatchInput, optFns ...func(*sqs.Options)) (*sqs.SendMessageBatchOutput, error) {
	if in == nil {
		return client.SendMessageBatch(ctx, in, optFns...)
	}
	ctx, span := startSendSpan(ctx, aws.ToString(in.QueueUrl),
		semconv.MessagingBatchMessageCountKey.Int(len(in.Entries)))
	defer span.End()

	withContext := *in
	withContext.Entries = make([]types.SendMessageBatchRequestEntry, len(in.Entries))
	for i, entry := range in.Entries {
		entry.MessageAttributes = injectTraceContext(ctx, entry.MessageAttributes)
		withContext.Entries[i] = entry
	}
	out, err := client.SendMessageBatch(ctx, &withContext, optFns...)
	if err != nil {
		recordSendError(span, err)
	} else if out != nil && len(out.Failed) > 0 {
		// SQS reports rejected entries in Failed with HTTP 200 and a nil error.
		recordSendError(span, fmt.Errorf("%d of %d messages failed", len(out.Failed), len(in.Entries)))
	}
	return out, err
}

func startSendSpan(ctx context.Context, queueURL string, extra ...attribute.KeyValue) (context.Context, trace.Span) {
	queue := queueName(queueURL)
	attrs := append([]attribute.KeyValue{
		semconv.MessagingSystemAWSSqs,
		semconv.MessagingDestinationNameKey.String(queue),
		messagingOperationTypeKey.String("send"),
		messagingOperationNameKey.String("send"),
	}, extra...)
	return otel.GetTracerProvider().Tracer(instrumentationName).Start(ctx, queue+" send",
		trace.WithSpanKind(trace.SpanKindProducer),
		trace.WithAttributes(attrs...))
}

func recordSendError(span trace.Span, err error) {
	span.RecordError(err)
	span.SetStatus(codes.Error, err.Error())
}

// injectTraceContext returns attrs plus the propagator's fields for ctx as
// String attributes. Keys the caller already set are kept. If the new keys
// would exceed the SQS attribute limit, nothing is injected: a partial
// context (e.g. tracestate without traceparent) is worse than none, and the
// send must not fail because of tracing.
func injectTraceContext(ctx context.Context, attrs map[string]types.MessageAttributeValue) map[string]types.MessageAttributeValue {
	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)
	for key := range carrier {
		if _, exists := attrs[key]; exists {
			delete(carrier, key)
		}
	}
	if len(carrier) == 0 {
		return attrs
	}
	if len(attrs)+len(carrier) > maxMessageAttributes {
		warnAttributeLimitOnce.Do(func() {
			log.Printf("[Last9 Agent] Warning: SQS message attribute limit (%d) reached; trace context not propagated", maxMessageAttributes)
		})
		return attrs
	}

	injected := make(map[string]types.MessageAttributeValue, len(attrs)+len(carrier))
	for key, value := range attrs {
		injected[key] = value
	}
	for key, value := range carrier {
		injected[key] = types.MessageAttributeValue{DataType: aws.String("String"), StringValue: aws.String(value)}
	}
	return injected
}

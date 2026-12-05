package sqs

import (
	"context"
	"log"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/aws/aws-sdk-go-v2/service/sqs/types"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
)

// maxMessageAttributes is the SQS limit on message attributes per message.
const maxMessageAttributes = 10

var warnAttributeLimitOnce sync.Once

// SendMessage injects the trace context of ctx into the message attributes
// and sends the message. The caller's input is not modified.
//
// The API call's own span comes from integrations/aws.InstrumentSDK; this
// function only propagates context, so the consumer's process span can link
// to (or, with WithParentFromMessage, be a child of) the span active in ctx.
//
// Unlike the consumer helpers, it does not auto-start the agent: it only
// reads the global propagator, and a span in ctx means tracing is already set
// up. Starting the agent here would also replace a caller's own providers.
func SendMessage(ctx context.Context, client *sqs.Client, in *sqs.SendMessageInput, optFns ...func(*sqs.Options)) (*sqs.SendMessageOutput, error) {
	if in != nil {
		withContext := *in
		withContext.MessageAttributes = injectTraceContext(ctx, in.MessageAttributes)
		in = &withContext
	}
	return client.SendMessage(ctx, in, optFns...)
}

// SendMessageBatch injects the trace context of ctx into the message
// attributes of every entry and sends the batch. The caller's input is not
// modified. Like SendMessage, it does not auto-start the agent.
func SendMessageBatch(ctx context.Context, client *sqs.Client, in *sqs.SendMessageBatchInput, optFns ...func(*sqs.Options)) (*sqs.SendMessageBatchOutput, error) {
	if in != nil {
		withContext := *in
		withContext.Entries = make([]types.SendMessageBatchRequestEntry, len(in.Entries))
		for i, entry := range in.Entries {
			entry.MessageAttributes = injectTraceContext(ctx, entry.MessageAttributes)
			withContext.Entries[i] = entry
		}
		in = &withContext
	}
	return client.SendMessageBatch(ctx, in, optFns...)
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

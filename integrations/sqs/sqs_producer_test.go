package sqs_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/aws/aws-sdk-go-v2/service/sqs/types"
	"github.com/aws/smithy-go/middleware"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	last9sqs "github.com/last9/go-agent/integrations/sqs"
	"github.com/last9/go-agent/tests/testutil"
)

// fakeClient returns an SQS client whose requests never leave the process:
// an Initialize middleware records the input and returns output directly.
func fakeClient(captured *any, output any) *sqs.Client {
	return recordingClient(captured, new(trace.SpanContext), output, nil)
}

// recordingClient is fakeClient that also records the span active in the
// API call's context, where otelaws would start its CLIENT span, and fails
// the call with err when it is not nil.
func recordingClient(captured *any, callSpan *trace.SpanContext, output any, err error) *sqs.Client {
	return sqs.New(sqs.Options{
		Region: "us-east-1",
		APIOptions: []func(*middleware.Stack) error{func(stack *middleware.Stack) error {
			return stack.Initialize.Add(middleware.InitializeMiddlewareFunc("capture",
				func(ctx context.Context, in middleware.InitializeInput, _ middleware.InitializeHandler) (middleware.InitializeOutput, middleware.Metadata, error) {
					*captured = in.Parameters
					*callSpan = trace.SpanContextFromContext(ctx)
					return middleware.InitializeOutput{Result: output}, middleware.Metadata{}, err
				}), middleware.Before)
		}},
	})
}

// newGlobalRecorder is newRecorder with the provider also installed
// globally, where the producer helpers get their tracer from.
func newGlobalRecorder(t *testing.T) (*tracetest.SpanRecorder, *sdktrace.TracerProvider) {
	t.Helper()
	recorder, tp := newRecorder(t)
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	t.Cleanup(func() { otel.SetTracerProvider(previous) })
	return recorder, tp
}

func stringAttr(v string) types.MessageAttributeValue {
	return types.MessageAttributeValue{DataType: aws.String("String"), StringValue: aws.String(v)}
}

func TestSendMessage_InjectsTraceContext(t *testing.T) {
	_, tp := newGlobalRecorder(t)
	ctx, span := tp.Tracer("test").Start(context.Background(), "publish")
	defer span.End()

	var captured any
	client := fakeClient(&captured, &sqs.SendMessageOutput{MessageId: aws.String("m-1")})
	in := &sqs.SendMessageInput{
		QueueUrl:          aws.String(queueURL),
		MessageBody:       aws.String("hello"),
		MessageAttributes: map[string]types.MessageAttributeValue{"tenant": stringAttr("acme")},
	}

	out, err := last9sqs.SendMessage(ctx, client, in)
	require.NoError(t, err)
	assert.Equal(t, "m-1", *out.MessageId)

	sent := captured.(*sqs.SendMessageInput)
	attrs := sent.MessageAttributes
	assert.Equal(t, "acme", *attrs["tenant"].StringValue)
	require.Contains(t, attrs, "traceparent")
	assert.Equal(t, "String", *attrs["traceparent"].DataType)
	assert.Contains(t, *attrs["traceparent"].StringValue, span.SpanContext().TraceID().String())
	assert.Len(t, in.MessageAttributes, 1, "caller's input must not be mutated")
}

func TestSendMessage_StartsProducerSpanWithoutActiveSpan(t *testing.T) {
	recorder, _ := newGlobalRecorder(t)

	var captured any
	var callSpan trace.SpanContext
	client := recordingClient(&captured, &callSpan, &sqs.SendMessageOutput{MessageId: aws.String("m-1")}, nil)
	_, err := last9sqs.SendMessage(context.Background(), client, &sqs.SendMessageInput{QueueUrl: aws.String(queueURL), MessageBody: aws.String("x")})
	require.NoError(t, err)

	send := testutil.RequireSpanByName(t, recorder.Ended(), "orders.fifo send")
	testutil.AssertSpanKind(t, send, trace.SpanKindProducer)
	testutil.AssertSpanAttribute(t, send, "messaging.system", "aws_sqs")
	testutil.AssertSpanAttribute(t, send, "messaging.destination.name", "orders.fifo")
	testutil.AssertSpanAttribute(t, send, "messaging.operation.type", "send")
	testutil.AssertSpanAttribute(t, send, "messaging.operation.name", "send")
	testutil.AssertSpanAttribute(t, send, "messaging.message.id", "m-1")
	assert.Equal(t, send.SpanContext(), callSpan, "the API call (otelaws CLIENT span) must be a child of the PRODUCER span")

	traceparent := *captured.(*sqs.SendMessageInput).MessageAttributes["traceparent"].StringValue
	assert.Contains(t, traceparent, send.SpanContext().SpanID().String())
}

func TestSendMessage_ProducerSpanIsChildOfCallerSpan(t *testing.T) {
	recorder, tp := newGlobalRecorder(t)
	ctx, caller := tp.Tracer("test").Start(context.Background(), "publish")

	var captured any
	_, err := last9sqs.SendMessage(ctx, fakeClient(&captured, &sqs.SendMessageOutput{}), &sqs.SendMessageInput{QueueUrl: aws.String(queueURL)})
	require.NoError(t, err)
	caller.End()

	send := testutil.RequireSpanByName(t, recorder.Ended(), "orders.fifo send")
	testutil.AssertParentChild(t, testutil.RequireSpanByName(t, recorder.Ended(), "publish"), send)
}

func TestSendMessage_RoundTripLinksProcessSpanToProducerSpan(t *testing.T) {
	recorder, tp := newGlobalRecorder(t)

	var captured any
	client := fakeClient(&captured, &sqs.SendMessageOutput{})
	_, err := last9sqs.SendMessage(context.Background(), client, &sqs.SendMessageInput{QueueUrl: aws.String(queueURL), MessageBody: aws.String("x")})
	require.NoError(t, err)

	received := types.Message{MessageId: aws.String("m-1"), MessageAttributes: captured.(*sqs.SendMessageInput).MessageAttributes}
	err = last9sqs.ProcessMessages(context.Background(), queueURL, []types.Message{received},
		func(context.Context, types.Message) error { return nil }, last9sqs.WithTracerProvider(tp))
	require.NoError(t, err)

	send := testutil.RequireSpanByName(t, recorder.Ended(), "orders.fifo send")
	process := testutil.RequireSpanByName(t, recorder.Ended(), "orders.fifo process")
	require.Len(t, process.Links(), 1)
	assert.Equal(t, send.SpanContext().TraceID(), process.Links()[0].SpanContext.TraceID())
	assert.Equal(t, send.SpanContext().SpanID(), process.Links()[0].SpanContext.SpanID())
}

func TestSendMessage_FailedSendMarksProducerSpanError(t *testing.T) {
	recorder, _ := newGlobalRecorder(t)

	var captured any
	var callSpan trace.SpanContext
	client := recordingClient(&captured, &callSpan, nil, errors.New("queue does not exist"))
	_, err := last9sqs.SendMessage(context.Background(), client, &sqs.SendMessageInput{QueueUrl: aws.String(queueURL)})
	require.Error(t, err)

	testutil.AssertSpanError(t, testutil.RequireSpanByName(t, recorder.Ended(), "orders.fifo send"))
}

func TestSendMessage_DoesNotOverwriteCallerKeys(t *testing.T) {
	_, tp := newGlobalRecorder(t)
	ctx, span := tp.Tracer("test").Start(context.Background(), "publish")
	defer span.End()

	var captured any
	client := fakeClient(&captured, &sqs.SendMessageOutput{})
	_, err := last9sqs.SendMessage(ctx, client, &sqs.SendMessageInput{
		QueueUrl:          aws.String(queueURL),
		MessageAttributes: map[string]types.MessageAttributeValue{"traceparent": stringAttr("caller-value")},
	})
	require.NoError(t, err)
	assert.Equal(t, "caller-value", *captured.(*sqs.SendMessageInput).MessageAttributes["traceparent"].StringValue)
}

func TestSendMessage_AttributeLimitSkipsInjectionAndWarnsOnce(t *testing.T) {
	_, tp := newGlobalRecorder(t)
	ctx, span := tp.Tracer("test").Start(context.Background(), "publish")
	defer span.End()

	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	full := map[string]types.MessageAttributeValue{}
	for i := 0; i < 10; i++ {
		full[fmt.Sprintf("k%d", i)] = stringAttr("v")
	}
	nine := map[string]types.MessageAttributeValue{}
	for i := 0; i < 9; i++ {
		nine[fmt.Sprintf("k%d", i)] = stringAttr("v")
	}

	var captured any
	client := fakeClient(&captured, &sqs.SendMessageOutput{})
	for range 2 {
		_, err := last9sqs.SendMessage(ctx, client, &sqs.SendMessageInput{QueueUrl: aws.String(queueURL), MessageAttributes: full})
		require.NoError(t, err)
		assert.Len(t, captured.(*sqs.SendMessageInput).MessageAttributes, 10)
		assert.NotContains(t, captured.(*sqs.SendMessageInput).MessageAttributes, "traceparent")
	}
	assert.Equal(t, 1, strings.Count(logs.String(), "message attribute limit"), "warns once: %s", logs.String())

	// At 9 attributes traceparent fits, but traceparent+baggage would not.
	bag := otel.GetTextMapPropagator().Extract(ctx, propagation.MapCarrier{"baggage": "user=alice"})
	_, err := last9sqs.SendMessage(bag, client, &sqs.SendMessageInput{QueueUrl: aws.String(queueURL), MessageAttributes: nine})
	require.NoError(t, err)
	assert.Len(t, captured.(*sqs.SendMessageInput).MessageAttributes, 9, "partial injection would break the context")
}

func TestSendMessageBatch_InjectsProducerSpanIntoEveryEntry(t *testing.T) {
	recorder, tp := newGlobalRecorder(t)
	ctx, span := tp.Tracer("test").Start(context.Background(), "publish")
	defer span.End()

	var captured any
	client := fakeClient(&captured, &sqs.SendMessageBatchOutput{})
	in := &sqs.SendMessageBatchInput{
		QueueUrl: aws.String(queueURL),
		Entries: []types.SendMessageBatchRequestEntry{
			{Id: aws.String("1"), MessageBody: aws.String("a")},
			{Id: aws.String("2"), MessageBody: aws.String("b"), MessageAttributes: map[string]types.MessageAttributeValue{"tenant": stringAttr("acme")}},
		},
	}
	_, err := last9sqs.SendMessageBatch(ctx, client, in)
	require.NoError(t, err)

	send := testutil.RequireSpanByName(t, recorder.Ended(), "orders.fifo send")
	testutil.AssertSpanKind(t, send, trace.SpanKindProducer)
	testutil.AssertSpanAttribute(t, send, "messaging.operation.type", "send")
	testutil.AssertSpanAttributeInt(t, send, "messaging.batch.message_count", 2)
	assert.Equal(t, span.SpanContext().SpanID(), send.Parent().SpanID())

	sent := captured.(*sqs.SendMessageBatchInput)
	require.Len(t, sent.Entries, 2)
	for _, e := range sent.Entries {
		require.Contains(t, e.MessageAttributes, "traceparent", "entry %s", *e.Id)
		assert.Contains(t, *e.MessageAttributes["traceparent"].StringValue, send.SpanContext().SpanID().String())
	}
	assert.Equal(t, "acme", *sent.Entries[1].MessageAttributes["tenant"].StringValue)
	assert.Nil(t, in.Entries[0].MessageAttributes, "caller's entries must not be mutated")
}

func TestSendMessageBatch_PartialFailureMarksProducerSpanError(t *testing.T) {
	recorder, _ := newGlobalRecorder(t)

	var captured any
	client := fakeClient(&captured, &sqs.SendMessageBatchOutput{
		Successful: []types.SendMessageBatchResultEntry{{Id: aws.String("1"), MessageId: aws.String("m-1")}},
		Failed:     []types.BatchResultErrorEntry{{Id: aws.String("2"), Code: aws.String("InvalidParameterValue"), SenderFault: true}},
	})
	_, err := last9sqs.SendMessageBatch(context.Background(), client, &sqs.SendMessageBatchInput{
		QueueUrl: aws.String(queueURL),
		Entries: []types.SendMessageBatchRequestEntry{
			{Id: aws.String("1"), MessageBody: aws.String("a")},
			{Id: aws.String("2"), MessageBody: aws.String("b")},
		},
	})
	require.NoError(t, err, "SQS reports per-entry failures with a nil error")

	send := testutil.RequireSpanByName(t, recorder.Ended(), "orders.fifo send")
	testutil.AssertSpanError(t, send)
	assert.Equal(t, "1 of 2 messages failed", send.Status().Description)
}

func TestSendMessage_WithoutTracingSendsUnchanged(t *testing.T) {
	newRecorder(t)
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(noop.NewTracerProvider())
	t.Cleanup(func() { otel.SetTracerProvider(previous) })

	var captured any
	client := fakeClient(&captured, &sqs.SendMessageOutput{})
	_, err := last9sqs.SendMessage(context.Background(), client, &sqs.SendMessageInput{QueueUrl: aws.String(queueURL)})
	require.NoError(t, err)
	assert.Empty(t, captured.(*sqs.SendMessageInput).MessageAttributes)
}

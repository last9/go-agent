package sqs_test

import (
	"context"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sqs/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/baggage"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	last9sqs "github.com/last9/go-agent/integrations/sqs"
	"github.com/last9/go-agent/tests/testutil"
)

const queueURL = "https://sqs.us-east-1.amazonaws.com/123456789012/orders.fifo"

func newRecorder(t *testing.T) (*tracetest.SpanRecorder, *sdktrace.TracerProvider) {
	t.Helper()
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{}, propagation.Baggage{},
	))
	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	return recorder, tp
}

// messageFrom returns a message whose attributes carry the trace context of
// a producer span, as SendMessage would inject it.
func messageFrom(producerCtx context.Context, id string) types.Message {
	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(producerCtx, carrier)
	attrs := map[string]types.MessageAttributeValue{}
	for k, v := range carrier {
		attrs[k] = types.MessageAttributeValue{DataType: aws.String("String"), StringValue: aws.String(v)}
	}
	return types.Message{
		MessageId:         aws.String(id),
		MessageAttributes: attrs,
		Attributes:        map[string]string{"MessageGroupId": "group-1"},
	}
}

func TestProcessMessages_CreatesConsumerSpanWithAttributes(t *testing.T) {
	recorder, tp := newRecorder(t)
	msg := types.Message{MessageId: aws.String("m-1"), Attributes: map[string]string{"MessageGroupId": "group-1"}}

	var handlerSpan trace.SpanContext
	err := last9sqs.ProcessMessages(context.Background(), queueURL, []types.Message{msg},
		func(ctx context.Context, _ types.Message) error {
			handlerSpan = trace.SpanContextFromContext(ctx)
			return nil
		}, last9sqs.WithTracerProvider(tp))
	require.NoError(t, err)

	spans := recorder.Ended()
	require.Len(t, spans, 1)
	span := spans[0]
	assert.Equal(t, "orders.fifo process", span.Name())
	assert.Equal(t, trace.SpanKindConsumer, span.SpanKind())
	assert.Equal(t, span.SpanContext().SpanID(), handlerSpan.SpanID(), "handler ctx must carry the process span")
	testutil.AssertSpanAttribute(t, span, "messaging.system", "aws_sqs")
	testutil.AssertSpanAttribute(t, span, "messaging.destination.name", "orders.fifo")
	testutil.AssertSpanAttribute(t, span, "messaging.operation.type", "process")
	testutil.AssertSpanAttribute(t, span, "messaging.operation.name", "process")
	testutil.AssertSpanAttribute(t, span, "messaging.message.id", "m-1")
	testutil.AssertSpanAttribute(t, span, "messaging.aws.sqs.message_group_id", "group-1")
}

func TestProcessMessages_LinksToProducerByDefault(t *testing.T) {
	recorder, tp := newRecorder(t)
	producerCtx, producer := tp.Tracer("test").Start(context.Background(), "producer")
	producer.End()
	pollCtx, poll := tp.Tracer("test").Start(context.Background(), "poll")

	err := last9sqs.ProcessMessages(pollCtx, queueURL, []types.Message{messageFrom(producerCtx, "m-1")},
		func(context.Context, types.Message) error { return nil }, last9sqs.WithTracerProvider(tp))
	require.NoError(t, err)
	poll.End()

	process := testutil.RequireSpanByName(t, recorder.Ended(), "orders.fifo process")
	assert.Equal(t, poll.SpanContext().SpanID(), process.Parent().SpanID(), "poll loop ctx is the parent")
	require.Len(t, process.Links(), 1)
	assert.Equal(t, producer.SpanContext().TraceID(), process.Links()[0].SpanContext.TraceID())
	assert.Equal(t, producer.SpanContext().SpanID(), process.Links()[0].SpanContext.SpanID())
}

func TestProcessMessages_WithParentFromMessage(t *testing.T) {
	recorder, tp := newRecorder(t)
	producerCtx, producer := tp.Tracer("test").Start(context.Background(), "producer")
	producer.End()

	err := last9sqs.ProcessMessages(context.Background(), queueURL, []types.Message{messageFrom(producerCtx, "m-1")},
		func(context.Context, types.Message) error { return nil },
		last9sqs.WithTracerProvider(tp), last9sqs.WithParentFromMessage())
	require.NoError(t, err)

	process := testutil.RequireSpanByName(t, recorder.Ended(), "orders.fifo process")
	assert.Equal(t, producer.SpanContext().TraceID(), process.SpanContext().TraceID())
	assert.Equal(t, producer.SpanContext().SpanID(), process.Parent().SpanID())
	assert.Empty(t, process.Links())
}

func TestProcessMessages_PropagatesBaggageToHandler(t *testing.T) {
	tests := []struct {
		name string
		opts []last9sqs.Option
	}{
		{"link to producer", nil},
		{"parent from message", []last9sqs.Option{last9sqs.WithParentFromMessage()}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder, tp := newRecorder(t)
			member, err := baggage.NewMember("tenant", "acme")
			require.NoError(t, err)
			bag, err := baggage.New(member)
			require.NoError(t, err)
			producerCtx, producer := tp.Tracer("test").Start(baggage.ContextWithBaggage(context.Background(), bag), "producer")
			producer.End()
			pollCtx, poll := tp.Tracer("test").Start(context.Background(), "poll")

			var tenant string
			err = last9sqs.ProcessMessages(pollCtx, queueURL, []types.Message{messageFrom(producerCtx, "m-1")},
				func(ctx context.Context, _ types.Message) error {
					tenant = baggage.FromContext(ctx).Member("tenant").Value()
					return nil
				}, append(tt.opts, last9sqs.WithTracerProvider(tp))...)
			require.NoError(t, err)
			poll.End()

			assert.Equal(t, "acme", tenant)
			process := testutil.RequireSpanByName(t, recorder.Ended(), "orders.fifo process")
			wantParent := poll.SpanContext().SpanID()
			if len(tt.opts) > 0 {
				wantParent = producer.SpanContext().SpanID()
			}
			assert.Equal(t, wantParent, process.Parent().SpanID())
		})
	}
}

func TestProcessMessages_MessageWithoutTraceContextHasNoLink(t *testing.T) {
	recorder, tp := newRecorder(t)
	pollCtx, poll := tp.Tracer("test").Start(context.Background(), "poll")
	defer poll.End()

	err := last9sqs.ProcessMessages(pollCtx, queueURL, []types.Message{{MessageId: aws.String("m-1")}},
		func(context.Context, types.Message) error { return nil }, last9sqs.WithTracerProvider(tp))
	require.NoError(t, err)

	process := testutil.RequireSpanByName(t, recorder.Ended(), "orders.fifo process")
	assert.Empty(t, process.Links(), "the poll span must not be linked as the producer")
	assert.Equal(t, poll.SpanContext().SpanID(), process.Parent().SpanID())
}

func TestProcessMessages_HandlerErrorMarksSpanAndContinues(t *testing.T) {
	recorder, tp := newRecorder(t)
	errFirst := errors.New("first failed")
	errThird := errors.New("third failed")
	msgs := []types.Message{{MessageId: aws.String("1")}, {MessageId: aws.String("2")}, {MessageId: aws.String("3")}}

	var processed []string
	err := last9sqs.ProcessMessages(context.Background(), queueURL, msgs,
		func(_ context.Context, msg types.Message) error {
			processed = append(processed, *msg.MessageId)
			switch *msg.MessageId {
			case "1":
				return errFirst
			case "3":
				return errThird
			}
			return nil
		}, last9sqs.WithTracerProvider(tp))

	assert.ErrorIs(t, err, errFirst)
	assert.ErrorIs(t, err, errThird)
	assert.Equal(t, []string{"1", "2", "3"}, processed)

	spans := recorder.Ended()
	require.Len(t, spans, 3)
	assert.Equal(t, codes.Error, spans[0].Status().Code)
	assert.Equal(t, codes.Unset, spans[1].Status().Code)
	assert.Equal(t, codes.Error, spans[2].Status().Code)
	require.NotEmpty(t, spans[0].Events())
	assert.Equal(t, "exception", spans[0].Events()[0].Name)
}

func TestStartProcessSpan_QueueNameFromURL(t *testing.T) {
	tests := []struct {
		url  string
		want string
	}{
		{"https://sqs.us-east-1.amazonaws.com/123456789012/my-queue", "my-queue process"},
		{"https://sqs.us-east-1.amazonaws.com/123456789012/my-queue/", "my-queue process"},
		{"my-queue", "my-queue process"},
	}
	for _, tt := range tests {
		t.Run(tt.url, func(t *testing.T) {
			recorder, tp := newRecorder(t)
			_, span := last9sqs.StartProcessSpan(context.Background(), tt.url, types.Message{}, last9sqs.WithTracerProvider(tp))
			span.End()
			require.Len(t, recorder.Ended(), 1)
			assert.Equal(t, tt.want, recorder.Ended()[0].Name())
		})
	}
}

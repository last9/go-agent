// Command sqs-worker is a minimal SQS producer and worker instrumented with
// the Last9 agent. It sends one message, then polls the queue, processing
// each message inside a CONSUMER span and deleting it only on success.
//
//	SQS_QUEUE_URL=https://sqs.us-east-1.amazonaws.com/123456789012/orders \
//	AWS_REGION=us-east-1 go run ./examples/sqs-worker
//
// Credentials come from the SDK's default chain (environment, shared
// profile, IMDS, IRSA, ...). Set AWS_ENDPOINT_URL to point it at LocalStack.
package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/aws/aws-sdk-go-v2/service/sqs/types"
	agent "github.com/last9/go-agent"
	last9aws "github.com/last9/go-agent/integrations/aws"
	sqsagent "github.com/last9/go-agent/integrations/sqs"
)

func main() {
	if err := agent.Start(); err != nil {
		log.Fatalf("start agent: %v", err)
	}
	defer agent.Shutdown()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	queueURL := os.Getenv("SQS_QUEUE_URL")
	client, err := newClient(ctx)
	if err != nil {
		log.Fatalf("load AWS config: %v", err)
	}

	if _, err := sqsagent.SendMessage(ctx, client, &sqs.SendMessageInput{
		QueueUrl:    aws.String(queueURL),
		MessageBody: aws.String(`{"order_id": 42}`),
	}); err != nil {
		log.Fatalf("send: %v", err)
	}

	for ctx.Err() == nil {
		out, err := client.ReceiveMessage(ctx, &sqs.ReceiveMessageInput{
			QueueUrl:              aws.String(queueURL),
			MaxNumberOfMessages:   10,
			WaitTimeSeconds:       20,
			MessageAttributeNames: []string{"All"},
			// Needed for messaging.aws.sqs.message_group_id on FIFO queues.
			MessageSystemAttributeNames: []types.MessageSystemAttributeName{types.MessageSystemAttributeNameAll},
		})
		if err != nil {
			log.Printf("receive: %v", err)
			time.Sleep(time.Second)
			continue
		}

		err = sqsagent.ProcessMessages(ctx, queueURL, out.Messages, func(ctx context.Context, msg types.Message) error {
			// Calls made with ctx are children of the message's process span.
			log.Printf("processing %s: %s", aws.ToString(msg.MessageId), aws.ToString(msg.Body))
			_, err := client.DeleteMessage(ctx, &sqs.DeleteMessageInput{
				QueueUrl:      aws.String(queueURL),
				ReceiptHandle: msg.ReceiptHandle,
			})
			return err
		})
		if err != nil {
			log.Printf("process: %v", err)
		}
	}
}

// newClient builds an SQS client from the SDK's default config chain, which
// also honours AWS_ENDPOINT_URL, with otelaws tracing every API call.
func newClient(ctx context.Context) (*sqs.Client, error) {
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return nil, err
	}
	last9aws.InstrumentSDK(&cfg)
	return sqs.NewFromConfig(cfg), nil
}

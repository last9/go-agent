// Command sqs-worker is a minimal SQS producer and worker instrumented with
// the Last9 agent. It sends one message, then polls the queue, processing
// each message inside a CONSUMER span and deleting it only on success.
//
//	SQS_QUEUE_URL=https://sqs.us-east-1.amazonaws.com/123456789012/orders \
//	AWS_REGION=us-east-1 AWS_ACCESS_KEY_ID=... AWS_SECRET_ACCESS_KEY=... \
//	go run ./examples/sqs-worker
//
// Set AWS_ENDPOINT_URL to point it at LocalStack.
package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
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
	client := newClient()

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

// newClient builds an SQS client from AWS_* environment variables, with
// otelaws tracing every API call.
func newClient() *sqs.Client {
	cfg := aws.Config{
		Region: os.Getenv("AWS_REGION"),
		Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
			return aws.Credentials{
				AccessKeyID:     os.Getenv("AWS_ACCESS_KEY_ID"),
				SecretAccessKey: os.Getenv("AWS_SECRET_ACCESS_KEY"),
				SessionToken:    os.Getenv("AWS_SESSION_TOKEN"),
			}, nil
		}),
	}
	if endpoint := os.Getenv("AWS_ENDPOINT_URL"); endpoint != "" {
		cfg.BaseEndpoint = aws.String(endpoint)
	}
	last9aws.InstrumentSDK(&cfg)
	return sqs.NewFromConfig(cfg)
}

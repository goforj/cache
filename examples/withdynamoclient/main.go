//go:build ignore
// +build ignore

package main

import (
	"context"
	"fmt"
	"os"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"goforj.dev/cache/driver/dynamocache"
)

// main keeps this generated example executable so API drift fails during compilation.
func main() {
	// Example: inject an SDK client for DynamoDB Local.
	ctx := context.Background()
	client := dynamodb.New(dynamodb.Options{
		BaseEndpoint: aws.String("http://localhost:8000"),
		Region:       "us-east-1",
		Credentials:  credentials.NewStaticCredentialsProvider("local", "local", ""),
	})
	store, err := dynamocache.New(ctx, dynamocache.Config{Client: client})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(store.Driver()) // dynamodb
}

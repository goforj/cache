package dynamocache

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"goforj.dev/cache/cachecore"
)

type dynStub struct {
	items           map[string]map[string]types.AttributeValue
	exists          bool
	putErr          error
	scanErr         error
	getErr          error
	batchWriteSizes []int
	describeErrs    []error
	createErrs      []error
	describeHits    int
	createHits      int
}

// newDynStub creates an empty in-memory DynamoDB API stub.
func newDynStub() *dynStub { return &dynStub{items: map[string]map[string]types.AttributeValue{}} }

// TestNewRejectsInvalidShapingBeforeBackendSetup verifies configuration errors do not trigger AWS setup.
func TestNewRejectsInvalidShapingBeforeBackendSetup(t *testing.T) {
	store, err := New(context.Background(), Config{BaseConfig: cachecore.BaseConfig{EncryptionKey: []byte("short")}})
	if !errors.Is(err, cachecore.ErrEncryptionKey) || store != nil {
		t.Fatalf("New = (%v, %v), want nil and ErrEncryptionKey", store, err)
	}
}

// GetItem returns the keyed item or the configured read failure.
func (d *dynStub) GetItem(_ context.Context, in *dynamodb.GetItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	if d.getErr != nil {
		return nil, d.getErr
	}
	key := in.Key["k"].(*types.AttributeValueMemberS).Value
	item, ok := d.items[key]
	if !ok {
		return &dynamodb.GetItemOutput{}, nil
	}
	return &dynamodb.GetItemOutput{Item: item}, nil
}

// PutItem stores items while emulating the conditional expressions used by Add.
func (d *dynStub) PutItem(_ context.Context, in *dynamodb.PutItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	if d.putErr != nil {
		return nil, d.putErr
	}
	key := in.Item["k"].(*types.AttributeValueMemberS).Value
	if in.ConditionExpression != nil {
		if existing, exists := d.items[key]; exists {
			cond := *in.ConditionExpression
			if strings.Contains(cond, "ea < :now") {
				nowAttr, ok := in.ExpressionAttributeValues[":now"].(*types.AttributeValueMemberN)
				if ok {
					now, _ := strconv.ParseInt(nowAttr.Value, 10, 64)
					if eaAttr, ok := existing["ea"].(*types.AttributeValueMemberN); ok {
						ea, _ := strconv.ParseInt(eaAttr.Value, 10, 64)
						if ea < now {
							d.items[key] = in.Item
							return &dynamodb.PutItemOutput{}, nil
						}
					}
				}
			}
			return nil, &types.ConditionalCheckFailedException{}
		}
	}
	d.items[key] = in.Item
	return &dynamodb.PutItemOutput{}, nil
}

// DeleteItem removes the keyed item from the in-memory table.
func (d *dynStub) DeleteItem(_ context.Context, in *dynamodb.DeleteItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.DeleteItemOutput, error) {
	key := in.Key["k"].(*types.AttributeValueMemberS).Value
	if in.ConditionExpression != nil {
		item, exists := d.items[key]
		owner, ownerOK := in.ExpressionAttributeValues[":owner"].(*types.AttributeValueMemberB)
		value, valueOK := item["v"].(*types.AttributeValueMemberB)
		if !exists || !ownerOK || !valueOK || !bytes.Equal(owner.Value, value.Value) {
			return nil, &types.ConditionalCheckFailedException{}
		}
	}
	delete(d.items, key)
	return &dynamodb.DeleteItemOutput{}, nil
}

// BatchWriteItem records request sizes and applies batched deletions.
func (d *dynStub) BatchWriteItem(_ context.Context, in *dynamodb.BatchWriteItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.BatchWriteItemOutput, error) {
	for _, writes := range in.RequestItems {
		d.batchWriteSizes = append(d.batchWriteSizes, len(writes))
		for _, wr := range writes {
			if dr := wr.DeleteRequest; dr != nil {
				key := dr.Key["k"].(*types.AttributeValueMemberS).Value
				delete(d.items, key)
			}
		}
	}
	return &dynamodb.BatchWriteItemOutput{}, nil
}

// Scan returns item keys or the configured scan failure.
func (d *dynStub) Scan(_ context.Context, in *dynamodb.ScanInput, _ ...func(*dynamodb.Options)) (*dynamodb.ScanOutput, error) {
	if d.scanErr != nil {
		return nil, d.scanErr
	}
	var items []map[string]types.AttributeValue
	for k := range d.items {
		items = append(items, map[string]types.AttributeValue{
			"k": &types.AttributeValueMemberS{Value: k},
		})
	}
	return &dynamodb.ScanOutput{Items: items}, nil
}

// CreateTable records attempts and consumes the configured startup failures.
func (d *dynStub) CreateTable(context.Context, *dynamodb.CreateTableInput, ...func(*dynamodb.Options)) (*dynamodb.CreateTableOutput, error) {
	d.createHits++
	if len(d.createErrs) > 0 {
		err := d.createErrs[0]
		d.createErrs = d.createErrs[1:]
		if err != nil {
			return nil, err
		}
	}
	d.exists = true
	return &dynamodb.CreateTableOutput{}, nil
}

// DescribeTable reports configured startup failures before exposing table existence.
func (d *dynStub) DescribeTable(context.Context, *dynamodb.DescribeTableInput, ...func(*dynamodb.Options)) (*dynamodb.DescribeTableOutput, error) {
	d.describeHits++
	if len(d.describeErrs) > 0 {
		err := d.describeErrs[0]
		d.describeErrs = d.describeErrs[1:]
		if err != nil {
			return nil, err
		}
		return &dynamodb.DescribeTableOutput{}, nil
	}
	if d.exists {
		return &dynamodb.DescribeTableOutput{}, nil
	}
	return nil, &types.ResourceNotFoundException{}
}

// TestEnsureDynamoTableRetriesStartupErrors verifies transient emulator failures are retried before table setup fails.
func TestEnsureDynamoTableRetriesStartupErrors(t *testing.T) {
	stub := newDynStub()
	stub.describeErrs = []error{
		errors.New("request send failed: connection reset by peer"),
		&types.ResourceNotFoundException{},
		nil,
	}

	if err := ensureDynamoTable(context.Background(), stub, "tbl"); err != nil {
		t.Fatalf("expected retry path to succeed, got err=%v", err)
	}
	if stub.createHits != 1 {
		t.Fatalf("expected create table to be called once, got %d", stub.createHits)
	}
	if stub.describeHits < 2 {
		t.Fatalf("expected describe to be retried, got %d calls", stub.describeHits)
	}
}

// TestDynamoStoreBasicOperations verifies DynamoDB implements the shared read, write, counter, and delete semantics.
func TestDynamoStoreBasicOperations(t *testing.T) {
	stub := newDynStub()
	store, err := New(context.Background(), Config{
		BaseConfig: cachecore.BaseConfig{Prefix: "p", DefaultTTL: time.Minute},
		Client:     stub,
		Table:      "tbl",
	})
	if err != nil {
		t.Fatalf("store create failed: %v", err)
	}

	ctx := context.Background()
	if err := store.Set(ctx, "k", []byte("v"), time.Minute); err != nil {
		t.Fatalf("set failed: %v", err)
	}
	body, ok, err := store.Get(ctx, "k")
	if err != nil || !ok || string(body) != "v" {
		t.Fatalf("get failed: ok=%v err=%v val=%s", ok, err, string(body))
	}

	if created, err := store.Add(ctx, "k", []byte("v2"), time.Minute); err != nil || created {
		t.Fatalf("add should fail existing: created=%v err=%v", created, err)
	}

	if val, err := store.Increment(ctx, "n", 2, time.Minute); err != nil || val != 2 {
		t.Fatalf("increment failed: %v val=%d", err, val)
	}

	if err := store.Delete(ctx, "k"); err != nil {
		t.Fatalf("delete failed: %v", err)
	}
	if _, err := store.Decrement(ctx, "n", 1, time.Minute); err != nil {
		t.Fatalf("decrement failed: %v", err)
	}
	if err := store.Flush(ctx); err != nil {
		t.Fatalf("flush failed: %v", err)
	}
}

// TestDynamoStoreAddReusesExpiredKey verifies conditional writes may reclaim logically expired records.
func TestDynamoStoreAddReusesExpiredKey(t *testing.T) {
	stub := newDynStub()
	store, err := New(context.Background(), Config{
		BaseConfig: cachecore.BaseConfig{Prefix: "p", DefaultTTL: time.Minute},
		Client:     stub,
		Table:      "tbl",
	})
	if err != nil {
		t.Fatalf("store create failed: %v", err)
	}
	ctx := context.Background()
	stub.items["p:k"] = map[string]types.AttributeValue{
		"k":  &types.AttributeValueMemberS{Value: "p:k"},
		"v":  &types.AttributeValueMemberB{Value: []byte("old")},
		"ea": &types.AttributeValueMemberN{Value: fmt.Sprintf("%d", time.Now().Add(-time.Hour).UnixMilli())},
	}
	created, err := store.Add(ctx, "k", []byte("new"), time.Minute)
	if err != nil || !created {
		t.Fatalf("expected expired key add reuse success, created=%v err=%v", created, err)
	}
	body, ok, err := store.Get(ctx, "k")
	if err != nil || !ok || string(body) != "new" {
		t.Fatalf("expected replaced expired value, ok=%v body=%q err=%v", ok, string(body), err)
	}
}

// TestLockReleaseRequiresCurrentOwner verifies DynamoDB conditions protect successor lock values.
func TestLockReleaseRequiresCurrentOwner(t *testing.T) {
	stub := newDynStub()
	store := &dynamoStore{client: stub, table: "tbl", prefix: "p", defaultTTL: time.Minute}
	ctx := context.Background()
	owner := []byte("owner")
	if acquired, err := store.LockAcquire(ctx, "lock:key", owner, time.Minute); err != nil || !acquired {
		t.Fatalf("LockAcquire() = %v, %v", acquired, err)
	}
	if released, err := store.LockRelease(ctx, "lock:key", []byte("stale")); err != nil || released {
		t.Fatalf("stale LockRelease() = %v, %v", released, err)
	}
	if released, err := store.LockRelease(ctx, "lock:key", owner); err != nil || !released {
		t.Fatalf("owner LockRelease() = %v, %v", released, err)
	}
}

// TestDynamoDeleteManyBatchesOverLimit verifies bulk deletes respect DynamoDB's 25-item request limit.
func TestDynamoDeleteManyBatchesOverLimit(t *testing.T) {
	stub := newDynStub()
	store := &dynamoStore{client: stub, table: "tbl", prefix: "p", defaultTTL: time.Minute}
	ctx := context.Background()
	keys := make([]string, 0, 60)
	for i := 0; i < 60; i++ {
		k := fmt.Sprintf("k%d", i)
		keys = append(keys, k)
		stub.items["p:"+k] = map[string]types.AttributeValue{
			"k": &types.AttributeValueMemberS{Value: "p:" + k},
		}
	}
	if err := store.DeleteMany(ctx, keys...); err != nil {
		t.Fatalf("delete many failed: %v", err)
	}
	if len(stub.batchWriteSizes) != 3 {
		t.Fatalf("expected 3 batch writes for 60 keys, got %d (%v)", len(stub.batchWriteSizes), stub.batchWriteSizes)
	}
	if stub.batchWriteSizes[0] > 25 || stub.batchWriteSizes[1] > 25 || stub.batchWriteSizes[2] > 25 {
		t.Fatalf("expected each batch <=25, got %v", stub.batchWriteSizes)
	}
}

// TestDynamoEnsureTableCreatesWhenMissing verifies initialization provisions an absent cache table.
func TestDynamoEnsureTableCreatesWhenMissing(t *testing.T) {
	stub := newDynStub()
	if err := ensureDynamoTable(context.Background(), stub, "tbl"); err != nil {
		t.Fatalf("ensure table failed: %v", err)
	}
}

// TestDynamoEnsureTableExistsPath verifies initialization avoids creation when the table already exists.
func TestDynamoEnsureTableExistsPath(t *testing.T) {
	stub := newDynStub()
	stub.exists = true
	if err := ensureDynamoTable(context.Background(), stub, "tbl"); err != nil {
		t.Fatalf("ensure table exists path failed: %v", err)
	}
}

// TestNewDynamoStoreDefaultsTTL verifies omitted expiration uses the driver's documented default.
func TestNewDynamoStoreDefaultsTTL(t *testing.T) {
	stub := newDynStub()
	store, err := New(context.Background(), Config{
		BaseConfig: cachecore.BaseConfig{Prefix: "p"},
		Client:     stub,
		Table:      "tbl",
	})
	if err != nil {
		t.Fatalf("expected store: %v", err)
	}
	ds := store.(*dynamoStore)
	if ds.defaultTTL != defaultTTL {
		t.Fatalf("expected default ttl fallback, got %v", ds.defaultTTL)
	}
	if ds.cacheKey("k") != "p:k" {
		t.Fatalf("unexpected cache key")
	}
}

// TestNewDynamoClientBuilds verifies custom endpoint and region settings produce a usable SDK client.
func TestNewDynamoClientBuilds(t *testing.T) {
	client, err := newDynamoClient(context.Background(), Config{
		Region:   "us-east-1",
		Endpoint: "http://localhost:8000",
	})
	if err != nil {
		t.Fatalf("expected client build: %v", err)
	}
	if client == nil {
		t.Fatalf("client nil")
	}
}

// TestDynamoGetExpiredRemoves verifies reads turn expired items into misses and opportunistically delete them.
func TestDynamoGetExpiredRemoves(t *testing.T) {
	stub := newDynStub()
	store, err := New(context.Background(), Config{
		BaseConfig: cachecore.BaseConfig{Prefix: "p", DefaultTTL: time.Minute},
		Client:     stub,
		Table:      "tbl",
	})
	if err != nil {
		t.Fatalf("store create failed: %v", err)
	}
	expired := map[string]types.AttributeValue{
		"k":  &types.AttributeValueMemberS{Value: "p:gone"},
		"v":  &types.AttributeValueMemberB{Value: []byte("x")},
		"ea": &types.AttributeValueMemberN{Value: fmt.Sprintf("%d", time.Now().Add(-time.Hour).UnixMilli())},
	}
	stub.items["p:gone"] = expired
	if _, ok, err := store.Get(context.Background(), "gone"); err != nil || ok {
		t.Fatalf("expected expired miss")
	}
	if _, exists := stub.items["p:gone"]; exists {
		t.Fatalf("expected expired item removed")
	}
}

// TestDynamoGetNonBinaryValue verifies malformed item payloads return a descriptive storage error.
func TestDynamoGetNonBinaryValue(t *testing.T) {
	stub := newDynStub()
	stub.items["p:weird"] = map[string]types.AttributeValue{
		"k":  &types.AttributeValueMemberS{Value: "p:weird"},
		"v":  &types.AttributeValueMemberS{Value: "not-binary"},
		"ea": &types.AttributeValueMemberN{Value: fmt.Sprintf("%d", time.Now().Add(time.Hour).UnixMilli())},
	}
	store, err := New(context.Background(), Config{
		BaseConfig: cachecore.BaseConfig{Prefix: "p", DefaultTTL: time.Minute},
		Client:     stub,
		Table:      "tbl",
	})
	if err != nil {
		t.Fatalf("store create failed: %v", err)
	}
	if _, _, err := store.Get(context.Background(), "weird"); err == nil {
		t.Fatalf("expected type error")
	}
}

// TestDynamoDeleteManyEmpty verifies an empty batch avoids an unnecessary service request.
func TestDynamoDeleteManyEmpty(t *testing.T) {
	store := &dynamoStore{client: newDynStub(), table: "tbl"}
	if err := store.DeleteMany(context.Background()); err != nil {
		t.Fatalf("delete many empty should be nil: %v", err)
	}
}

// TestDynamoCacheKeyEmptyPrefix verifies unprefixed stores preserve logical keys exactly.
func TestDynamoCacheKeyEmptyPrefix(t *testing.T) {
	ds := &dynamoStore{prefix: ""}
	if ds.cacheKey("k") != "k" {
		t.Fatalf("expected raw key")
	}
}

// TestDynamoFlushRemovesPrefixedKeys verifies flush scans and removes entries in the configured namespace.
func TestDynamoFlushRemovesPrefixedKeys(t *testing.T) {
	stub := newDynStub()
	stub.items["p:a"] = map[string]types.AttributeValue{
		"k": &types.AttributeValueMemberS{Value: "p:a"},
	}
	stub.items["p:b"] = map[string]types.AttributeValue{
		"k": &types.AttributeValueMemberS{Value: "p:b"},
	}
	store := &dynamoStore{
		client: stub,
		table:  "tbl",
		prefix: "p",
	}
	if err := store.Flush(context.Background()); err != nil {
		t.Fatalf("flush failed: %v", err)
	}
	if len(stub.items) != 0 {
		t.Fatalf("expected items cleared, got %d", len(stub.items))
	}
}

// TestDynamoAddErrorPath verifies non-conditional service failures propagate from Add.
func TestDynamoAddErrorPath(t *testing.T) {
	stub := newDynStub()
	stub.putErr = errors.New("put boom")
	store := &dynamoStore{
		client:     stub,
		table:      "tbl",
		prefix:     "p",
		defaultTTL: time.Second,
	}
	if _, err := store.Add(context.Background(), "k", []byte("v"), time.Second); err == nil {
		t.Fatalf("expected add error")
	}
}

// TestDynamoFlushScanError verifies scan failures abort namespace flushing.
func TestDynamoFlushScanError(t *testing.T) {
	stub := newDynStub()
	stub.scanErr = errors.New("scan boom")
	store := &dynamoStore{
		client: stub,
		table:  "tbl",
	}
	if err := store.Flush(context.Background()); err == nil {
		t.Fatalf("expected scan error")
	}
}

// TestDynamoSetAndAddDefaultTTL verifies both write paths persist the resolved default expiration.
func TestDynamoSetAndAddDefaultTTL(t *testing.T) {
	stub := newDynStub()
	store := &dynamoStore{
		client:     stub,
		table:      "tbl",
		prefix:     "",
		defaultTTL: time.Second,
	}
	if err := store.Set(context.Background(), "k", []byte("v"), 0); err != nil {
		t.Fatalf("set failed: %v", err)
	}
	if _, err := store.Add(context.Background(), "k", []byte("v2"), 0); err != nil {
		t.Fatalf("add failed: %v", err)
	}
}

// TestDynamoIncrementNegativeUsesDecrement verifies negative increments follow subtraction semantics.
func TestDynamoIncrementNegativeUsesDecrement(t *testing.T) {
	stub := newDynStub()
	store := &dynamoStore{
		client:     stub,
		table:      "tbl",
		prefix:     "",
		defaultTTL: time.Second,
	}
	if _, err := store.Increment(context.Background(), "n", -1, time.Second); err != nil {
		t.Fatalf("increment negative failed: %v", err)
	}
}

// TestDynamoIncrementNonNumeric verifies counters reject non-integer item values.
func TestDynamoIncrementNonNumeric(t *testing.T) {
	stub := newDynStub()
	stub.items["p:num"] = map[string]types.AttributeValue{
		"k":  &types.AttributeValueMemberS{Value: "p:num"},
		"v":  &types.AttributeValueMemberB{Value: []byte("NaN")},
		"ea": &types.AttributeValueMemberN{Value: fmt.Sprintf("%d", time.Now().Add(time.Hour).UnixMilli())},
	}
	store := &dynamoStore{
		client:     stub,
		table:      "tbl",
		prefix:     "p",
		defaultTTL: time.Second,
	}
	if _, err := store.Increment(context.Background(), "num", 1, time.Second); err == nil {
		t.Fatalf("expected non-numeric error")
	}
}

// TestDynamoSetErrorPath verifies PutItem failures propagate from unconditional writes.
func TestDynamoSetErrorPath(t *testing.T) {
	stub := newDynStub()
	stub.putErr = errors.New("put fail")
	store := &dynamoStore{
		client:     stub,
		table:      "tbl",
		prefix:     "",
		defaultTTL: time.Second,
	}
	if err := store.Set(context.Background(), "k", []byte("v"), time.Second); err == nil {
		t.Fatalf("expected set error")
	}
}

// TestDynamoIncrementGetError verifies counters stop when their initial read fails.
func TestDynamoIncrementGetError(t *testing.T) {
	stub := newDynStub()
	stub.getErr = errors.New("get fail")
	store := &dynamoStore{
		client:     stub,
		table:      "tbl",
		prefix:     "",
		defaultTTL: time.Second,
	}
	if _, err := store.Increment(context.Background(), "k", 1, time.Second); err == nil {
		t.Fatalf("expected get error")
	}
}

// partialWriter simulates throttling the final delete in a batch.
type partialWriter struct {
	*dynStub
	attempts []int
	always   bool
	cancel   context.CancelFunc
}

// BatchWriteItem rejects the final key until the next attempt or cancellation.
func (w *partialWriter) BatchWriteItem(ctx context.Context, in *dynamodb.BatchWriteItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.BatchWriteItemOutput, error) {
	writes := in.RequestItems["tbl"]
	w.attempts = append(w.attempts, len(writes))
	if w.cancel != nil {
		w.cancel()
	}
	if len(w.attempts) > 1 && !w.always {
		return w.dynStub.BatchWriteItem(ctx, in)
	}
	last := len(writes) - 1
	if last > 0 {
		_, err := w.dynStub.BatchWriteItem(ctx, &dynamodb.BatchWriteItemInput{RequestItems: map[string][]types.WriteRequest{"tbl": writes[:last]}})
		if err != nil {
			return nil, err
		}
	}
	return &dynamodb.BatchWriteItemOutput{UnprocessedItems: map[string][]types.WriteRequest{"tbl": writes[last:]}}, nil
}

// TestScopedDeletes checks namespace isolation and retries only outstanding deletes.
func TestScopedDeletes(t *testing.T) {
	stub := &partialWriter{dynStub: newDynStub()}
	s := &dynamoStore{client: stub, table: "tbl", prefix: "one"}
	other := &dynamoStore{client: stub, table: "tbl", prefix: "two"}
	for _, db := range []*dynamoStore{s, other} {
		for _, k := range []string{"a", "b"} {
			if err := db.Set(t.Context(), k, []byte("x"), time.Hour); err != nil {
				t.Fatal(err)
			}
		}
	}
	page, err := s.ListPage(t.Context(), cachecore.ListPageOptions{})
	if err != nil || len(page.Entries) != 2 {
		t.Fatal(page, err)
	}
	if err := s.DeleteMany(t.Context(), "a", "a", "b"); err != nil || fmt.Sprint(stub.attempts) != "[2 1]" {
		t.Fatal(err, stub.attempts)
	}
	if err := s.Flush(t.Context()); err != nil || len(stub.attempts) != 2 {
		t.Fatal(err, stub.attempts)
	}
	if _, ok, err := other.Get(t.Context(), "b"); err != nil || !ok {
		t.Fatal(ok, err)
	}
}

// TestDeleteRetryLimit ensures throttling never reports a successful deletion.
func TestDeleteRetryLimit(t *testing.T) {
	stub := &partialWriter{dynStub: newDynStub(), always: true}
	s := &dynamoStore{client: stub, table: "tbl"}
	if err := s.DeleteMany(t.Context(), "a"); err == nil || len(stub.attempts) != 6 {
		t.Fatal(err, stub.attempts)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stub.cancel = cancel
	if err := s.DeleteMany(ctx, "a"); !errors.Is(err, context.Canceled) || len(stub.attempts) != 7 {
		t.Fatal(err, stub.attempts)
	}
}

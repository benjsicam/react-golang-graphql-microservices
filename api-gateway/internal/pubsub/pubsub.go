// Package pubsub carries subscription events between gateway replicas through Redis: a mutation on one replica
// publishes, and every replica delivers the event to its own subscribers.
//
// Events carry the trace context of the mutation that published them, so that each event a subscriber receives is a
// span (a consumer span) of the mutation's trace, from its arrival until the subscriber takes it: the trace shows who
// got the event, on which replica, and when. An event a subscriber's filter drops is marked so.
package pubsub

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"

	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/benjsicam/react-golang-graphql-microservices/internal/logging"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/telemetry"
)

// The topics of the subscriptions.
const (
	PostAdded    = "postAdded"
	CommentAdded = "commentAdded"
)

// channelPrefix prefixes the Redis channels of the topics.
const channelPrefix = "gateway:subscriptions:"

// How many events a slow subscriber may fall behind before it misses some.
const subscriberBuffer = 64

// PubSub publishes events to Redis and delivers those of every replica to the local subscribers, over one Redis
// connection.
type PubSub struct {
	redis  redis.UniversalClient
	logger *slog.Logger

	mu          sync.Mutex
	subscribers map[string]map[chan []byte]struct{}
	pubsub      *redis.PubSub
}

// New is a PubSub on a Redis client.
func New(client redis.UniversalClient, logger *slog.Logger) *PubSub {
	return &PubSub{redis: client, logger: logger, subscribers: map[string]map[chan []byte]struct{}{}}
}

// traceContextKey is the member of an event's JSON object that carries the trace context of its publisher (W3C
// traceparent, tracestate and baggage). Replicas that do not know it ignore it, as decoding ignores unknown members.
const traceContextKey = "_traceContext"

// Publish publishes an event to a topic, as a JSON object, in a producer span.
func (p *PubSub) Publish(ctx context.Context, topic string, event any) (err error) {
	ctx, span := telemetry.Tracer().Start(ctx, "send "+topic, trace.WithSpanKind(trace.SpanKindProducer),
		trace.WithAttributes(messagingAttributes(topic, semconv.MessagingOperationTypeSend)...))
	defer func() {
		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
		}

		span.End()
	}()

	data, err := encode(ctx, event)
	if err != nil {
		return err
	}

	return p.redis.Publish(ctx, channelPrefix+topic, data).Err()
}

// encode is the event as a JSON object, with the trace context of ctx when it has one.
func encode(ctx context.Context, event any) ([]byte, error) {
	data, err := json.Marshal(event)
	if err != nil {
		return nil, err
	}

	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)

	if len(carrier) == 0 || len(data) < 2 || data[0] != '{' {
		return data, nil
	}

	traceContext, err := json.Marshal(map[string]any{traceContextKey: carrier})
	if err != nil {
		return nil, err
	}

	// {"_traceContext":{...}} and {"id":...} make {"_traceContext":{...},"id":...}
	if string(data) == "{}" {
		return traceContext, nil
	}

	traceContext[len(traceContext)-1] = ','

	return append(traceContext, data[1:]...), nil
}

// decode decodes an event into event, and returns the context of the trace that published it, if any.
func decode(ctx context.Context, data []byte, event any) (context.Context, error) {
	if err := json.Unmarshal(data, event); err != nil {
		return ctx, err
	}

	var envelope struct {
		TraceContext propagation.MapCarrier `json:"_traceContext"`
	}

	if err := json.Unmarshal(data, &envelope); err != nil || len(envelope.TraceContext) == 0 {
		return ctx, nil //nolint:nilerr // an event without a trace context is still an event
	}

	return otel.GetTextMapPropagator().Extract(ctx, envelope.TraceContext), nil
}

func messagingAttributes(topic string, operation attribute.KeyValue) []attribute.KeyValue {
	return []attribute.KeyValue{
		semconv.MessagingSystemNameKey.String("redis"),
		semconv.MessagingDestinationName(channelPrefix + topic),
		operation,
	}
}

// Subscribe delivers the events of a topic, decoded, until ctx is done; then it closes the channel. keep filters the
// events.
func Subscribe[T any](ctx context.Context, p *PubSub, topic string, keep func(*T) bool) (<-chan *T, error) {
	raw, err := p.subscribe(ctx, topic)
	if err != nil {
		return nil, err
	}

	events := make(chan *T)

	go func() {
		defer close(events)
		defer p.unsubscribe(topic, raw)

		for {
			select {
			case <-ctx.Done():
				return
			case data := <-raw:
				event, span := receive(ctx, p.logger, topic, data, keep)
				if event == nil {
					span.End()

					continue
				}

				// The span lasts until the subscriber takes the event, so that a slow one shows
				select {
				case events <- event:
					span.End()
				case <-ctx.Done():
					span.End()

					return
				}
			}
		}
	}()

	return events, nil
}

// receive decodes an event, and returns it unless it is not to be delivered (nil), with its consumer span: a span of
// the publisher's trace that links to the subscription's own trace, for the caller to end once the event is
// delivered. An event the subscription's filter drops still has its span, marked messaging.event.filtered.
func receive[T any](ctx context.Context, logger *slog.Logger, topic string, data []byte, keep func(*T) bool) (*T, trace.Span) {
	event := new(T)

	// Decoded into a fresh context, so that the span's parent is the publisher's span, or none when the event does
	// not name one: never the subscription's
	publisher, err := decode(context.Background(), data, event)

	options := []trace.SpanStartOption{
		trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(messagingAttributes(topic, semconv.MessagingOperationTypeProcess)...),
	}

	if subscription := trace.SpanContextFromContext(ctx); subscription.IsValid() {
		options = append(options, trace.WithLinks(trace.Link{SpanContext: subscription}))
	}

	_, span := telemetry.Tracer().Start(publisher, "process "+topic, options...)

	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "event not decoded")
		logger.WarnContext(ctx, "Subscription event not decoded", "topic", topic, logging.Err(err))

		return nil, span
	}

	if keep != nil && !keep(event) {
		span.SetAttributes(attribute.Bool("messaging.event.filtered", true))

		return nil, span
	}

	return event, span
}

// Close stops listening to Redis.
func (p *PubSub) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.pubsub != nil {
		return p.pubsub.Close()
	}

	return nil
}

func (p *PubSub) subscribe(ctx context.Context, topic string) (chan []byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.pubsub == nil {
		p.pubsub = p.redis.Subscribe(context.WithoutCancel(ctx))
		go p.listen(p.pubsub)
	}

	if _, ok := p.subscribers[topic]; !ok {
		if err := p.pubsub.Subscribe(ctx, channelPrefix+topic); err != nil {
			return nil, err
		}

		p.subscribers[topic] = map[chan []byte]struct{}{}
	}

	channel := make(chan []byte, subscriberBuffer)
	p.subscribers[topic][channel] = struct{}{}

	return channel, nil
}

func (p *PubSub) unsubscribe(topic string, channel chan []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()

	delete(p.subscribers[topic], channel)
}

func (p *PubSub) listen(ps *redis.PubSub) {
	for message := range ps.Channel() {
		topic := message.Channel[len(channelPrefix):]

		p.mu.Lock()
		for channel := range p.subscribers[topic] {
			select {
			case channel <- []byte(message.Payload):
			default:
				p.logger.Warn("Subscriber too slow: event dropped", "topic", topic)
			}
		}
		p.mu.Unlock()
	}
}

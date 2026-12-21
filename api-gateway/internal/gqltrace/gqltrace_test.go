package gqltrace

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/transport"
	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

var schema = gqlparser.MustLoadSchema(&ast.Source{Input: `
	type Query { name: String! }
	type Mutation { fail: String! }
`})

// server runs operations on a schema whose fields have resolvers: Query.name answers, Mutation.fail fails.
func server(provider trace.TracerProvider) *handler.Server {
	srv := handler.New(&graphql.ExecutableSchemaMock{
		SchemaFunc: func() *ast.Schema { return schema },
		ComplexityFunc: func(context.Context, string, string, int, map[string]any) (int, bool) {
			return 1, true
		},
		ExecFunc: func(ctx context.Context) graphql.ResponseHandler {
			operation := graphql.GetOperationContext(ctx)
			object, field := "Query", "name"

			if operation.Operation.Operation == ast.Mutation {
				object, field = "Mutation", "fail"
			}

			// As the generated code does, the fields are resolved when the response is asked for
			done := false

			return func(ctx context.Context) *graphql.Response {
				if done {
					return nil
				}

				done = true

				return resolve(ctx, object, field)
			}
		},
	})
	srv.AddTransport(transport.POST{})
	srv.Use(Extension{TracerProvider: provider})

	return srv
}

func resolve(ctx context.Context, object, field string) *graphql.Response {
	ctx = graphql.WithFieldContext(ctx, &graphql.FieldContext{
		Object:     object,
		IsResolver: true,
		Field: graphql.CollectedField{Field: &ast.Field{
			Name: field, Alias: field, Definition: schema.Types[object].Fields.ForName(field),
		}},
	})

	_, err := graphql.GetOperationContext(ctx).ResolverMiddleware(ctx, func(context.Context) (any, error) {
		if field == "fail" {
			return nil, errors.New("backend unavailable")
		}

		return "test", nil
	})
	if err != nil {
		graphql.AddError(ctx, err)

		return &graphql.Response{Data: []byte(`null`)}
	}

	return &graphql.Response{Data: []byte(`{"name":"test"}`)}
}

func run(t *testing.T, query string) []sdktrace.ReadOnlySpan {
	t.Helper()

	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))

	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"query":`+query+`}`))
	r.Header.Set("Content-Type", "application/json")

	server(provider).ServeHTTP(httptest.NewRecorder(), r)

	return recorder.Ended()
}

func byName(spans []sdktrace.ReadOnlySpan) map[string]sdktrace.ReadOnlySpan {
	named := map[string]sdktrace.ReadOnlySpan{}
	for _, span := range spans {
		named[span.Name()] = span
	}

	return named
}

func TestQuery(t *testing.T) {
	spans := byName(run(t, `"query Greeting { name }"`))

	operation, ok := spans["query Greeting"]
	if !ok {
		t.Fatalf("no operation span in %v", spans)
	}

	attributes := map[string]string{}
	for _, attribute := range operation.Attributes() {
		attributes[string(attribute.Key)] = attribute.Value.String()
	}

	if attributes["graphql.operation.type"] != "query" || attributes["graphql.operation.name"] != "Greeting" {
		t.Errorf("operation attributes: %v", attributes)
	}

	// Over HTTP, without a server span above it (the router's), the operation is the root of the trace
	if operation.SpanKind() != trace.SpanKindServer {
		t.Errorf("operation kind: %v", operation.SpanKind())
	}

	field, ok := spans["Query.name"]
	if !ok {
		t.Fatalf("no field span in %v", spans)
	}

	if field.Parent().SpanID() != operation.SpanContext().SpanID() {
		t.Errorf("the field span is not the operation's child")
	}

	if operation.Status().Code == codes.Error {
		t.Errorf("operation status: %v", operation.Status())
	}
}

func TestAnonymousOperation(t *testing.T) {
	if _, ok := byName(run(t, `"{ name }"`))["query"]; !ok {
		t.Fatal("an operation without a name is named after its type")
	}
}

func TestErrors(t *testing.T) {
	spans := byName(run(t, `"mutation { fail }"`))

	if operation := spans["mutation"]; operation == nil || operation.Status().Code != codes.Error {
		t.Fatalf("the operation of a response with errors is an error: %v", spans)
	}

	if field := spans["Mutation.fail"]; field == nil || field.Status().Code != codes.Error {
		t.Fatalf("the failed field is an error: %v", spans)
	}

	// Error messages can quote variables: no span records one
	for _, span := range spans {
		if strings.Contains(span.Status().Description, "backend unavailable") {
			t.Errorf("%s: message in the status", span.Name())
		}

		for _, event := range span.Events() {
			for _, attribute := range event.Attributes {
				if strings.Contains(attribute.Value.String(), "backend unavailable") {
					t.Errorf("%s: message in an event", span.Name())
				}
			}
		}
	}
}

func TestParentSpan(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))

	ctx, parent := provider.Tracer("test").Start(context.Background(), "POST /")

	r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/", strings.NewReader(`{"query":"{ name }"}`))
	r.Header.Set("Content-Type", "application/json")
	server(provider).ServeHTTP(httptest.NewRecorder(), r)
	parent.End()

	operation := byName(recorder.Ended())["query"]
	if operation == nil || operation.Parent().SpanID() != parent.SpanContext().SpanID() || operation.SpanKind() != trace.SpanKindInternal {
		t.Fatalf("the operation is not an internal span under the request's: %v", operation)
	}
}

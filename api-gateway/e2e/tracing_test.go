//go:build e2e

package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

// jaegerURL is the Jaeger the stack exports its traces to (http://localhost:16686 in Docker Compose), or "" to skip
// the tracing tests.
func jaegerURL() string {
	return strings.TrimRight(os.Getenv("JAEGER_URL"), "/")
}

// otlpTraces is the part of Jaeger's API v3 answer (OTLP JSON) that the tests read.
type otlpTraces struct {
	Result struct {
		ResourceSpans []struct {
			Resource struct {
				Attributes []otlpAttribute `json:"attributes"`
			} `json:"resource"`
			ScopeSpans []struct {
				Spans []struct {
					TraceID      string          `json:"traceId"`
					SpanID       string          `json:"spanId"`
					ParentSpanID string          `json:"parentSpanId"`
					Name         string          `json:"name"`
					Attributes   []otlpAttribute `json:"attributes"`
				} `json:"spans"`
			} `json:"scopeSpans"`
		} `json:"resourceSpans"`
	} `json:"result"`
}

type otlpAttribute struct {
	Key   string `json:"key"`
	Value struct {
		StringValue string `json:"stringValue"`
	} `json:"value"`
}

type span struct {
	service, name, traceID, spanID, parentID, requestID string
}

func attribute(attributes []otlpAttribute, key string) string {
	for _, a := range attributes {
		if a.Key == key {
			return a.Value.StringValue
		}
	}

	return ""
}

// spansOf are the spans of the service's traces that started in the last minutes.
func spansOf(t *testing.T, service string) []span {
	t.Helper()

	query := url.Values{
		"query.service_name":   {service},
		"query.start_time_min": {time.Now().Add(-10 * time.Minute).UTC().Format(time.RFC3339)},
		"query.start_time_max": {time.Now().Add(time.Minute).UTC().Format(time.RFC3339)},
		"query.search_depth":   {"200"},
	}

	res, err := http.Get(jaegerURL() + "/api/v3/traces?" + query.Encode())
	if err != nil {
		t.Fatalf("Jaeger: %v", err)
	}
	defer res.Body.Close()

	var traces otlpTraces
	if res.StatusCode == http.StatusNotFound {
		return nil
	}

	if err := json.NewDecoder(res.Body).Decode(&traces); err != nil {
		t.Fatalf("Jaeger answered %d: %v", res.StatusCode, err)
	}

	var spans []span

	for _, resource := range traces.Result.ResourceSpans {
		name := attribute(resource.Resource.Attributes, "service.name")

		for _, scope := range resource.ScopeSpans {
			for _, s := range scope.Spans {
				spans = append(spans, span{name, s.Name, s.TraceID, s.SpanID, s.ParentSpanID, attribute(s.Attributes, "request.id")})
			}
		}
	}

	return spans
}

// A request's trace goes from the gateway through the microservice it calls: the gateway's server span is the root,
// and the microservice's span is a child of the gateway's call.
func TestTraceSpansTheServices(t *testing.T) {
	if jaegerURL() == "" {
		t.Skip("JAEGER_URL is not set")
	}

	requestID := fmt.Sprintf("e2e-trace-%d", time.Now().UnixNano())

	body, _ := json.Marshal(map[string]any{"query": "query TraceCheck { postCount }"})
	req, _ := http.NewRequest(http.MethodPost, gatewayURL()+"/", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Request-Id", requestID)
	// A client's traceparent does not choose the trace (see the gateway's TRUST_TRACE_CONTEXT)
	req.Header.Set("traceparent", "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01")

	if res := newClient(t).do(req); res.Status != http.StatusOK || len(res.Errors) > 0 {
		t.Fatalf("query failed (%d): %+v", res.Status, res.Errors)
	}

	// Spans are exported in batches: wait for them
	var trace []span

	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(time.Second) {
		trace = nil
		traceID := ""

		for _, s := range spansOf(t, "posts-svc") {
			if s.requestID == requestID {
				traceID = s.traceID
			}
		}

		for _, s := range spansOf(t, "api-gateway") {
			if traceID != "" && s.traceID == traceID {
				trace = append(trace, s)
			}
		}

		for _, s := range spansOf(t, "posts-svc") {
			if traceID != "" && s.traceID == traceID {
				trace = append(trace, s)
			}
		}

		if len(trace) > 0 && hasSpan(trace, "posts-svc", "post.PostsService/count") && hasSpan(trace, "api-gateway", "query TraceCheck") {
			break
		}
	}

	if len(trace) == 0 {
		t.Fatalf("no trace of request %s in Jaeger", requestID)
	}

	if trace[0].traceID == "0af7651916cd43dd8448eb211c80319c" {
		t.Errorf("the gateway continued the client's trace")
	}

	byID := map[string]span{}
	for _, s := range trace {
		byID[s.spanID] = s
	}

	for _, s := range trace {
		if s.service == "posts-svc" && s.name == "post.PostsService/count" {
			if parent, ok := byID[s.parentID]; !ok || parent.service != "api-gateway" {
				t.Errorf("posts-svc's span is not a child of the gateway's call: %+v", s)
			}
		}
	}

	for _, want := range [][2]string{{"api-gateway", "query TraceCheck"}, {"posts-svc", "post.PostsService/count"}} {
		if !hasSpan(trace, want[0], want[1]) {
			t.Errorf("no span %q of %s in the trace: %+v", want[1], want[0], trace)
		}
	}
}

func hasSpan(trace []span, service, name string) bool {
	for _, s := range trace {
		if s.service == service && s.name == name {
			return true
		}
	}

	return false
}

// Every service exports its spans.
func TestEveryServiceExportsSpans(t *testing.T) {
	if jaegerURL() == "" {
		t.Skip("JAEGER_URL is not set")
	}

	var services struct {
		Services []string `json:"services"`
	}

	res, err := http.Get(jaegerURL() + "/api/v3/services")
	if err != nil {
		t.Fatalf("Jaeger: %v", err)
	}
	defer res.Body.Close()

	if err := json.NewDecoder(res.Body).Decode(&services); err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{"api-gateway", "users-svc", "posts-svc", "comments-svc", "mailer-svc", "search-svc"} {
		found := false

		for _, service := range services.Services {
			found = found || service == want
		}

		if !found {
			t.Errorf("no spans from %s in Jaeger: %v", want, services.Services)
		}
	}
}

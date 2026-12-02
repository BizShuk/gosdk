package http

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestChainOrdersMiddlewaresOutermostFirst(t *testing.T) {
	var events []string
	record := func(name string) Middleware {
		return func(next http.RoundTripper) http.RoundTripper {
			return roundTripperFunc(func(req *http.Request) (*http.Response, error) {
				events = append(events, "req:"+name)
				resp, err := next.RoundTrip(req)
				events = append(events, "resp:"+name)
				return resp, err
			})
		}
	}

	base := roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		events = append(events, "base")
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader("ok")),
		}, nil
	})

	rt := Chain(base, record("first"), nil, record("second"))
	req, _ := http.NewRequest(http.MethodGet, "https://example.test/", nil)
	resp, err := rt.RoundTrip(req)
	if err != nil {
		t.Fatalf("RoundTrip error: %v", err)
	}
	_ = resp.Body.Close()

	want := []string{"req:first", "req:second", "base", "resp:second", "resp:first"}
	if strings.Join(events, ",") != strings.Join(want, ",") {
		t.Fatalf("events = %v, want %v", events, want)
	}
}

func TestChainFallsBackToDefaultTransportWhenBaseNil(t *testing.T) {
	rt := Chain(nil)
	if rt != http.DefaultTransport {
		t.Fatalf("Chain(nil) = %v, want http.DefaultTransport", rt)
	}
}

func TestNewClientAppliesOptions(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-From-MW") != "yes" {
			t.Fatalf("missing middleware header")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	addHeader := func(next http.RoundTripper) http.RoundTripper {
		return roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			clone := req.Clone(req.Context())
			clone.Header.Set("X-From-MW", "yes")
			return next.RoundTrip(clone)
		})
	}

	client := NewClient(
		WithClientTimeout(5*time.Second),
		WithCookieJar(nil),
		WithMiddlewares(addHeader),
	)
	if client.Timeout != 5*time.Second {
		t.Fatalf("Timeout = %v, want 5s", client.Timeout)
	}
	if client.Jar == nil {
		t.Fatal("expected non-nil CookieJar")
	}

	resp, err := client.Get(server.URL)
	if err != nil {
		t.Fatalf("Get error: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", resp.StatusCode)
	}
}

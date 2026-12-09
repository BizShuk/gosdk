package metric

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestLLMTokenUsageConvertToMetric(t *testing.T) {
	ts := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	u := LLMTokenUsage{
		Service:          "vidnote",
		Provider:         "minimax",
		Model:            "MiniMax-M2.5",
		Operation:        "consolidate",
		InputTokens:      1200,
		OutputTokens:     300,
		CacheReadTokens:  150,
		CacheWriteTokens: 80,
		CostUSD:          0.0125,
		Tags: map[string]string{
			"prompt_version": "v6",
			"service":        "should-not-override",
			"empty":          "",
		},
		Time: ts,
	}

	got := u.ConvertToMetric()
	if len(got) != 5 {
		t.Fatalf("len(ConvertToMetric()) = %d, want 5", len(got))
	}

	check := func(idx int, name string, wantVal any, tokenType string) {
		t.Helper()
		m := got[idx]
		if m.Name != name {
			t.Errorf("[%d] Name = %q, want %q", idx, m.Name, name)
		}
		if m.Value != wantVal {
			t.Errorf("[%d] Value = %v, want %v", idx, m.Value, wantVal)
		}
		if !m.Time.Equal(ts) {
			t.Errorf("[%d] Time = %v, want %v", idx, m.Time, ts)
		}
		if m.Tags["service"] != "vidnote" {
			t.Errorf("[%d] service tag = %q, want %q", idx, m.Tags["service"], "vidnote")
		}
		if m.Tags["provider"] != "minimax" || m.Tags["model"] != "MiniMax-M2.5" || m.Tags["operation"] != "consolidate" {
			t.Errorf("[%d] unexpected core tags: %v", idx, m.Tags)
		}
		if m.Tags["prompt_version"] != "v6" {
			t.Errorf("[%d] prompt_version = %q, want v6", idx, m.Tags["prompt_version"])
		}
		if _, ok := m.Tags["empty"]; ok {
			t.Errorf("[%d] empty tag value should be omitted", idx)
		}
		if tokenType != "" && m.Tags["token_type"] != tokenType {
			t.Errorf("[%d] token_type = %q, want %q", idx, m.Tags["token_type"], tokenType)
		}
		if tokenType == "" {
			if _, ok := m.Tags["token_type"]; ok {
				t.Errorf("[%d] cost metric should not have token_type tag", idx)
			}
		}
	}

	check(0, MetricLLMTokens, int64(1200), TokenTypeInput)
	check(1, MetricLLMTokens, int64(300), TokenTypeOutput)
	check(2, MetricLLMTokens, int64(150), TokenTypeCacheRead)
	check(3, MetricLLMTokens, int64(80), TokenTypeCacheWrite)
	check(4, MetricLLMCostUSD, float64(0.0125), "")
}

func TestLLMTokenUsageEmptyOrNoService(t *testing.T) {
	if got := (LLMTokenUsage{InputTokens: 100}).ConvertToMetric(); len(got) != 0 {
		t.Fatalf("missing Service should return nil, got %d metrics", len(got))
	}
	if got := (LLMTokenUsage{Service: "stts"}).ConvertToMetric(); len(got) != 0 {
		t.Fatalf("zero tokens and cost should return nil, got %d metrics", len(got))
	}
}

func TestSendLLMTokenUsage(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	svc := NewMetricService(srv.URL)
	err := svc.SendLLMTokenUsage(context.Background(), LLMTokenUsage{
		Service:      "stts",
		Provider:     "minimax",
		Model:        "MiniMax-M3.1-Flash",
		Operation:    "translate",
		InputTokens:  420,
		OutputTokens: 180,
		Tags:         map[string]string{"endpoint": "/v1/messages"},
	})
	if err != nil {
		t.Fatalf("SendLLMTokenUsage() error = %v", err)
	}
	if hits != 1 {
		t.Fatalf("expected 1 remote-write request, got %d", hits)
	}
}

package metric

import (
	"context"
	"maps"
	"time"
)

const (
	// MetricLLMTokens records per-call LLM token usage partitioned by token_type
	// ("input", "output", "cache_read", "cache_write") and standard labels ("service", "provider",
	// "model", "operation").
	MetricLLMTokens = "llm_tokens"

	// MetricLLMCostUSD records per-call LLM spend in USD when CostUSD > 0.
	MetricLLMCostUSD = "llm_cost_usd"

	// MetricLLMRequests records per-call LLM request outcomes (value 1)
	// partitioned by status ("success", "failure", "timeout").
	MetricLLMRequests = "llm_requests"

	TokenTypeInput      = "input"
	TokenTypeOutput     = "output"
	TokenTypeCacheRead  = "cache_read"
	TokenTypeCacheWrite = "cache_write"
)

// LLMTokenUsage captures token consumption from a single LLM call.
// It is shared across LLM-backed services (such as vidnote and stts) and
// implements IMetric so callers can push via metric.Send or MetricService.
type LLMTokenUsage struct {
	// Service is the required workspace service name (compose service / Grafana
	// folder name, e.g. "vidnote", "stts").
	Service string

	// Host is the optional short hostname when a service runs on multiple hosts.
	Host string

	// Provider is the upstream model provider (e.g. "minimax", "openai", "anthropic").
	Provider string

	// Model is the model identifier (e.g. "MiniMax-M2.5", "MiniMax-M3.1-Flash").
	Model string

	// Operation identifies the business action (e.g. "consolidate", "observe",
	// "backfill_terms", "chat", "translate").
	Operation string

	// The four token counts are disjoint and sum to the call total.
	// InputTokens excludes cache reads and cache writes: callers whose provider
	// reports input including cached tokens (OpenAI prompt_tokens, agentsdk
	// Usage.InputTokens) must subtract them first.
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64

	// CostUSD is optional; when > 0 an additional llm_cost_usd sample is emitted.
	CostUSD float64

	// Status is optional ("success", "failure", "timeout"); when non-empty an
	// llm_requests sample with value 1 is emitted.
	Status string

	// Tags holds optional low-cardinality extra labels (e.g. "prompt_version",
	// "endpoint"). Core labels (service, provider, model, operation, token_type)
	// take precedence and are never overwritten by Tags.
	Tags map[string]string

	// Time is the sample timestamp; defaults to time.Now() when zero.
	Time time.Time
}

// baseTags builds the common label map for this usage event.
func (u LLMTokenUsage) baseTags() map[string]string {
	tags := make(map[string]string, len(u.Tags)+4)
	for k, v := range u.Tags {
		if k == "" || v == "" {
			continue
		}
		tags[k] = v
	}
	if u.Service != "" {
		tags["service"] = u.Service
	}
	if u.Host != "" {
		tags["host"] = u.Host
	}
	if u.Provider != "" {
		tags["provider"] = u.Provider
	}
	if u.Model != "" {
		tags["model"] = u.Model
	}
	if u.Operation != "" {
		tags["operation"] = u.Operation
	}
	return tags
}

// ConvertToMetric expands the usage record into remote-write Metric samples.
// Returns nil when Service is empty or no positive token/cost values are set.
func (u LLMTokenUsage) ConvertToMetric() []Metric {
	if u.Service == "" {
		return nil
	}

	ts := u.Time
	if ts.IsZero() {
		ts = time.Now()
	}

	base := u.baseTags()
	var out []Metric

	appendToken := func(tokenType string, count int64) {
		if count <= 0 {
			return
		}
		tags := maps.Clone(base)
		tags["token_type"] = tokenType
		out = append(out, Metric{
			Name:  MetricLLMTokens,
			Time:  ts,
			Value: count,
			Tags:  tags,
		})
	}

	appendToken(TokenTypeInput, u.InputTokens)
	appendToken(TokenTypeOutput, u.OutputTokens)
	appendToken(TokenTypeCacheRead, u.CacheReadTokens)
	appendToken(TokenTypeCacheWrite, u.CacheWriteTokens)

	if u.CostUSD > 0 {
		out = append(out, Metric{
			Name:  MetricLLMCostUSD,
			Time:  ts,
			Value: u.CostUSD,
			Tags:  maps.Clone(base),
		})
	}

	if u.Status != "" {
		reqTags := maps.Clone(base)
		reqTags["status"] = u.Status
		out = append(out, Metric{
			Name:  MetricLLMRequests,
			Time:  ts,
			Value: 1,
			Tags:  reqTags,
		})
	}

	return out
}

// SendLLMTokenUsage pushes one LLMTokenUsage event to the remote-write backend.
func (s *MetricService) SendLLMTokenUsage(ctx context.Context, u LLMTokenUsage) error {
	metrics := u.ConvertToMetric()
	if len(metrics) == 0 {
		return nil
	}
	return s.SendMultiContext(ctx, metrics)
}

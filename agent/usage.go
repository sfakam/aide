package agent

import (
	"log/slog"
	"time"

	"github.com/sfathall/aide/store"
)

// recordUsage saves one call's cost for the dashboard. A failure is logged and
// never fails the agent's request.
func (s *Server) recordUsage(agentID string, at time.Time, r *InferResult) {
	e := store.UsageEvent{
		At: at, Source: "agent", Name: agentID, CostUSD: r.Usage.CostUSD,
		DurationMs: r.Usage.DurationMs, IsError: r.IsError,
		InputTokens: r.InputTokens, OutputTokens: r.OutputTokens,
	}
	if len(r.Usage.Models) > 0 {
		e.InputTokens, e.OutputTokens = 0, 0
		top := -1.0
		for name, m := range r.Usage.Models {
			e.InputTokens += m.InputTokens
			e.OutputTokens += m.OutputTokens
			e.CacheReadTokens += m.CacheReadInputTokens
			e.CacheWriteTokens += m.CacheCreationInputTokens
			if m.CostUSD > top {
				top, e.Model = m.CostUSD, name
			}
		}
	}
	if err := s.db.RecordUsage(e); err != nil {
		slog.Error("failed to record usage", "agent", agentID, "err", err)
	}
}

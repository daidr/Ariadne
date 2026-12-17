package core

import (
	"context"
	"database/sql"
	"slices"
	"strconv"
	"time"
)

// Bounds are local calendar boundaries computed by the browser (inclusive
// starts and one exclusive end). A selected bucket narrows the breakdown only.
type UsageQuery struct {
	Bounds                                         []int64
	Selected                                       *int32
	ProjectID, ConversationID, Group, Metric, Tool string
	Model                                          *string
	Through                                        int64
}

type UsageTrace struct {
	ProjectID, ConversationID, Key string
	Title, Tool                    string
	From, Before                   int64
}

type UsageStats struct {
	Input, Output, Cached, CacheWrite, Reasoning          int64
	USD, CNY                                              float64
	USDCount, CNYCount, Count, MissingUsage, MissingCache int64
	PartialUsage                                          int64
	Compactions, Retries, Errors                          int64
	FailedAttempts, FailedTurns                           int64
	CompactTokens                                         int64
	CompactUSD, CompactCNY                                float64
	CompactUnpriced                                       int64
	Samples, LongestMS                                    int64
	MedianMS                                              float64
	Trace                                                 *UsageTrace
}

type UsageGroup struct {
	Key, ProjectID, Title, Model           string
	MultipleModels                         bool
	At, Turn, PeakCompactions, PeakRetries int64
	Stats                                  UsageStats
}

type UsageReport struct {
	Through int64
	Models  []string
	Summary UsageStats
	Buckets []UsageStats
	Groups  []UsageGroup
}

type usageSample struct {
	project, conversation, title, kind, model, tool, key, currency string
	at, turnSeq, turnNumber, before                                int64
	input, output, cached, write, reasoning, ms                    sql.NullInt64
	failed, missingCache, partialUsage                             bool
	amount                                                         sql.NullFloat64
}

type usageAccumulator struct {
	UsageGroup
	times      []int64
	firstRetry string
	hasModel   bool
}

func (a *usageAccumulator) add(s *usageSample, timing bool) {
	v := &a.Stats
	if s.kind != "retry" && s.kind != "turn_failed" {
		if a.hasModel && a.Model != s.model {
			a.MultipleModels = true
		}
		if !a.hasModel || a.Model == "" {
			a.Model = s.model
		}
		a.hasModel = true
		if s.kind != "attempt_failed" {
			v.Count++
		}
	}
	if a.At == 0 || s.at < a.At {
		a.At = s.at
	}
	switch s.kind {
	case "retry":
		v.Retries++
		if v.Retries == 1 {
			a.firstRetry = s.key
		}
	case "turn_failed":
		v.FailedTurns++
	case "attempt_failed":
		v.FailedAttempts++
	case "tool":
		if s.failed {
			v.Errors++
		}
	default:
		v.Input += s.input.Int64
		v.Output += s.output.Int64
		v.Cached += s.cached.Int64
		v.CacheWrite += s.write.Int64
		v.Reasoning += s.reasoning.Int64
		if !s.input.Valid && !s.output.Valid {
			v.MissingUsage++
		} else if s.partialUsage || !s.input.Valid || !s.output.Valid {
			v.PartialUsage++
		}
		if s.missingCache || !s.input.Valid || s.input.Int64 > 0 && !s.cached.Valid || s.cached.Int64+s.write.Int64 > s.input.Int64 {
			v.MissingCache++
		}
		usd, cny := s.currency == "USD" && s.amount.Valid, s.currency == "CNY" && s.amount.Valid
		if usd {
			v.USD += s.amount.Float64
			v.USDCount++
		}
		if cny {
			v.CNY += s.amount.Float64
			v.CNYCount++
		}
		if s.kind == "summary" {
			v.Compactions++
			v.CompactTokens += s.input.Int64 + s.output.Int64
			switch {
			case usd:
				v.CompactUSD += s.amount.Float64
			case cny:
				v.CompactCNY += s.amount.Float64
			default:
				v.CompactUnpriced++
			}
		}
	}
	// Time views focus the longest measured call, consumption focuses the first
	// compaction. If the event has no row, its turn is still a valid fallback.
	focus := v.Trace == nil || !timing && (s.kind == "summary" && v.Compactions == 1 || s.kind == "retry" && v.Compactions == 0 && v.Retries == 1)
	if timing && s.ms.Valid {
		a.times = append(a.times, s.ms.Int64)
		if len(a.times) == 1 || s.ms.Int64 > v.LongestMS {
			focus = true
			v.LongestMS = s.ms.Int64
		}
	}
	if focus {
		v.Trace = &UsageTrace{ProjectID: s.project, ConversationID: s.conversation, Title: s.title, Tool: s.tool, Key: s.key, From: s.turnSeq, Before: s.before}
	}
}

func (a *usageAccumulator) finish() UsageGroup {
	if a.Stats.Trace != nil && a.Stats.Trace.From == 0 {
		a.Stats.Trace = nil
	}
	// If only retries reached the turn's warning threshold, take the user to
	// the first retry rather than an unrelated one-off compaction.
	if a.Turn > 0 && a.Stats.Trace != nil && a.Stats.Retries >= 3 && a.Stats.Compactions < 3 {
		a.Stats.Trace.Key = a.firstRetry
	}
	n := len(a.times)
	if n != 0 {
		slices.Sort(a.times)
		a.Stats.Samples = int64(n)
		a.Stats.MedianMS = (float64(a.times[n/2]) + float64(a.times[(n-1)/2])) / 2
	}
	return a.UsageGroup
}

func (q UsageQuery) validate() error {
	n := len(q.Bounds)
	if n < 2 || n > 33 || q.Bounds[0] < 0 || q.Bounds[n-1] > maxSafeInteger || q.Bounds[n-1]-q.Bounds[0] > (32*24*time.Hour).Milliseconds() || q.Through < 0 || q.Through >= maxSafeInteger {
		return badInput("usage range")
	}
	for i := 1; i < n; i++ {
		if q.Bounds[i] <= q.Bounds[i-1] {
			return badInput("usage bounds")
		}
	}
	if q.Selected != nil && (*q.Selected < 0 || int(*q.Selected) >= n-1) {
		return badInput("usage bucket")
	}
	if q.Metric != "" && q.Metric != "tools" && q.Metric != "latency" || q.Tool != "" && q.Metric != "tools" {
		return badInput("usage metric")
	}
	switch q.Group {
	case "conversation", "project", "model":
	case "turn":
		if q.ConversationID == "" {
			return badInput("usage conversation")
		}
	case "tool":
		if q.Metric != "tools" {
			return badInput("usage tools")
		}
	default:
		return badInput("usage group")
	}
	return nil
}

func (q UsageQuery) query(through int64) (string, []any) {
	query := `SELECT a.project_id,a.conversation_id,coalesce(t.title,''),a.at,a.kind,a.model,
 coalesce(a.turn_seq,0),coalesce(u.ordinal,0),min(coalesce(u.end_seq,?1),?1)+1,
 a.input,a.output,a.cached,a.cache_write,a.reasoning,coalesce(a.currency,''),a.amount,
 a.duration_ms,a.missing_cache,a.partial_usage,coalesce(a.tool,''),coalesce(a.failed,0),coalesce(a.trace_key,'')
 FROM usage_activity a LEFT JOIN threads t ON t.id=a.conversation_id AND t.project_id=a.project_id
 LEFT JOIN usage_turns u ON u.seq=a.turn_seq WHERE a.seq<=?1 AND a.at>=?2 AND a.at<?3`
	args := []any{through, q.Bounds[0], q.Bounds[len(q.Bounds)-1]}
	if q.ProjectID != "" {
		query += " AND a.project_id=?"
		args = append(args, q.ProjectID)
	}
	if q.ConversationID != "" {
		query += " AND a.conversation_id=?"
		args = append(args, q.ConversationID)
	}
	switch q.Metric {
	case "tools":
		query += " AND a.kind='tool'"
	case "latency":
		query += " AND a.kind IN ('step','summary','research')"
	default:
		query += " AND a.kind!='tool'"
	}
	if q.Tool != "" {
		query += " AND a.tool=?"
		args = append(args, q.Tool)
	}
	return query, args
}

func (reader Reader) GetUsage(ctx context.Context, q UsageQuery) (report UsageReport, err error) {
	if err = q.validate(); err != nil {
		return
	}
	var total usageAccumulator
	buckets := make([]usageAccumulator, len(q.Bounds)-1)
	groups := map[string]*usageAccumulator{}
	models := map[string]bool{}
	type peaks struct{ compactions, retries int64 }
	perTurn := map[int64]peaks{}
	timing := q.Metric != ""
	err = reader.snapshot(ctx, func(tx *sql.Tx) error {
		report.Through = q.Through
		if report.Through == 0 {
			// Include the turn.finished event after the last measured call, so the
			// bounded trace doesn't mislabel a finished turn as running.
			if err := tx.QueryRowContext(ctx, "SELECT coalesce(max(seq),0) FROM events").Scan(&report.Through); err != nil {
				return err
			}
		}
		query, args := q.query(report.Through)
		rows, err := tx.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		var s usageSample
		for rows.Next() {
			if err := rows.Scan(&s.project, &s.conversation, &s.title, &s.at, &s.kind, &s.model, &s.turnSeq, &s.turnNumber, &s.before,
				&s.input, &s.output, &s.cached, &s.write, &s.reasoning, &s.currency, &s.amount,
				&s.ms, &s.missingCache, &s.partialUsage, &s.tool, &s.failed, &s.key); err != nil {
				return err
			}
			unassigned := s.kind == "retry" || s.kind == "turn_failed"
			if !unassigned {
				models[s.model] = true
			}
			if q.Model != nil && (*q.Model != s.model || unassigned) {
				continue
			}
			// The bucket containing an exact boundary starts at that boundary.
			index, _ := slices.BinarySearch(q.Bounds, s.at+1)
			index--
			buckets[index].add(&s, timing)
			if q.Selected != nil && int(*q.Selected) != index {
				continue
			}
			total.add(&s, timing)
			key := s.conversation
			switch q.Group {
			case "project":
				key = s.project
			case "model":
				// An unassigned retry isn't a request to an unknown model.
				if unassigned {
					continue
				}
				key = s.model
			case "tool":
				key = s.tool
			case "turn":
				key = strconv.FormatInt(s.turnSeq, 10)
			}
			group := groups[key]
			if group == nil {
				group = &usageAccumulator{}
				group.Key = key
				if q.Group == "conversation" || q.Group == "turn" {
					group.ProjectID = s.project
					group.Title = s.title
				}
				if q.Group == "turn" {
					group.Turn = s.turnNumber
				}
				groups[key] = group
			}
			group.add(&s, timing)
			if q.Group == "conversation" && s.turnSeq != 0 && (s.kind == "summary" || s.kind == "retry") {
				peak := perTurn[s.turnSeq]
				if s.kind == "summary" {
					peak.compactions++
				} else {
					peak.retries++
				}
				perTurn[s.turnSeq] = peak
				group.PeakCompactions = max(group.PeakCompactions, peak.compactions)
				group.PeakRetries = max(group.PeakRetries, peak.retries)
			}
		}
		return rows.Err()
	})
	if err != nil {
		return
	}
	for k := range models {
		report.Models = append(report.Models, k)
	}
	slices.Sort(report.Models)
	report.Summary = total.finish().Stats
	for i := range buckets {
		report.Buckets = append(report.Buckets, buckets[i].finish().Stats)
	}
	for _, a := range groups {
		report.Groups = append(report.Groups, a.finish())
	}
	slices.SortFunc(report.Groups, func(a, b UsageGroup) int {
		if a.Key < b.Key {
			return -1
		}
		if a.Key > b.Key {
			return 1
		}
		return 0
	})
	return
}

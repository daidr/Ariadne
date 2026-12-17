package server

import (
	"context"

	"connectrpc.com/connect"

	"github.com/daidr/Ariadne/internal/core"
	ariadnev1 "github.com/daidr/Ariadne/internal/gen/proto/ariadne/v1"
)

func (s *projectService) GetUsage(ctx context.Context, req *connect.Request[ariadnev1.GetUsageRequest]) (*connect.Response[ariadnev1.GetUsageResponse], error) {
	m := req.Msg
	report, err := s.api.options.Repository.GetUsage(ctx, core.UsageQuery{
		Bounds: m.Bounds, Selected: m.Selected, Through: m.Through,
		ProjectID: m.ProjectId, Model: m.Model, ConversationID: m.ConversationId,
		Tool: m.Tool, Group: m.Group, Metric: m.Metric,
	})
	if err != nil {
		return nil, err
	}
	out := &ariadnev1.GetUsageResponse{Through: report.Through, Models: report.Models, Summary: toProtoUsageStats(report.Summary)}
	for _, bucket := range report.Buckets {
		out.Buckets = append(out.Buckets, toProtoUsageStats(bucket))
	}
	for _, row := range report.Groups {
		out.Groups = append(out.Groups, &ariadnev1.UsageGroup{
			Key: row.Key, ProjectId: row.ProjectID, Title: row.Title, Model: row.Model, MultipleModels: row.MultipleModels,
			At: row.At, Turn: row.Turn, PeakCompactions: row.PeakCompactions, PeakRetries: row.PeakRetries, Stats: toProtoUsageStats(row.Stats),
		})
	}
	return connect.NewResponse(out), nil
}

func toProtoUsageStats(v core.UsageStats) *ariadnev1.UsageStats {
	stats := &ariadnev1.UsageStats{Input: v.Input, Output: v.Output, Cached: v.Cached, CacheWrite: v.CacheWrite, Reasoning: v.Reasoning,
		Usd: v.USD, Cny: v.CNY, UsdCount: v.USDCount, CnyCount: v.CNYCount, Count: v.Count, MissingUsage: v.MissingUsage, PartialUsage: v.PartialUsage, MissingCache: v.MissingCache,
		Compactions: v.Compactions, Retries: v.Retries, Errors: v.Errors, FailedAttempts: v.FailedAttempts, FailedTurns: v.FailedTurns,
		CompactTokens: v.CompactTokens, CompactUsd: v.CompactUSD, CompactCny: v.CompactCNY, CompactUnpriced: v.CompactUnpriced,
		Samples: v.Samples, LongestMs: v.LongestMS, MedianMs: v.MedianMS}
	if t := v.Trace; t != nil {
		stats.Trace = &ariadnev1.UsageTrace{ProjectId: t.ProjectID, ConversationId: t.ConversationID, Key: t.Key, From: t.From, Before: t.Before, Title: t.Title, Tool: t.Tool}
	}
	return stats
}

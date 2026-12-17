package server

import (
	"testing"

	"connectrpc.com/connect"

	ariadnev1 "github.com/daidr/Ariadne/internal/gen/proto/ariadne/v1"
	"github.com/daidr/Ariadne/internal/gen/proto/ariadne/v1/ariadnev1connect"
)

func TestProjectServiceUsageRPC(t *testing.T) {
	t.Parallel()
	srv, projects, _, _, _, cleanup := newDomain2TestServer(t)
	defer cleanup()
	ctx := t.Context()
	anonymous := ariadnev1connect.NewProjectServiceClient(srv.Client(), srv.URL+rpcPrefix)
	req := connect.NewRequest(&ariadnev1.GetUsageRequest{Group: "conversation", Bounds: []int64{10, 20, 30}, Selected: new(int32(0))})
	if _, err := anonymous.GetUsage(ctx, req); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("anonymous: %v", err)
	}
	if _, err := projects.GetUsage(ctx, connect.NewRequest(&ariadnev1.GetUsageRequest{})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("invalid range: %v", err)
	}
	page, err := projects.GetUsage(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if page.Msg.Summary == nil || page.Msg.Summary.Count != 0 || len(page.Msg.Buckets) != 2 || len(page.Msg.Groups) != 0 {
		t.Fatalf("empty period: %+v", page.Msg)
	}
}

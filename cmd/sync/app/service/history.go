package service

import (
	"context"
	"strings"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/sync/app/repositories"
	"github.com/Zapharaos/fihub-backend/gen/go/syncpb"
	"github.com/Zapharaos/fihub-backend/internal/mappers"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/security"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// PermissionSyncRead allows reading the synchronization runs of every user
const PermissionSyncRead = "admin.sync.read"

// DefaultStatsPeriod is the period of the statistics when no start is given
const DefaultStatsPeriod = 30 * 24 * time.Hour

// parseRunFilter validates the common run filters (pagination included)
func parseRunFilter(in *syncpb.SyncRunFilter, page, pageSize int32) (models.SyncRunFilter, error) {
	var f models.SyncRunFilter
	var err error
	f.Page, f.PageSize, err = models.NormalizePagination(int(page), int(pageSize), models.DefaultSyncRunPageSize, models.MaxPageSize)
	if err != nil {
		return f, status.Error(codes.InvalidArgument, err.Error())
	}
	for _, value := range in.GetStatuses() {
		s := models.SyncRunStatus(strings.ToLower(strings.TrimSpace(value)))
		if !s.IsValid() {
			return f, status.Error(codes.InvalidArgument, models.ErrSyncStatusInvalid.Error())
		}
		f.Statuses = append(f.Statuses, s)
	}
	for _, value := range in.GetTriggers() {
		t := models.SyncTrigger(strings.ToLower(strings.TrimSpace(value)))
		if !t.IsValid() {
			return f, status.Error(codes.InvalidArgument, models.ErrSyncTriggerInvalid.Error())
		}
		f.Triggers = append(f.Triggers, t)
	}
	for _, value := range in.GetAccountIds() {
		id, err := uuid.Parse(value)
		if err != nil {
			return f, status.Error(codes.InvalidArgument, models.ErrAccountInvalid.Error())
		}
		f.AccountIDs = append(f.AccountIDs, id)
	}
	for _, value := range in.GetProviders() {
		if value = strings.ToLower(strings.TrimSpace(value)); value != "" {
			f.Providers = append(f.Providers, value)
		}
	}
	for _, value := range in.GetErrorCodes() {
		if value = strings.TrimSpace(value); value != "" {
			f.ErrorCodes = append(f.ErrorCodes, value)
		}
	}
	if in.GetFrom() != nil {
		from := in.GetFrom().AsTime().UTC()
		f.From = &from
	}
	if in.GetTo() != nil {
		to := in.GetTo().AsTime().UTC()
		f.To = &to
	}
	if f.From != nil && f.To != nil && f.From.After(*f.To) {
		return f, status.Error(codes.InvalidArgument, "date-invalid")
	}
	return f, nil
}

// searchRuns runs a filtered search and converts the page (withDetail: error details included)
func searchRuns(f models.SyncRunFilter, withDetail bool) (*syncpb.ListSyncRunsResponse, error) {
	runs, total, err := repositories.R().SearchRuns(f)
	if err != nil {
		zap.L().Error("Search sync runs", zap.Error(err))
		return &syncpb.ListSyncRunsResponse{}, status.Error(codes.Internal, "Failed to list sync runs")
	}
	result := make([]*syncpb.SyncRun, len(runs))
	for i, r := range runs {
		if withDetail {
			result[i] = mappers.SyncRunWithDetailToProto(r)
		} else {
			result[i] = mappers.SyncRunToProto(r)
		}
	}
	return &syncpb.ListSyncRunsResponse{Runs: result, Total: total, Page: int32(f.Page), PageSize: int32(f.PageSize)}, nil
}

// ListUserSyncRuns implements the ListUserSyncRuns RPC method: the runs of every account of the user
func (s *Service) ListUserSyncRuns(ctx context.Context, req *syncpb.ListUserSyncRunsRequest) (*syncpb.ListSyncRunsResponse, error) {
	userID, err := uuid.Parse(req.GetUserId())
	if err != nil {
		return &syncpb.ListSyncRunsResponse{}, status.Error(codes.InvalidArgument, "Invalid user ID")
	}
	f, err := parseRunFilter(req.GetFilter(), req.GetPage(), req.GetPageSize())
	if err != nil {
		return &syncpb.ListSyncRunsResponse{}, err
	}
	f.UserID = userID
	return searchRuns(f, false)
}

// GetSyncRun implements the GetSyncRun RPC method: a run of an account of the user, with its error detail
// (NotFound for another user's run)
func (s *Service) GetSyncRun(ctx context.Context, req *syncpb.GetSyncRunRequest) (*syncpb.SyncRunResponse, error) {
	userID, err := uuid.Parse(req.GetUserId())
	if err != nil {
		return &syncpb.SyncRunResponse{}, status.Error(codes.InvalidArgument, "Invalid user ID")
	}
	runID, err := uuid.Parse(req.GetRunId())
	if err != nil {
		return &syncpb.SyncRunResponse{}, status.Error(codes.InvalidArgument, models.ErrSyncRunInvalid.Error())
	}
	run, found, err := repositories.R().GetRun(userID, runID)
	if err != nil {
		zap.L().Error("Get sync run", zap.String("run_id", runID.String()), zap.Error(err))
		return &syncpb.SyncRunResponse{}, status.Error(codes.Internal, "Failed to get sync run")
	}
	if !found {
		return &syncpb.SyncRunResponse{}, status.Error(codes.NotFound, models.ErrSyncRunNotFound.Error())
	}
	return &syncpb.SyncRunResponse{Run: mappers.SyncRunWithDetailToProto(run)}, nil
}

// AdminListSyncRuns implements the AdminListSyncRuns RPC method (permission admin.sync.read): the runs of every
// user, with the owner email and the error detail
func (s *Service) AdminListSyncRuns(ctx context.Context, req *syncpb.AdminListSyncRunsRequest) (*syncpb.ListSyncRunsResponse, error) {
	if err := security.Facade().CheckPermission(ctx, PermissionSyncRead); err != nil {
		return &syncpb.ListSyncRunsResponse{}, err
	}
	f, err := parseRunFilter(req.GetFilter(), req.GetPage(), req.GetPageSize())
	if err != nil {
		return &syncpb.ListSyncRunsResponse{}, err
	}
	for _, value := range req.GetUserIds() {
		id, err := uuid.Parse(value)
		if err != nil {
			return &syncpb.ListSyncRunsResponse{}, status.Error(codes.InvalidArgument, "user-id-invalid")
		}
		f.UserIDs = append(f.UserIDs, id)
	}
	f.Search, f.WithEmail = req.GetSearch(), true
	return searchRuns(f, true)
}

// AdminSyncStats implements the AdminSyncStats RPC method (permission admin.sync.read): statistics of the runs
// created over a period (default: the last 30 days)
func (s *Service) AdminSyncStats(ctx context.Context, req *syncpb.AdminSyncStatsRequest) (*syncpb.AdminSyncStatsResponse, error) {
	if err := security.Facade().CheckPermission(ctx, PermissionSyncRead); err != nil {
		return &syncpb.AdminSyncStatsResponse{}, err
	}
	to := time.Now().UTC()
	if req.GetTo() != nil {
		to = req.GetTo().AsTime().UTC()
	}
	from := to.Add(-DefaultStatsPeriod)
	if req.GetFrom() != nil {
		from = req.GetFrom().AsTime().UTC()
	}
	if from.After(to) {
		return &syncpb.AdminSyncStatsResponse{}, status.Error(codes.InvalidArgument, "date-invalid")
	}
	stats, err := repositories.R().Stats(from, to)
	if err != nil {
		zap.L().Error("Sync stats", zap.Error(err))
		return &syncpb.AdminSyncStatsResponse{}, status.Error(codes.Internal, "Failed to get sync stats")
	}
	return mappers.SyncStatsToProto(stats), nil
}

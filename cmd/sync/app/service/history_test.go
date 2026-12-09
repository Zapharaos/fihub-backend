package service

import (
	"context"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/gen/go/securitypb"
	"github.com/Zapharaos/fihub-backend/gen/go/syncpb"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/security"
	"github.com/Zapharaos/fihub-backend/test/mocks"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// addRun stores a finished run of an account
func addRun(repoRuns *[]models.SyncRun, accountID uuid.UUID, status models.SyncRunStatus, trigger models.SyncTrigger, created time.Time, code *string) models.SyncRun {
	started, finished := created.Add(time.Second), created.Add(3*time.Second)
	detail := "boom"
	run := models.SyncRun{ID: uuid.New(), AccountID: accountID, Status: status, Trigger: trigger, CreatedAt: created,
		StartedAt: &started, FinishedAt: &finished, ErrorCode: code, Imported: 2, Attempt: 1}
	if code != nil {
		run.ErrorDetail = &detail
	}
	*repoRuns = append(*repoRuns, run)
	return run
}

func allowPermission(t *testing.T, allowed bool) {
	ctrl := gomock.NewController(t)
	client := mocks.NewMockPublicSecurityServiceClient(ctrl)
	client.EXPECT().CheckPermission(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(&securitypb.CheckPermissionResponse{HasPermission: allowed}, nil).AnyTimes()
	security.ReplaceGlobals(security.NewPublicSecurityFacadeWithGrpcClient(client))
}

func TestSyncRunHistory(t *testing.T) {
	s, repo, user := setup(t, "")
	ctx := context.Background()
	provider := "binance"
	wallet := addAccount(repo, user, models.AccountTypeWallet)
	exchange := addAccount(repo, user, models.AccountTypeExchange)
	a := repo.Accounts[exchange]
	a.Name, a.SyncProvider = "Binance", &provider
	repo.Accounts[exchange] = a
	other := addAccount(repo, uuid.New(), models.AccountTypeWallet)
	now := time.Now().UTC()
	code := "network-error"
	addRun(&repo.Runs, wallet, models.SyncRunSuccess, models.SyncTriggerSchedule, now.Add(-72*time.Hour), nil)
	failed := addRun(&repo.Runs, exchange, models.SyncRunError, models.SyncTriggerManual, now.Add(-2*time.Hour), &code)
	addRun(&repo.Runs, exchange, models.SyncRunSuccess, models.SyncTriggerSchedule, now.Add(-time.Hour), nil)
	foreign := addRun(&repo.Runs, other, models.SyncRunSuccess, models.SyncTriggerManual, now, nil)

	t.Run("user list across accounts, latest first", func(t *testing.T) {
		resp, err := s.ListUserSyncRuns(ctx, &syncpb.ListUserSyncRunsRequest{UserId: user.String()})
		require.NoError(t, err)
		require.Len(t, resp.GetRuns(), 3)
		assert.EqualValues(t, 3, resp.GetTotal())
		assert.Equal(t, "Binance", resp.GetRuns()[0].GetAccountName())
		assert.Equal(t, "binance", resp.GetRuns()[0].GetProvider())
		assert.Nil(t, resp.GetRuns()[1].ErrorDetail, "the list never carries the error detail")
	})

	t.Run("user list filters", func(t *testing.T) {
		resp, err := s.ListUserSyncRuns(ctx, &syncpb.ListUserSyncRunsRequest{UserId: user.String(), Filter: &syncpb.SyncRunFilter{
			Statuses: []string{"error"}, Triggers: []string{"manual"}, AccountIds: []string{exchange.String()},
			From: timestamppb.New(now.Add(-3 * time.Hour)), To: timestamppb.New(now),
		}})
		require.NoError(t, err)
		require.Len(t, resp.GetRuns(), 1)
		assert.Equal(t, failed.ID.String(), resp.GetRuns()[0].GetId())
	})

	t.Run("invalid filters", func(t *testing.T) {
		for _, f := range []*syncpb.SyncRunFilter{{Statuses: []string{"done"}}, {Triggers: []string{"cron"}},
			{AccountIds: []string{"x"}}, {From: timestamppb.New(now), To: timestamppb.New(now.Add(-time.Hour))}} {
			_, err := s.ListUserSyncRuns(ctx, &syncpb.ListUserSyncRunsRequest{UserId: user.String(), Filter: f})
			c, _ := code2(t, err)
			assert.Equal(t, codes.InvalidArgument, c)
		}
		_, err := s.ListUserSyncRuns(ctx, &syncpb.ListUserSyncRunsRequest{UserId: "x"})
		c, _ := code2(t, err)
		assert.Equal(t, codes.InvalidArgument, c)
	})

	t.Run("account list keeps the filters", func(t *testing.T) {
		resp, err := s.ListSyncRuns(ctx, &syncpb.ListSyncRunsRequest{UserId: user.String(), AccountId: exchange.String(),
			Filter: &syncpb.SyncRunFilter{Statuses: []string{"success"}, AccountIds: []string{wallet.String()}}})
		require.NoError(t, err)
		require.Len(t, resp.GetRuns(), 1)
		assert.Equal(t, exchange.String(), resp.GetRuns()[0].GetAccountId())
	})

	t.Run("run detail scoped by user", func(t *testing.T) {
		resp, err := s.GetSyncRun(ctx, &syncpb.GetSyncRunRequest{UserId: user.String(), RunId: failed.ID.String()})
		require.NoError(t, err)
		assert.Equal(t, "boom", resp.GetRun().GetErrorDetail())
		assert.Equal(t, "network-error", resp.GetRun().GetErrorCode())
		_, err = s.GetSyncRun(ctx, &syncpb.GetSyncRunRequest{UserId: user.String(), RunId: foreign.ID.String()})
		c, msg := code2(t, err)
		assert.Equal(t, codes.NotFound, c)
		assert.Equal(t, models.ErrSyncRunNotFound.Error(), msg)
		_, err = s.GetSyncRun(ctx, &syncpb.GetSyncRunRequest{UserId: user.String(), RunId: "x"})
		c, _ = code2(t, err)
		assert.Equal(t, codes.InvalidArgument, c)
	})

	t.Run("admin requires the permission", func(t *testing.T) {
		allowPermission(t, false)
		_, err := s.AdminListSyncRuns(ctx, &syncpb.AdminListSyncRunsRequest{})
		c, _ := code2(t, err)
		assert.Equal(t, codes.PermissionDenied, c)
		_, err = s.AdminSyncStats(ctx, &syncpb.AdminSyncStatsRequest{})
		c, _ = code2(t, err)
		assert.Equal(t, codes.PermissionDenied, c)
	})

	t.Run("admin list and stats", func(t *testing.T) {
		allowPermission(t, true)
		resp, err := s.AdminListSyncRuns(ctx, &syncpb.AdminListSyncRunsRequest{})
		require.NoError(t, err)
		assert.EqualValues(t, 4, resp.GetTotal())
		resp, err = s.AdminListSyncRuns(ctx, &syncpb.AdminListSyncRunsRequest{UserIds: []string{user.String()},
			Filter: &syncpb.SyncRunFilter{ErrorCodes: []string{"network-error"}, Providers: []string{"binance"}}})
		require.NoError(t, err)
		require.Len(t, resp.GetRuns(), 1)
		assert.Equal(t, "boom", resp.GetRuns()[0].GetErrorDetail())
		_, err = s.AdminListSyncRuns(ctx, &syncpb.AdminListSyncRunsRequest{UserIds: []string{"x"}})
		c, _ := code2(t, err)
		assert.Equal(t, codes.InvalidArgument, c)

		stats, err := s.AdminSyncStats(ctx, &syncpb.AdminSyncStatsRequest{From: timestamppb.New(now.Add(-24 * time.Hour))})
		require.NoError(t, err)
		assert.EqualValues(t, 3, stats.GetTotal())
		assert.EqualValues(t, 2, stats.GetSuccess())
		assert.EqualValues(t, 1, stats.GetError())
		assert.InDelta(t, 2.0/3.0, stats.GetSuccessRate(), 1e-9)
		assert.EqualValues(t, 2000, stats.GetAverageDurationMs())
		require.Len(t, stats.GetByErrorCode(), 1)
		assert.Equal(t, "network-error", stats.GetByErrorCode()[0].GetKey())
		assert.Equal(t, "binance", stats.GetByProvider()[0].GetKey())

		defaults, err := s.AdminSyncStats(ctx, &syncpb.AdminSyncStatsRequest{})
		require.NoError(t, err)
		assert.EqualValues(t, 4, defaults.GetTotal())
		_, err = s.AdminSyncStats(ctx, &syncpb.AdminSyncStatsRequest{From: timestamppb.New(now), To: timestamppb.New(now.Add(-time.Hour))})
		c, _ = code2(t, err)
		assert.Equal(t, codes.InvalidArgument, c)
	})
}

// code2 is code without the helper semantics of a nil error
func code2(t *testing.T, err error) (codes.Code, string) {
	t.Helper()
	require.Error(t, err)
	return code(t, err)
}

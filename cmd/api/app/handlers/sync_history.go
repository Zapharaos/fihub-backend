package handlers

import (
	"net/http"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers/render"
	"github.com/Zapharaos/fihub-backend/gen/go/syncpb"
	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/internal/mappers"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// syncRunTransactionsLimit bounds the transactions returned with a run
const syncRunTransactionsLimit = 200

// parseSyncRunQuery parses the common filters of the run lists: status, trigger, provider, error_code, account_id
// (repeatable or comma separated), from / to (RFC3339, inclusive) and the pagination
func parseSyncRunQuery(r *http.Request) (*syncpb.SyncRunFilter, int32, int32, error) {
	query := r.URL.Query()
	filter := &syncpb.SyncRunFilter{
		Statuses:   splitList(query["status"]),
		Triggers:   splitList(query["trigger"]),
		Providers:  splitList(query["provider"]),
		ErrorCodes: splitList(query["error_code"]),
		AccountIds: splitList(query["account_id"]),
	}
	for _, id := range filter.AccountIds {
		if _, err := uuid.Parse(id); err != nil {
			return nil, 0, 0, models.ErrAccountInvalid
		}
	}
	var err error
	if filter.From, filter.To, err = parseAuditDates(r); err != nil {
		return nil, 0, 0, err
	}
	page, pageSize, err := parseAuditPagination(r)
	if err != nil {
		return nil, 0, 0, err
	}
	if pageSize > models.MaxPageSize {
		return nil, 0, 0, models.ErrPageInvalid
	}
	return filter, page, pageSize, nil
}

// renderSyncRunPage renders a page of runs
func renderSyncRunPage(w http.ResponseWriter, r *http.Request, response *syncpb.ListSyncRunsResponse) {
	render.JSON(w, r, models.NewPage(mappers.SyncRunsFromProto(response.GetRuns()), response.GetTotal(),
		int(response.GetPage()), int(response.GetPageSize())))
}

// ListSyncRuns godoc
//
// @Id 				ListSyncRuns
//
// @Summary 		List the synchronization runs of the user
// @Description 	Gets a page of the synchronization runs of every account of the user, most recent first, with the
// @Description 	account context (account_name, broker_id, provider) and the duration.
// @Tags 			Sync
// @Produce 		json
// @Param 			account_id 	query 	[]string 	false 	"account ids (repeatable or comma separated)" collectionFormat(multi)
// @Param 			status 		query 	[]string 	false 	"queued | running | success | error (repeatable or comma separated)" collectionFormat(multi)
// @Param 			trigger 	query 	[]string 	false 	"manual | schedule (repeatable or comma separated)" collectionFormat(multi)
// @Param 			provider 	query 	[]string 	false 	"providers (repeatable or comma separated)" collectionFormat(multi)
// @Param 			error_code 	query 	[]string 	false 	"error codes (repeatable or comma separated)" collectionFormat(multi)
// @Param 			from 		query 	string 		false 	"min creation date (RFC3339, inclusive)"
// @Param 			to 			query 	string 		false 	"max creation date (RFC3339, inclusive)"
// @Param 			page 		query 	int 		false 	"page (default 1)"
// @Param 			page_size 	query 	int 		false 	"page size (default 20, max 200)"
// @Security 		Bearer
// @Success 		200 {object} 	models.SyncRunPage 		"Page of runs"
// @Failure 		400 {object} 	render.ErrorResponse 	"Bad Request (page-invalid, date-invalid, account-invalid, sync-status-invalid, sync-trigger-invalid)"
// @Failure 		401 {string} 	string 					"Permission denied (or missing admin.sync.read)"
// @Failure 		500 {object} 	render.ErrorResponse 	"Internal Server Error"
// @Router /api/v1/sync/runs [get]
func ListSyncRuns(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	filter, page, pageSize, err := parseSyncRunQuery(r)
	if err != nil {
		render.BadRequest(w, r, err)
		return
	}
	response, err := clients.C().Sync().ListUserSyncRuns(r.Context(), &syncpb.ListUserSyncRunsRequest{
		UserId: userID, Filter: filter, Page: page, PageSize: pageSize,
	})
	if err != nil {
		zap.L().Warn("List sync runs", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	renderSyncRunPage(w, r, response)
}

// GetSyncRunDetail godoc
//
// @Id 				GetSyncRunDetail
//
// @Summary 		Get a synchronization run
// @Description 	Returns a run of an account of the user with its error detail and the transactions it created
// @Description 	(first 200, most recent first; transactions_total counts them all). The runs older than the
// @Description 	traceability of the synchronized transactions have none.
// @Tags 			Sync
// @Produce 		json
// @Param 			id path 		string true 			"run id"
// @Security 		Bearer
// @Success 		200 {object} 	models.SyncRunDetail 	"run"
// @Failure 		400 {object} 	render.ErrorResponse 	"Bad Request"
// @Failure 		401 {string} 	string 					"Permission denied"
// @Failure 		404 {object} 	render.ErrorResponse 	"Not Found (sync-run-not-found)"
// @Failure 		500 {object} 	render.ErrorResponse 	"Internal Server Error"
// @Router /api/v1/sync/runs/{id} [get]
func GetSyncRunDetail(w http.ResponseWriter, r *http.Request) {
	runID, ok := U().ParseParamUUID(w, r, "id")
	if !ok {
		return
	}
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	response, err := clients.C().Sync().GetSyncRun(r.Context(), &syncpb.GetSyncRunRequest{UserId: userID, RunId: runID.String()})
	if err != nil {
		zap.L().Warn("Get sync run", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	run := mappers.SyncRunFromProto(response.GetRun())
	detail := models.SyncRunDetail{SyncRun: run, ErrorDetail: run.ErrorDetail, Transactions: []models.Transaction{}}

	transactions, err := clients.C().Transaction().ListTransactions(r.Context(), &transactionpb.ListTransactionsRequest{
		UserId: userID, SyncRunId: runID.String(), Page: 1, PageSize: syncRunTransactionsLimit,
	})
	if err != nil {
		zap.L().Error("List sync run transactions", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	if detail.Transactions, ok = withBrokers(w, r, transactions.GetTransactions()); !ok {
		return
	}
	detail.TransactionsTotal = transactions.GetTotal()
	render.JSON(w, r, detail)
}

// AdminListSyncRuns godoc
//
// @Id 				AdminListSyncRuns
//
// @Summary 		List the synchronization runs of every user
// @Description 	Gets a page of the runs of every user, most recent first, with the owner email and the error
// @Description 	detail. (Permission: <b>admin.sync.read</b>)
// @Tags 			Sync
// @Produce 		json
// @Param 			user_id 	query 	[]string 	false 	"user ids (repeatable or comma separated)" collectionFormat(multi)
// @Param 			account_id 	query 	[]string 	false 	"account ids (repeatable or comma separated)" collectionFormat(multi)
// @Param 			status 		query 	[]string 	false 	"queued | running | success | error (repeatable or comma separated)" collectionFormat(multi)
// @Param 			trigger 	query 	[]string 	false 	"manual | schedule (repeatable or comma separated)" collectionFormat(multi)
// @Param 			provider 	query 	[]string 	false 	"providers (repeatable or comma separated)" collectionFormat(multi)
// @Param 			error_code 	query 	[]string 	false 	"error codes (repeatable or comma separated)" collectionFormat(multi)
// @Param 			search 		query 	string 		false 	"search on the user email and the account name"
// @Param 			from 		query 	string 		false 	"min creation date (RFC3339, inclusive)"
// @Param 			to 			query 	string 		false 	"max creation date (RFC3339, inclusive)"
// @Param 			page 		query 	int 		false 	"page (default 1)"
// @Param 			page_size 	query 	int 		false 	"page size (default 20, max 200)"
// @Security 		Bearer
// @Success 		200 {object} 	models.AdminSyncRunPage "Page of runs"
// @Failure 		400 {object} 	render.ErrorResponse 	"Bad Request (page-invalid, date-invalid, account-invalid, user-id-invalid, sync-status-invalid, sync-trigger-invalid)"
// @Failure 		401 {string} 	string 					"Permission denied (or missing admin.sync.read)"
// @Failure 		500 {object} 	render.ErrorResponse 	"Internal Server Error"
// @Router /api/v1/admin/sync/runs [get]
func AdminListSyncRuns(w http.ResponseWriter, r *http.Request) {
	filter, page, pageSize, err := parseSyncRunQuery(r)
	if err != nil {
		render.BadRequest(w, r, err)
		return
	}
	userIDs := splitList(r.URL.Query()["user_id"])
	for _, id := range userIDs {
		if _, err := uuid.Parse(id); err != nil {
			render.BadRequest(w, r, errUserIDInvalid)
			return
		}
	}
	response, err := clients.C().Sync().AdminListSyncRuns(r.Context(), &syncpb.AdminListSyncRunsRequest{
		Filter: filter, UserIds: userIDs, Search: r.URL.Query().Get("search"), Page: page, PageSize: pageSize,
	})
	if err != nil {
		zap.L().Warn("Admin list sync runs", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	runs := make([]models.AdminSyncRun, len(response.GetRuns()))
	for i, p := range response.GetRuns() {
		run := mappers.SyncRunFromProto(p)
		runs[i] = models.AdminSyncRun{SyncRun: run, ErrorDetail: run.ErrorDetail}
	}
	render.JSON(w, r, models.NewPage(runs, response.GetTotal(), int(response.GetPage()), int(response.GetPageSize())))
}

// AdminSyncStats godoc
//
// @Id 				AdminSyncStats
//
// @Summary 		Statistics of the synchronization runs
// @Description 	Counts the runs created over a period (default: the last 30 days): totals, success rate (success /
// @Description 	finished), average duration, imported transactions, per provider, failures per error code and per
// @Description 	day (UTC). (Permission: <b>admin.sync.read</b>)
// @Tags 			Sync
// @Produce 		json
// @Param 			from 		query 	string 		false 	"min creation date (RFC3339, inclusive, default: to - 30 days)"
// @Param 			to 			query 	string 		false 	"max creation date (RFC3339, inclusive, default: now)"
// @Security 		Bearer
// @Success 		200 {object} 	models.SyncStats 		"statistics"
// @Failure 		400 {object} 	render.ErrorResponse 	"Bad Request (date-invalid)"
// @Failure 		401 {string} 	string 					"Permission denied (or missing admin.sync.read)"
// @Failure 		500 {object} 	render.ErrorResponse 	"Internal Server Error"
// @Router /api/v1/admin/sync/stats [get]
func AdminSyncStats(w http.ResponseWriter, r *http.Request) {
	from, to, err := parseAuditDates(r)
	if err != nil {
		render.BadRequest(w, r, err)
		return
	}
	response, err := clients.C().Sync().AdminSyncStats(r.Context(), &syncpb.AdminSyncStatsRequest{From: from, To: to})
	if err != nil {
		zap.L().Warn("Admin sync stats", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, mappers.SyncStatsFromProto(response))
}

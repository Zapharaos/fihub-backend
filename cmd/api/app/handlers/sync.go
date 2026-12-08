package handlers

import (
	"encoding/json"
	"net/http"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers/render"
	"github.com/Zapharaos/fihub-backend/gen/go/syncpb"
	"github.com/Zapharaos/fihub-backend/internal/mappers"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// syncRequestIDs returns the account id of the path and the authenticated user id
func syncRequestIDs(w http.ResponseWriter, r *http.Request) (string, uuid.UUID, bool) {
	accountID, ok := U().ParseParamUUID(w, r, "id")
	if !ok {
		return "", uuid.Nil, false
	}
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return "", uuid.Nil, false
	}
	return userID, accountID, true
}

// ListSyncProviders godoc
//
// @Id 				ListSyncProviders
//
// @Summary 		List synchronization providers
// @Description 	Lists the providers able to synchronize accounts automatically, the account types they support,
// @Description 	what they need (API credentials or public addresses) and whether they are available on this server.
// @Tags 			Sync
// @Produce 		json
// @Security 		Bearer
// @Success 		200 {array} 	models.SyncProvider 	"providers"
// @Failure 		401 {string} 	string 					"Permission denied"
// @Failure 		500 {object} 	render.ErrorResponse 	"Internal Server Error"
// @Router /api/v1/sync/providers [get]
func ListSyncProviders(w http.ResponseWriter, r *http.Request) {
	if _, ok := U().GetUserIDFromContext(r); !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	response, err := clients.C().Sync().ListProviders(r.Context(), &syncpb.ListProvidersRequest{})
	if err != nil {
		zap.L().Error("List sync providers", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, mappers.SyncProvidersFromProto(response.GetProviders()))
}

// GetAccountSync godoc
//
// @Id 				GetAccountSync
//
// @Summary 		Get the synchronization settings of an account
// @Description 	Returns the provider (null when not configured), its public configuration, the automatic flag,
// @Description 	the last success date, the last run and whether a run is queued or running.
// @Tags 			Sync
// @Produce 		json
// @Param 			id path 		string true 			"account id"
// @Security 		Bearer
// @Success 		200 {object} 	models.SyncSettings 	"settings"
// @Failure 		400 {object} 	render.ErrorResponse 	"Bad Request"
// @Failure 		401 {string} 	string 					"Permission denied"
// @Failure 		404 {object} 	render.ErrorResponse 	"Not Found (account-not-found)"
// @Failure 		500 {object} 	render.ErrorResponse 	"Internal Server Error"
// @Router /api/v1/account/{id}/sync [get]
func GetAccountSync(w http.ResponseWriter, r *http.Request) {
	userID, accountID, ok := syncRequestIDs(w, r)
	if !ok {
		return
	}
	response, err := clients.C().Sync().GetSyncSettings(r.Context(), &syncpb.GetSyncSettingsRequest{UserId: userID, AccountId: accountID.String()})
	if err != nil {
		zap.L().Warn("Get account sync", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, mappers.SyncSettingsFromProto(response))
}

// SetAccountSync godoc
//
// @Id 				SetAccountSync
//
// @Summary 		Configure the synchronization of an account
// @Description 	Sets the provider of an account (it must support the account type and be available), its public
// @Description 	configuration (addresses for the wallets, chains for ethereum) and the automatic synchronization.
// @Description 	Binance requires the account credentials (PUT /account/{id}/credentials) first.
// @Tags 			Sync
// @Accept 			json
// @Produce 		json
// @Param 			id path 		string true 					"account id"
// @Param 			settings body 	models.SyncSettingsInput true 	"settings"
// @Security 		Bearer
// @Success 		200 {object} 	models.SyncSettings 	"settings"
// @Failure 		400 {object} 	render.ErrorResponse 	"Bad Request (provider-invalid, provider-unavailable, address-invalid, chain-invalid, credentials-required)"
// @Failure 		401 {string} 	string 					"Permission denied"
// @Failure 		404 {object} 	render.ErrorResponse 	"Not Found (account-not-found)"
// @Failure 		500 {object} 	render.ErrorResponse 	"Internal Server Error"
// @Router /api/v1/account/{id}/sync [put]
func SetAccountSync(w http.ResponseWriter, r *http.Request) {
	userID, accountID, ok := syncRequestIDs(w, r)
	if !ok {
		return
	}
	var input models.SyncSettingsInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		zap.L().Warn("Sync settings json decode", zap.Error(err))
		render.BadRequest(w, r, errBodyInvalid)
		return
	}
	response, err := clients.C().Sync().SetSyncSettings(r.Context(), &syncpb.SetSyncSettingsRequest{
		UserId:    userID,
		AccountId: accountID.String(),
		Provider:  input.Provider,
		Config:    mappers.SyncConfigToProto(input.Config),
		AutoSync:  input.AutoSync,
	})
	if err != nil {
		zap.L().Warn("Set account sync", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, mappers.SyncSettingsFromProto(response))
}

// DeleteAccountSync godoc
//
// @Id 				DeleteAccountSync
//
// @Summary 		Disable the synchronization of an account
// @Description 	Clears the synchronization settings and the queued runs. The synchronized transactions are kept.
// @Tags 			Sync
// @Param 			id path 		string true 			"account id"
// @Security 		Bearer
// @Success 		204 "No Content"
// @Failure 		400 {object} 	render.ErrorResponse 	"Bad Request"
// @Failure 		401 {string} 	string 					"Permission denied"
// @Failure 		404 {object} 	render.ErrorResponse 	"Not Found (account-not-found)"
// @Failure 		500 {object} 	render.ErrorResponse 	"Internal Server Error"
// @Router /api/v1/account/{id}/sync [delete]
func DeleteAccountSync(w http.ResponseWriter, r *http.Request) {
	userID, accountID, ok := syncRequestIDs(w, r)
	if !ok {
		return
	}
	_, err := clients.C().Sync().DisableSync(r.Context(), &syncpb.DisableSyncRequest{UserId: userID, AccountId: accountID.String()})
	if err != nil {
		zap.L().Warn("Delete account sync", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// RunAccountSync godoc
//
// @Id 				RunAccountSync
//
// @Summary 		Synchronize an account now
// @Description 	Queues a manual synchronization run (a run waiting for a retry is started now). Rate limited per user.
// @Tags 			Sync
// @Produce 		json
// @Param 			id path 		string true 			"account id"
// @Security 		Bearer
// @Success 		202 {object} 	models.SyncRun 			"queued run"
// @Failure 		400 {object} 	render.ErrorResponse 	"Bad Request (sync-not-configured)"
// @Failure 		401 {string} 	string 					"Permission denied"
// @Failure 		404 {object} 	render.ErrorResponse 	"Not Found (account-not-found)"
// @Failure 		409 {object} 	render.ErrorResponse 	"Conflict (sync-already-running)"
// @Failure 		429 {string} 	string 					"Too Many Requests"
// @Failure 		500 {object} 	render.ErrorResponse 	"Internal Server Error"
// @Router /api/v1/account/{id}/sync/run [post]
func RunAccountSync(w http.ResponseWriter, r *http.Request) {
	userID, accountID, ok := syncRequestIDs(w, r)
	if !ok {
		return
	}
	response, err := clients.C().Sync().TriggerSync(r.Context(), &syncpb.TriggerSyncRequest{UserId: userID, AccountId: accountID.String()})
	if err != nil {
		zap.L().Warn("Run account sync", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	if err := json.NewEncoder(w).Encode(mappers.SyncRunFromProto(response.GetRun())); err != nil {
		zap.L().Error("Render JSON encode", zap.Error(err))
	}
}

// TestAccountSync godoc
//
// @Id 				TestAccountSync
//
// @Summary 		Test the synchronization of an account
// @Description 	Checks the configured provider with a light call: API key validity and read-only rights for Binance,
// @Description 	addresses for the wallets. Rate limited per user.
// @Tags 			Sync
// @Produce 		json
// @Param 			id path 		string true 			"account id"
// @Security 		Bearer
// @Success 		200 {object} 	models.SyncTestResult 	"ok"
// @Failure 		400 {object} 	render.ErrorResponse 	"Bad Request (sync-not-configured, credentials-required, credentials-invalid, key-not-read-only, permission-denied, address-invalid, chain-invalid, provider-unavailable, network-error, rate-limited, provider-error)"
// @Failure 		401 {string} 	string 					"Permission denied"
// @Failure 		404 {object} 	render.ErrorResponse 	"Not Found (account-not-found)"
// @Failure 		429 {string} 	string 					"Too Many Requests"
// @Failure 		500 {object} 	render.ErrorResponse 	"Internal Server Error"
// @Router /api/v1/account/{id}/sync/test [post]
func TestAccountSync(w http.ResponseWriter, r *http.Request) {
	userID, accountID, ok := syncRequestIDs(w, r)
	if !ok {
		return
	}
	response, err := clients.C().Sync().TestSync(r.Context(), &syncpb.TestSyncRequest{UserId: userID, AccountId: accountID.String()})
	if err != nil {
		zap.L().Info("Test account sync", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, models.SyncTestResult{OK: response.GetOk()})
}

// ListAccountSyncRuns godoc
//
// @Id 				ListAccountSyncRuns
//
// @Summary 		List the synchronization runs of an account
// @Description 	Gets a page of the synchronization runs of an account, most recent first (same filters as
// @Description 	GET /sync/runs, account_id excepted).
// @Tags 			Sync
// @Produce 		json
// @Param 			id path 			string true 		"account id"
// @Param 			status 		query 	[]string 	false 	"queued | running | success | error (repeatable or comma separated)" collectionFormat(multi)
// @Param 			trigger 	query 	[]string 	false 	"manual | schedule (repeatable or comma separated)" collectionFormat(multi)
// @Param 			error_code 	query 	[]string 	false 	"error codes (repeatable or comma separated)" collectionFormat(multi)
// @Param 			from 		query 	string 		false 	"min creation date (RFC3339, inclusive)"
// @Param 			to 			query 	string 		false 	"max creation date (RFC3339, inclusive)"
// @Param 			page 		query 	int 	false 		"page (default 1)"
// @Param 			page_size 	query 	int 	false 		"page size (default 20, max 200)"
// @Security 		Bearer
// @Success 		200 {object} 	models.SyncRunPage 		"Page of runs"
// @Failure 		400 {object} 	render.ErrorResponse 	"Bad Request (page-invalid, date-invalid, sync-status-invalid, sync-trigger-invalid)"
// @Failure 		401 {string} 	string 					"Permission denied"
// @Failure 		404 {object} 	render.ErrorResponse 	"Not Found (account-not-found)"
// @Failure 		500 {object} 	render.ErrorResponse 	"Internal Server Error"
// @Router /api/v1/account/{id}/sync/runs [get]
func ListAccountSyncRuns(w http.ResponseWriter, r *http.Request) {
	userID, accountID, ok := syncRequestIDs(w, r)
	if !ok {
		return
	}
	filter, page, pageSize, err := parseSyncRunQuery(r)
	if err != nil {
		render.BadRequest(w, r, err)
		return
	}
	filter.AccountIds = nil
	response, err := clients.C().Sync().ListSyncRuns(r.Context(), &syncpb.ListSyncRunsRequest{
		UserId: userID, AccountId: accountID.String(), Page: page, PageSize: pageSize, Filter: filter,
	})
	if err != nil {
		zap.L().Warn("List account sync runs", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	renderSyncRunPage(w, r, response)
}

// ListAccountBalances godoc
//
// @Id 				ListAccountBalances
//
// @Summary 		List the balances of an account
// @Description 	Returns the latest non zero balance of every asset of an account, as reported by its provider.
// @Tags 			Sync
// @Produce 		json
// @Param 			id path 		string true 			"account id"
// @Security 		Bearer
// @Success 		200 {array} 	models.AccountBalance 	"balances"
// @Failure 		400 {object} 	render.ErrorResponse 	"Bad Request"
// @Failure 		401 {string} 	string 					"Permission denied"
// @Failure 		404 {object} 	render.ErrorResponse 	"Not Found (account-not-found)"
// @Failure 		500 {object} 	render.ErrorResponse 	"Internal Server Error"
// @Router /api/v1/account/{id}/balances [get]
func ListAccountBalances(w http.ResponseWriter, r *http.Request) {
	userID, accountID, ok := syncRequestIDs(w, r)
	if !ok {
		return
	}
	response, err := clients.C().Sync().ListBalances(r.Context(), &syncpb.ListBalancesRequest{UserId: userID, AccountId: accountID.String()})
	if err != nil {
		zap.L().Warn("List account balances", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, mappers.BalancesFromProto(response.GetBalances()))
}

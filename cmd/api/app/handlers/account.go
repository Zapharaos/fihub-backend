package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers/render"
	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/internal/mappers"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

var errBodyInvalid = errors.New("body-invalid")

// ListAccounts godoc
//
// @Id 				ListAccounts
//
// @Summary 		List accounts
// @Description 	Lists the accounts of the authenticated user (archived accounts last, then by name).
// @Tags 			Accounts
// @Produce 		json
// @Param 			archived 	query 	bool 	false 	"true: all accounts (archived included); absent or false: active accounts only"
// @Param 			broker_id 	query 	string 	false 	"filter on a broker"
// @Security 		Bearer
// @Success 		200 {array} 	models.Account 			"accounts"
// @Failure 		400 {object} 	render.ErrorResponse 	"Bad Request (archived-invalid, broker-invalid)"
// @Failure 		401 {string} 	string 					"Permission denied"
// @Failure 		500 {object} 	render.ErrorResponse 	"Internal Server Error"
// @Router /api/v1/account [get]
func ListAccounts(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	request := &transactionpb.ListAccountsRequest{UserId: userID, BrokerId: r.URL.Query().Get("broker_id")}
	// archived=true lists every account (archived included); absent or false lists the active accounts only
	includeArchived := false
	if value := r.URL.Query().Get("archived"); value != "" {
		parsed, err := strconv.ParseBool(value)
		if err != nil {
			render.BadRequest(w, r, errors.New("archived-invalid"))
			return
		}
		includeArchived = parsed
	}
	if !includeArchived {
		active := false
		request.Archived = &active
	}

	response, err := clients.C().Transaction().ListAccounts(r.Context(), request)
	if err != nil {
		zap.L().Error("List accounts", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, mappers.AccountsFromProto(response.GetAccounts()))
}

// CreateAccount godoc
//
// @Id 				CreateAccount
//
// @Summary 		Create an account
// @Description 	Creates an account of the authenticated user at a broker (currency defaults to EUR).
// @Tags 			Accounts
// @Accept 			json
// @Produce 		json
// @Param 			account body 	models.AccountInput true 	"account (broker_id, name, type, currency?, external_ref?)"
// @Security 		Bearer
// @Success 		200 {object} 	models.Account 			"account"
// @Failure 		400 {object} 	render.ErrorResponse 	"Bad Request (broker-invalid, account-name-invalid, account-type-invalid, currency-invalid, external-ref-invalid)"
// @Failure 		401 {string} 	string 					"Permission denied"
// @Failure 		409 {object} 	render.ErrorResponse 	"Conflict (account-name-used)"
// @Failure 		500 {object} 	render.ErrorResponse 	"Internal Server Error"
// @Router /api/v1/account [post]
func CreateAccount(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var input models.AccountInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		zap.L().Warn("Account json decode", zap.Error(err))
		render.BadRequest(w, r, errBodyInvalid)
		return
	}
	input.Archived = false

	response, err := clients.C().Transaction().CreateAccount(r.Context(), &transactionpb.CreateAccountRequest{
		UserId: userID,
		Input:  mappers.AccountInputToProto(input),
	})
	if err != nil {
		zap.L().Warn("Create account", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, mappers.AccountFromProto(response.GetAccount()))
}

// GetAccount godoc
//
// @Id 				GetAccount
//
// @Summary 		Get an account
// @Description 	Gets an account of the authenticated user (404 for an account of another user).
// @Tags 			Accounts
// @Produce 		json
// @Param 			id path 		string true 			"account id"
// @Security 		Bearer
// @Success 		200 {object} 	models.Account 			"account"
// @Failure 		400 {object} 	render.ErrorResponse 	"Bad Request"
// @Failure 		401 {string} 	string 					"Permission denied"
// @Failure 		404 {object} 	render.ErrorResponse 	"Not Found (account-not-found)"
// @Failure 		500 {object} 	render.ErrorResponse 	"Internal Server Error"
// @Router /api/v1/account/{id} [get]
func GetAccount(w http.ResponseWriter, r *http.Request) {
	accountID, ok := U().ParseParamUUID(w, r, "id")
	if !ok {
		return
	}
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	response, err := clients.C().Transaction().GetAccount(r.Context(), &transactionpb.GetAccountRequest{
		UserId: userID,
		Id:     accountID.String(),
	})
	if err != nil {
		zap.L().Warn("Get account", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, mappers.AccountFromProto(response.GetAccount()))
}

// UpdateAccount godoc
//
// @Id 				UpdateAccount
//
// @Summary 		Update an account
// @Description 	Updates the name, type, currency, external reference and archived flag of an account (the broker cannot be changed).
// @Tags 			Accounts
// @Accept 			json
// @Produce 		json
// @Param 			id path 		string true 				"account id"
// @Param 			account body 	models.AccountInput true 	"account (broker_id is ignored)"
// @Security 		Bearer
// @Success 		200 {object} 	models.Account 			"account"
// @Failure 		400 {object} 	render.ErrorResponse 	"Bad Request (account-name-invalid, account-type-invalid, currency-invalid, external-ref-invalid)"
// @Failure 		401 {string} 	string 					"Permission denied"
// @Failure 		404 {object} 	render.ErrorResponse 	"Not Found (account-not-found)"
// @Failure 		409 {object} 	render.ErrorResponse 	"Conflict (account-name-used)"
// @Failure 		500 {object} 	render.ErrorResponse 	"Internal Server Error"
// @Router /api/v1/account/{id} [put]
func UpdateAccount(w http.ResponseWriter, r *http.Request) {
	accountID, ok := U().ParseParamUUID(w, r, "id")
	if !ok {
		return
	}
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var input models.AccountInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		zap.L().Warn("Account json decode", zap.Error(err))
		render.BadRequest(w, r, errBodyInvalid)
		return
	}
	input.BrokerID = uuid.Nil

	response, err := clients.C().Transaction().UpdateAccount(r.Context(), &transactionpb.UpdateAccountRequest{
		UserId: userID,
		Id:     accountID.String(),
		Input:  mappers.AccountInputToProto(input),
	})
	if err != nil {
		zap.L().Warn("Update account", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, mappers.AccountFromProto(response.GetAccount()))
}

// DeleteAccount godoc
//
// @Id 				DeleteAccount
//
// @Summary 		Delete an account
// @Description 	Deletes an account. Refused (409 account-not-empty) when it has transactions, unless cascade=true
// @Description 	(its transactions, imports and credentials are then deleted).
// @Tags 			Accounts
// @Param 			id path 		string true 			"account id"
// @Param 			cascade query 	bool 	false 			"also delete the transactions of the account"
// @Security 		Bearer
// @Success 		200 {string} 	string 					"Status OK"
// @Failure 		400 {object} 	render.ErrorResponse 	"Bad Request"
// @Failure 		401 {string} 	string 					"Permission denied"
// @Failure 		404 {object} 	render.ErrorResponse 	"Not Found (account-not-found)"
// @Failure 		409 {object} 	render.ErrorResponse 	"Conflict (account-not-empty)"
// @Failure 		500 {object} 	render.ErrorResponse 	"Internal Server Error"
// @Router /api/v1/account/{id} [delete]
func DeleteAccount(w http.ResponseWriter, r *http.Request) {
	accountID, ok := U().ParseParamUUID(w, r, "id")
	if !ok {
		return
	}
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	cascade := false
	if value := r.URL.Query().Get("cascade"); value != "" {
		parsed, err := strconv.ParseBool(value)
		if err != nil {
			render.BadRequest(w, r, errors.New("cascade-invalid"))
			return
		}
		cascade = parsed
	}
	_, err := clients.C().Transaction().DeleteAccount(r.Context(), &transactionpb.DeleteAccountRequest{
		UserId:  userID,
		Id:      accountID.String(),
		Cascade: cascade,
	})
	if err != nil {
		zap.L().Warn("Delete account", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.OK(w, r)
}

// SetAccountCredentials godoc
//
// @Id 				SetAccountCredentials
//
// @Summary 		Set the credentials of an account
// @Description 	Stores (encrypted) the API credentials of an account. The secrets are never returned.
// @Tags 			Accounts
// @Accept 			json
// @Produce 		json
// @Param 			id path 			string true 					"account id"
// @Param 			credentials body 	models.CredentialsInput true 	"credentials (kind: api_key)"
// @Security 		Bearer
// @Success 		200 {object} 	models.CredentialsStatus 	"credentials status"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request (credentials-invalid)"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		404 {object} 	render.ErrorResponse 		"Not Found (account-not-found)"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/account/{id}/credentials [put]
func SetAccountCredentials(w http.ResponseWriter, r *http.Request) {
	accountID, ok := U().ParseParamUUID(w, r, "id")
	if !ok {
		return
	}
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var input models.CredentialsInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		// the decoding error is not logged: it could quote a part of a secret
		render.BadRequest(w, r, models.ErrCredentialsInvalid)
		return
	}
	response, err := clients.C().Transaction().SetAccountCredentials(r.Context(), &transactionpb.SetAccountCredentialsRequest{
		UserId:     userID,
		AccountId:  accountID.String(),
		Kind:       input.Kind,
		ApiKey:     input.APIKey,
		ApiSecret:  input.APISecret,
		Passphrase: input.Passphrase,
	})
	if err != nil {
		zap.L().Warn("Set account credentials", zap.String("account_id", accountID.String()), zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, mappers.CredentialsStatusFromProto(response))
}

// GetAccountCredentials godoc
//
// @Id 				GetAccountCredentials
//
// @Summary 		Get the credentials status of an account
// @Description 	Returns whether credentials are stored, their kind and hint. Never the secret.
// @Tags 			Accounts
// @Produce 		json
// @Param 			id path 		string true 				"account id"
// @Security 		Bearer
// @Success 		200 {object} 	models.CredentialsStatus 	"credentials status"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		404 {object} 	render.ErrorResponse 		"Not Found (account-not-found)"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/account/{id}/credentials [get]
func GetAccountCredentials(w http.ResponseWriter, r *http.Request) {
	accountID, ok := U().ParseParamUUID(w, r, "id")
	if !ok {
		return
	}
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	response, err := clients.C().Transaction().GetAccountCredentials(r.Context(), &transactionpb.GetAccountCredentialsRequest{
		UserId:    userID,
		AccountId: accountID.String(),
	})
	if err != nil {
		zap.L().Warn("Get account credentials", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, mappers.CredentialsStatusFromProto(response))
}

// DeleteAccountCredentials godoc
//
// @Id 				DeleteAccountCredentials
//
// @Summary 		Delete the credentials of an account
// @Tags 			Accounts
// @Param 			id path 		string true 			"account id"
// @Security 		Bearer
// @Success 		204 "No Content"
// @Failure 		400 {object} 	render.ErrorResponse 	"Bad Request"
// @Failure 		401 {string} 	string 					"Permission denied"
// @Failure 		404 {object} 	render.ErrorResponse 	"Not Found (account-not-found)"
// @Failure 		500 {object} 	render.ErrorResponse 	"Internal Server Error"
// @Router /api/v1/account/{id}/credentials [delete]
func DeleteAccountCredentials(w http.ResponseWriter, r *http.Request) {
	accountID, ok := U().ParseParamUUID(w, r, "id")
	if !ok {
		return
	}
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	_, err := clients.C().Transaction().DeleteAccountCredentials(r.Context(), &transactionpb.DeleteAccountCredentialsRequest{
		UserId:    userID,
		AccountId: accountID.String(),
	})
	if err != nil {
		zap.L().Warn("Delete account credentials", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

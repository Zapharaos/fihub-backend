package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers/render"
	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/internal/mappers"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"github.com/spf13/viper"
	"go.uber.org/zap"
	"google.golang.org/grpc/status"
)

// SetBankCredentials godoc
//
// @Id 				SetBankCredentials
//
// @Summary 		Set the Enable Banking credentials
// @Description 	Validates (GET /application at Enable Banking) and stores, encrypted, the application id and RSA private key (PEM) of the user's own Enable Banking application. The key is never returned.
// @Tags 			Bank
// @Accept 			json
// @Produce 		json
// @Param 			credentials body 	models.BankCredentialsInput true 	"application id, PEM private key, environment (sandbox|production)"
// @Security 		Bearer
// @Success 		200 {object} 	models.BankCredentialsStatus 	"credentials status"
// @Failure 		400 {object} 	render.ErrorResponse 			"Bad Request (bank-credentials-invalid, bank-private-key-invalid, bank-environment-invalid)"
// @Failure 		401 {string} 	string 							"Permission denied"
// @Failure 		503 {string} 	string 							"Enable Banking unavailable"
// @Failure 		500 {object} 	render.ErrorResponse 			"Internal Server Error"
// @Router /api/v1/bank/credentials [put]
func SetBankCredentials(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var input models.BankCredentialsInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		// the decoding error is not logged: it could quote a part of the key
		render.BadRequest(w, r, models.ErrBankCredentialsInvalid)
		return
	}
	response, err := clients.C().Transaction().SetBankCredentials(r.Context(), &transactionpb.SetBankCredentialsRequest{
		UserId: userID, ApplicationId: input.ApplicationID, PrivateKeyPem: input.PrivateKey, Environment: input.Environment,
	})
	if err != nil {
		zap.L().Warn("Set bank credentials", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, mappers.BankCredentialsStatusFromProto(response))
}

// GetBankCredentials godoc
//
// @Id 				GetBankCredentials
//
// @Summary 		Get the Enable Banking credentials status
// @Description 	Returns whether credentials are stored, the application id, environment and key hint. Never the key.
// @Tags 			Bank
// @Produce 		json
// @Security 		Bearer
// @Success 		200 {object} 	models.BankCredentialsStatus 	"credentials status"
// @Failure 		401 {string} 	string 							"Permission denied"
// @Failure 		500 {object} 	render.ErrorResponse 			"Internal Server Error"
// @Router /api/v1/bank/credentials [get]
func GetBankCredentials(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	response, err := clients.C().Transaction().GetBankCredentials(r.Context(), &transactionpb.GetBankCredentialsRequest{UserId: userID})
	if err != nil {
		zap.L().Error("Get bank credentials", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, mappers.BankCredentialsStatusFromProto(response))
}

// DeleteBankCredentials godoc
//
// @Id 				DeleteBankCredentials
//
// @Summary 		Delete the Enable Banking credentials
// @Description 	Deletes the stored credentials. The connections stay but cannot synchronize anymore.
// @Tags 			Bank
// @Security 		Bearer
// @Success 		204 {string} 	string 					"No Content"
// @Failure 		401 {string} 	string 					"Permission denied"
// @Failure 		500 {object} 	render.ErrorResponse 	"Internal Server Error"
// @Router /api/v1/bank/credentials [delete]
func DeleteBankCredentials(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if _, err := clients.C().Transaction().DeleteBankCredentials(r.Context(), &transactionpb.DeleteBankCredentialsRequest{UserId: userID}); err != nil {
		zap.L().Error("Delete bank credentials", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ListBankASPSPs godoc
//
// @Id 				ListBankASPSPs
//
// @Summary 		List the banks of a country
// @Description 	Lists the banks (ASPSPs) available through Enable Banking in a country, with their maximum consent validity.
// @Tags 			Bank
// @Produce 		json
// @Param 			country 	query 	string 	true 	"ISO 3166 alpha-2 country code"
// @Security 		Bearer
// @Success 		200 {array} 	models.BankASPSP 		"banks"
// @Failure 		400 {object} 	render.ErrorResponse 	"Bad Request (bank-country-invalid, bank-credentials-missing, bank-credentials-invalid)"
// @Failure 		401 {string} 	string 					"Permission denied"
// @Failure 		503 {string} 	string 					"Enable Banking unavailable"
// @Failure 		500 {object} 	render.ErrorResponse 	"Internal Server Error"
// @Router /api/v1/bank/aspsps [get]
func ListBankASPSPs(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	response, err := clients.C().Transaction().ListBankASPSPs(r.Context(), &transactionpb.ListBankASPSPsRequest{
		UserId: userID, Country: r.URL.Query().Get("country"),
	})
	if err != nil {
		zap.L().Warn("List banks", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, mappers.BankASPSPsFromProto(response.GetAspsps()))
}

// StartBankConnection godoc
//
// @Id 				StartBankConnection
//
// @Summary 		Connect a bank
// @Description 	Creates a pending connection asking the longest consent accepted by the bank, and returns the URL of the bank where the user authorizes the access. The bank then redirects to GET /bank/callback.
// @Tags 			Bank
// @Accept 			json
// @Produce 		json
// @Param 			connection body 	models.BankConnectionInput true 	"bank (name and country, from /bank/aspsps)"
// @Security 		Bearer
// @Success 		200 {object} 	models.BankAuthURL 		"authorization URL"
// @Failure 		400 {object} 	render.ErrorResponse 	"Bad Request (bank-aspsp-invalid, bank-country-invalid, bank-credentials-missing, bank-credentials-invalid)"
// @Failure 		401 {string} 	string 					"Permission denied"
// @Failure 		503 {string} 	string 					"Enable Banking unavailable"
// @Failure 		500 {object} 	render.ErrorResponse 	"Internal Server Error"
// @Router /api/v1/bank/connections [post]
func StartBankConnection(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var input models.BankConnectionInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		render.BadRequest(w, r, errBodyInvalid)
		return
	}
	response, err := clients.C().Transaction().StartBankConnection(r.Context(), &transactionpb.StartBankConnectionRequest{
		UserId: userID, AspspName: input.ASPSPName, AspspCountry: input.ASPSPCountry,
	})
	if err != nil {
		zap.L().Warn("Start bank connection", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, bankAuthURLFromProto(response))
}

func bankAuthURLFromProto(response *transactionpb.BankAuthResponse) models.BankAuthURL {
	result := models.BankAuthURL{URL: response.GetUrl()}
	result.ConnectionID, _ = uuid.Parse(response.GetConnectionId())
	return result
}

// ListBankConnections godoc
//
// @Id 				ListBankConnections
//
// @Summary 		List the bank connections
// @Description 	Lists the bank connections of the user with their status (pending, active, expiring, expired, revoked, error) and consent expiry.
// @Tags 			Bank
// @Produce 		json
// @Security 		Bearer
// @Success 		200 {array} 	models.BankConnection 	"connections"
// @Failure 		401 {string} 	string 					"Permission denied"
// @Failure 		500 {object} 	render.ErrorResponse 	"Internal Server Error"
// @Router /api/v1/bank/connections [get]
func ListBankConnections(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	response, err := clients.C().Transaction().ListBankConnections(r.Context(), &transactionpb.ListBankConnectionsRequest{UserId: userID})
	if err != nil {
		zap.L().Error("List bank connections", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, mappers.BankConnectionsFromProto(response.GetConnections()))
}

// RenewBankConnection godoc
//
// @Id 				RenewBankConnection
//
// @Summary 		Renew the consent of a bank connection
// @Description 	Starts a new authorization on the connection and returns the URL of the bank. At the callback the session is replaced (the previous one is revoked); accounts and history are kept.
// @Tags 			Bank
// @Produce 		json
// @Param 			id path 		string true 			"connection id"
// @Security 		Bearer
// @Success 		200 {object} 	models.BankAuthURL 		"authorization URL"
// @Failure 		400 {object} 	render.ErrorResponse 	"Bad Request (bank-credentials-missing, bank-credentials-invalid)"
// @Failure 		401 {string} 	string 					"Permission denied"
// @Failure 		404 {string} 	string 					"Not Found"
// @Failure 		503 {string} 	string 					"Enable Banking unavailable"
// @Failure 		500 {object} 	render.ErrorResponse 	"Internal Server Error"
// @Router /api/v1/bank/connections/{id}/renew [post]
func RenewBankConnection(w http.ResponseWriter, r *http.Request) {
	id, ok := U().ParseParamUUID(w, r, "id")
	if !ok {
		return
	}
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	response, err := clients.C().Transaction().RenewBankConnection(r.Context(), &transactionpb.RenewBankConnectionRequest{
		UserId: userID, Id: id.String(),
	})
	if err != nil {
		zap.L().Warn("Renew bank connection", zap.String("connection_id", id.String()), zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, bankAuthURLFromProto(response))
}

// SyncBankConnection godoc
//
// @Id 				SyncBankConnection
//
// @Summary 		Synchronize a bank connection
// @Description 	Fetches the transactions (deduplicated) and balances of the accounts of the connection.
// @Tags 			Bank
// @Produce 		json
// @Param 			id path 		string true 			"connection id"
// @Security 		Bearer
// @Success 		200 {object} 	models.BankSyncResult 	"synchronization result"
// @Failure 		400 {object} 	render.ErrorResponse 	"Bad Request (bank-session-expired, bank-credentials-missing, bank-credentials-invalid)"
// @Failure 		401 {string} 	string 					"Permission denied"
// @Failure 		404 {string} 	string 					"Not Found"
// @Failure 		503 {string} 	string 					"Enable Banking unavailable"
// @Failure 		500 {object} 	render.ErrorResponse 	"Internal Server Error"
// @Router /api/v1/bank/connections/{id}/sync [post]
func SyncBankConnection(w http.ResponseWriter, r *http.Request) {
	id, ok := U().ParseParamUUID(w, r, "id")
	if !ok {
		return
	}
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	response, err := clients.C().Transaction().SyncBankConnection(r.Context(), &transactionpb.SyncBankConnectionRequest{
		UserId: userID, Id: id.String(),
	})
	if err != nil {
		zap.L().Warn("Sync bank connection", zap.String("connection_id", id.String()), zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	result := models.BankSyncResult{Imported: int(response.GetImported()), Duplicates: int(response.GetDuplicates())}
	if response.GetConnection() != nil {
		result.Connection = mappers.BankConnectionFromProto(response.GetConnection())
	}
	render.JSON(w, r, result)
}

// DeleteBankConnection godoc
//
// @Id 				DeleteBankConnection
//
// @Summary 		Delete a bank connection
// @Description 	Revokes the session at Enable Banking and deletes the connection. Accounts and transactions are kept (archived when archive_accounts=true).
// @Tags 			Bank
// @Param 			id path 				string true 	"connection id"
// @Param 			archive_accounts query 	bool 	false 	"archive the accounts of the connection"
// @Security 		Bearer
// @Success 		204 {string} 	string 					"No Content"
// @Failure 		400 {object} 	render.ErrorResponse 	"Bad Request (archive-accounts-invalid)"
// @Failure 		401 {string} 	string 					"Permission denied"
// @Failure 		404 {string} 	string 					"Not Found"
// @Failure 		500 {object} 	render.ErrorResponse 	"Internal Server Error"
// @Router /api/v1/bank/connections/{id} [delete]
func DeleteBankConnection(w http.ResponseWriter, r *http.Request) {
	id, ok := U().ParseParamUUID(w, r, "id")
	if !ok {
		return
	}
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	archive := false
	if value := r.URL.Query().Get("archive_accounts"); value != "" {
		parsed, err := strconv.ParseBool(value)
		if err != nil {
			render.BadRequest(w, r, errors.New("archive-accounts-invalid"))
			return
		}
		archive = parsed
	}
	if _, err := clients.C().Transaction().DeleteBankConnection(r.Context(), &transactionpb.DeleteBankConnectionRequest{
		UserId: userID, Id: id.String(), ArchiveAccounts: archive,
	}); err != nil {
		zap.L().Warn("Delete bank connection", zap.String("connection_id", id.String()), zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// bankUIRedirect builds the UI page the callback redirects to
func bankUIRedirect(result, reason string) string {
	target := viper.GetString("BANK_UI_REDIRECT_URL")
	if target == "" {
		target = "http://localhost:4200/dashboard/accounts"
	}
	u, err := url.Parse(target)
	if err != nil {
		return target
	}
	query := u.Query()
	query.Set("bank", result)
	if reason != "" {
		query.Set("reason", reason)
	}
	u.RawQuery = query.Encode()
	return u.String()
}

// BankCallback godoc
//
// @Id 				BankCallback
//
// @Summary 		Callback of the bank
// @Description 	Public redirect target of the bank (declare it in the Enable Banking application). The single use state (15 min) identifies the connection and its user; the code is exchanged for a session, the accounts are linked and a first synchronization starts. Redirects to the UI with ?bank=connected or ?bank=error&reason=<code>.
// @Tags 			Bank
// @Param 			state 	query 	string 	true 	"authorization state"
// @Param 			code 	query 	string 	false 	"authorization code"
// @Param 			error 	query 	string 	false 	"error returned by the bank"
// @Success 		302 {string} 	string 	"redirect to the UI"
// @Router /api/v1/bank/callback [get]
func BankCallback(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	_, err := clients.C().Transaction().CompleteBankConnection(r.Context(), &transactionpb.CompleteBankConnectionRequest{
		State: query.Get("state"), Code: query.Get("code"), Error: query.Get("error"),
	})
	if err != nil {
		reason := "bank-connection-failed"
		if s, ok := status.FromError(err); ok && strings.HasPrefix(s.Message(), "bank-") {
			reason = s.Message()
		}
		zap.L().Warn("Complete bank connection", zap.String("reason", reason))
		http.Redirect(w, r, bankUIRedirect("error", reason), http.StatusFound)
		return
	}
	http.Redirect(w, r, bankUIRedirect("connected", ""), http.StatusFound)
}

package handlers

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/authcookie"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers/render"
	"github.com/Zapharaos/fihub-backend/gen/go/authpb"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"go.uber.org/zap"
)

var errTwoFactorInput = errors.New("two-factor-input-invalid")

// decodeTwoFactorCode reads a {"code": "..."} body
func decodeTwoFactorCode(w http.ResponseWriter, r *http.Request) (string, bool) {
	var input models.TwoFactorCodeInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.Code == "" {
		render.BadRequest(w, r, errTwoFactorInput)
		return "", false
	}
	return input.Code, true
}

// VerifyTwoFactorLogin godoc
//
//	@Id				VerifyTwoFactorLogin
//
//	@Summary		Complete a login with a second factor
//	@Description	Exchanges the challenge token returned by /auth/token and a code from the authenticator app
//	@Description	(or an unused recovery code) for a JWT. A challenge expires after 5 minutes or 5 wrong codes.
//	@Tags			Auth
//	@Accept			json
//	@Produce		json
//	@Param			request	body		models.TwoFactorLoginInput	true	"challenge and code"
//	@Success		200		{object}	models.TokenResponse		"jwt token"
//	@Failure		400		{object}	render.ErrorResponse		"Invalid code"
//	@Failure		401		{object}	render.ErrorResponse		"Challenge expired: log in again"
//	@Failure		429		{object}	render.ErrorResponse		"Too many attempts"
//	@Router			/api/v1/auth/token/2fa [post]
func VerifyTwoFactorLogin(w http.ResponseWriter, r *http.Request) {
	var input models.TwoFactorLoginInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.ChallengeToken == "" || input.Code == "" {
		render.BadRequest(w, r, errTwoFactorInput)
		return
	}

	response, err := clients.C().Auth().VerifyTwoFactorLogin(r.Context(), &authpb.VerifyTwoFactorLoginRequest{
		ChallengeToken: input.ChallengeToken,
		Code:           input.Code,
		UserAgent:      r.UserAgent(),
		IpAddress:      clientIP(r),
	})
	if err != nil {
		zap.L().Warn("VerifyTwoFactorLogin: failed", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	authcookie.Set(w, response.GetToken())
	render.JSON(w, r, models.TokenResponse{Token: response.GetToken()})
}

// GetTwoFactorStatus godoc
//
//	@Id				GetTwoFactorStatus
//
//	@Summary		Two-factor authentication status
//	@Description	Whether two-factor authentication is enabled, and the number of unused recovery codes.
//	@Tags			TwoFactor
//	@Produce		json
//	@Security		Bearer
//	@Success		200	{object}	models.TwoFactorStatus	"status"
//	@Failure		401	{string}	string					"Permission denied"
//	@Router			/api/v1/user/me/2fa [get]
func GetTwoFactorStatus(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	response, err := clients.C().Auth().GetTwoFactorStatus(r.Context(), &authpb.GetTwoFactorStatusRequest{UserId: userID})
	if err != nil {
		zap.L().Error("GetTwoFactorStatus", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	out := models.TwoFactorStatus{
		Enabled:                response.GetEnabled(),
		RecoveryCodesRemaining: int(response.GetRecoveryCodesRemaining()),
	}
	if response.GetEnabledAt() != nil {
		enabledAt := response.GetEnabledAt().AsTime()
		out.EnabledAt = &enabledAt
	}
	render.JSON(w, r, out)
}

// BeginTwoFactorSetup godoc
//
//	@Id				BeginTwoFactorSetup
//
//	@Summary		Start the two-factor authentication setup
//	@Description	Generates a new secret and its QR code (rendered by the server, no third-party service).
//	@Description	Two-factor authentication is only enabled once a code is confirmed. Calling it again replaces a pending secret.
//	@Tags			TwoFactor
//	@Produce		json
//	@Security		Bearer
//	@Success		200	{object}	models.TwoFactorSetup	"secret, otpauth URI and QR code"
//	@Failure		412	{object}	render.ErrorResponse	"Already enabled"
//	@Router			/api/v1/user/me/2fa/setup [post]
func BeginTwoFactorSetup(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	response, err := clients.C().Auth().BeginTwoFactorSetup(r.Context(), &authpb.BeginTwoFactorSetupRequest{UserId: userID})
	if err != nil {
		zap.L().Warn("BeginTwoFactorSetup", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	// The secret must not be cached by any intermediary
	w.Header().Set("Cache-Control", "no-store")
	render.JSON(w, r, models.TwoFactorSetup{
		Secret:     response.GetSecret(),
		OtpauthURI: response.GetOtpauthUri(),
		QRCode:     response.GetQrCode(),
	})
}

// ConfirmTwoFactorSetup godoc
//
//	@Id				ConfirmTwoFactorSetup
//
//	@Summary		Enable two-factor authentication
//	@Description	Confirms the setup with a code from the authenticator app and returns the recovery codes (shown once).
//	@Tags			TwoFactor
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			request	body		models.TwoFactorCodeInput		true	"authenticator code"
//	@Success		200		{object}	models.TwoFactorRecoveryCodes	"recovery codes"
//	@Failure		400		{object}	render.ErrorResponse			"Invalid code"
//	@Failure		412		{object}	render.ErrorResponse			"No pending setup, or already enabled"
//	@Router			/api/v1/user/me/2fa/setup/confirm [post]
func ConfirmTwoFactorSetup(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	code, ok := decodeTwoFactorCode(w, r)
	if !ok {
		return
	}
	response, err := clients.C().Auth().ConfirmTwoFactorSetup(r.Context(), &authpb.ConfirmTwoFactorSetupRequest{UserId: userID, Code: code})
	if err != nil {
		zap.L().Warn("ConfirmTwoFactorSetup", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	render.JSON(w, r, models.TwoFactorRecoveryCodes{RecoveryCodes: response.GetRecoveryCodes()})
}

// DisableTwoFactor godoc
//
//	@Id				DisableTwoFactor
//
//	@Summary		Disable two-factor authentication
//	@Description	Requires a code from the authenticator app or an unused recovery code. Removes the secret and the recovery codes.
//	@Tags			TwoFactor
//	@Accept			json
//	@Security		Bearer
//	@Param			request	body	models.TwoFactorCodeInput	true	"authenticator or recovery code"
//	@Success		204		"No Content"
//	@Failure		400		{object}	render.ErrorResponse	"Invalid code"
//	@Router			/api/v1/user/me/2fa/disable [post]
func DisableTwoFactor(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	code, ok := decodeTwoFactorCode(w, r)
	if !ok {
		return
	}
	if _, err := clients.C().Auth().DisableTwoFactor(r.Context(), &authpb.DisableTwoFactorRequest{UserId: userID, Code: code}); err != nil {
		zap.L().Warn("DisableTwoFactor", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// RegenerateRecoveryCodes godoc
//
//	@Id				RegenerateRecoveryCodes
//
//	@Summary		Regenerate the recovery codes
//	@Description	Invalidates every recovery code and returns new ones (shown once). Requires a code from the authenticator app.
//	@Tags			TwoFactor
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			request	body		models.TwoFactorCodeInput		true	"authenticator code"
//	@Success		200		{object}	models.TwoFactorRecoveryCodes	"recovery codes"
//	@Failure		400		{object}	render.ErrorResponse			"Invalid code"
//	@Router			/api/v1/user/me/2fa/recovery-codes [post]
func RegenerateRecoveryCodes(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	code, ok := decodeTwoFactorCode(w, r)
	if !ok {
		return
	}
	response, err := clients.C().Auth().RegenerateRecoveryCodes(r.Context(), &authpb.RegenerateRecoveryCodesRequest{UserId: userID, Code: code})
	if err != nil {
		zap.L().Warn("RegenerateRecoveryCodes", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	render.JSON(w, r, models.TwoFactorRecoveryCodes{RecoveryCodes: response.GetRecoveryCodes()})
}

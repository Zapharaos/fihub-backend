package handlers

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers/render"
	"github.com/Zapharaos/fihub-backend/gen/go/authpb"
	"github.com/Zapharaos/fihub-backend/gen/go/userpb"
	"github.com/Zapharaos/fihub-backend/internal/mappers"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"go.uber.org/zap"
)

var errEmailChangeInput = errors.New("email-change-input-invalid")

// VerifyPasswordResetTwoFactor godoc
//
//	@Id				VerifyPasswordResetTwoFactor
//
//	@Summary		Second factor of a forgotten password
//	@Description	When /auth/password/reset/otp/validate answers two_factor_required, exchanges its request_id and a code
//	@Description	from the authenticator app (or an unused recovery code) for the request_id allowing the reset.
//	@Description	The pending request expires after 15 minutes or 5 wrong codes.
//	@Tags			Auth
//	@Accept			json
//	@Produce		json
//	@Param			request	body		models.PasswordResetTwoFactorInput	true	"user, pending request and code"
//	@Success		200		{object}	models.ResponseValidateUserOtp		"final request"
//	@Failure		400		{object}	render.ErrorResponse				"Invalid code"
//	@Failure		401		{object}	render.ErrorResponse				"Request expired: start again"
//	@Failure		429		{object}	render.ErrorResponse				"Too many attempts"
//	@Router			/api/v1/auth/password/reset/otp/2fa [post]
func VerifyPasswordResetTwoFactor(w http.ResponseWriter, r *http.Request) {
	var input models.PasswordResetTwoFactorInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.UserID == "" || input.RequestID == "" || input.Code == "" {
		render.BadRequest(w, r, errTwoFactorInput)
		return
	}

	response, err := clients.C().Auth().VerifyPasswordResetTwoFactor(r.Context(), &authpb.VerifyPasswordResetTwoFactorRequest{
		UserId:    input.UserID,
		RequestId: input.RequestID,
		Code:      input.Code,
	})
	if err != nil {
		zap.L().Warn("VerifyPasswordResetTwoFactor: failed", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	render.JSON(w, r, models.ResponseValidateUserOtp{
		ExpiresAt: response.GetExpiresAt().AsTime(),
		RequestID: response.GetRequestId(),
	})
}

// GenerateEmailChangeOTP godoc
//
//	@Id				GenerateEmailChangeOTP
//
//	@Summary		Starts an email change: identity check
//	@Description	With two-factor authentication enabled, nothing is sent (method "totp": the code comes from the
//	@Description	authenticator app). Otherwise a code is sent to the current address (method "email").
//	@Tags			User
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			lang	query	string					false	"Language code"
//	@Param			request	body	models.RequestUserOtp	true	"request (json), email ignored"
//	@Success		200	{object}	models.ResponseRequestUserOtp	"ResponseRequestUserOtp"
//	@Failure		400	{object}	render.ErrorResponse	"Bad RequestUserOtp"
//	@Failure		500	{object}	render.ErrorResponse	"Internal Server Error"
//	@Router			/api/v1/user/me/email/otp [post]
func GenerateEmailChangeOTP(w http.ResponseWriter, r *http.Request) {
	generateOTP(w, r, authpb.OtpPurpose_EMAIL_CHANGE)
}

// ValidateEmailChangeOTP godoc
//
//	@Id				ValidateEmailChangeOTP
//
//	@Summary		Validates the identity check of an email change
//	@Tags			User
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			request	body	models.ValidateUserOtp	true	"request (json), identifier ignored"
//	@Success		200	{object}	models.ResponseValidateUserOtp "ResponseValidateUserOtp"
//	@Failure		400	{object}	render.ErrorResponse	"Bad ValidateUserOtp"
//	@Failure		500	{object}	render.ErrorResponse	"Internal Server Error"
//	@Router			/api/v1/user/me/email/otp/validate [post]
func ValidateEmailChangeOTP(w http.ResponseWriter, r *http.Request) {
	validateOTP(w, r, authpb.OtpPurpose_EMAIL_CHANGE)
}

// RequestEmailChange godoc
//
//	@Id				RequestEmailChange
//
//	@Summary		Sends a confirmation code to the new address
//	@Description	Requires the request_id of the identity check. Fails with email-used or email-unchanged.
//	@Tags			User
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			lang	query	string							false	"Language code"
//	@Param			request	body	models.EmailChangeRequestInput	true	"request and new address"
//	@Success		200	{object}	models.EmailChangeRequestResponse	"code expiration"
//	@Failure		400	{object}	render.ErrorResponse	"Invalid, used or unchanged email"
//	@Failure		401	{string}	string					"Permission denied"
//	@Router			/api/v1/user/me/email/request [post]
func RequestEmailChange(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var input models.EmailChangeRequestInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.RequestID == "" || input.Email == "" {
		render.BadRequest(w, r, errEmailChangeInput)
		return
	}
	userLanguage := U().ParseParamLanguage(w, r)

	response, err := clients.C().Auth().RequestEmailChange(r.Context(), &authpb.RequestEmailChangeRequest{
		UserId:    userID,
		RequestId: input.RequestID,
		Email:     input.Email,
		Language:  userLanguage.String(),
	})
	if err != nil {
		zap.L().Warn("RequestEmailChange: failed", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, models.EmailChangeRequestResponse{ExpiresAt: response.GetExpiresAt().AsTime()})
}

// ConfirmEmailChange godoc
//
//	@Id				ConfirmEmailChange
//
//	@Summary		Replaces the email with the code received at the new address
//	@Description	5 wrong codes cancel the change (email-change-expired): start again.
//	@Tags			User
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			request	body	models.EmailChangeConfirmInput	true	"code"
//	@Success		200	{object}	models.User				"updated user"
//	@Failure		400	{object}	render.ErrorResponse	"Invalid or expired code"
//	@Failure		401	{string}	string					"Permission denied"
//	@Router			/api/v1/user/me/email [put]
func ConfirmEmailChange(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var input models.EmailChangeConfirmInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.Code == "" {
		render.BadRequest(w, r, errEmailChangeInput)
		return
	}

	if _, err := clients.C().Auth().ConfirmEmailChange(r.Context(), &authpb.ConfirmEmailChangeRequest{
		UserId: userID,
		Code:   input.Code,
	}); err != nil {
		zap.L().Warn("ConfirmEmailChange: failed", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	response, err := clients.C().User().GetUser(r.Context(), &userpb.GetUserRequest{Id: userID})
	if err != nil {
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, mappers.UserFromProto(response.GetUser()))
}

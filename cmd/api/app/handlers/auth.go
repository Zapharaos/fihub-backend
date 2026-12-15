package handlers

import (
	"encoding/json"
	"errors"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/audit"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/authcookie"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers/render"
	"github.com/Zapharaos/fihub-backend/gen/go/authpb"
	"github.com/Zapharaos/fihub-backend/internal/models"
	chimw "github.com/go-chi/chi/v5/middleware"
	"go.uber.org/zap"
	"io"
	"net"
	"net/http"
)

// GetToken godoc
//
//	@Id				GetToken
//
//	@Summary		Get a JWT token (authenticate)
//	@Description	Login and get a JWT token. When the user has enabled two-factor authentication, no token is issued:
//	@Description	the response carries two_factor_required and a challenge_token to send to /auth/token/2fa with a code.
//	@Tags			Auth
//	@Accept			json
//	@Produce		json
//	@Param			user	body	models.UserWithPassword	true	"login & user (json)"
//	@Security		Bearer
//	@Success		200	{object}	models.TokenResponse	"jwt token, or two-factor challenge"
//	@Failure		400	{object}	render.ErrorResponse	"Bad PasswordRequest"
//	@Failure		401	{string}	string					"Permission denied"
//	@Failure		500	{object}	render.ErrorResponse	"Internal Server Error"
//	@Router			/api/v1/auth/token [post]
func GetToken(w http.ResponseWriter, r *http.Request) {
	var creds models.UserWithPassword

	var (
		ErrLoginInvalid = errors.New("login-invalid")
	)

	// Read the request body
	body, err := io.ReadAll(r.Body)
	if err != nil || json.Unmarshal(body, &creds) != nil {
		zap.L().Error("GetToken: invalid input", zap.Error(err))
		render.BadRequest(w, r, ErrLoginInvalid)
		return
	}

	// Validate the credentials and return the token
	response, err := clients.C().Auth().GenerateToken(r.Context(), &authpb.GenerateTokenRequest{
		Email:    creds.Email,
		Password: creds.Password,
		// Describes the session in the list of the devices
		UserAgent: r.UserAgent(),
		IpAddress: clientIP(r),
	})
	if err != nil {
		zap.L().Warn("GetToken: failed", zap.Error(err))
		render.BadRequest(w, r, ErrLoginInvalid)
		return
	}

	// Second factor required: the session is only opened by VerifyTwoFactorLogin
	if response.GetTwoFactorRequired() {
		render.JSON(w, r, models.TokenResponse{TwoFactorRequired: true, ChallengeToken: response.GetChallengeToken()})
		return
	}

	// Browser clients authenticate with the HttpOnly cookie; the token is still returned for API clients.
	authcookie.Set(w, response.Token)
	render.JSON(w, r, models.TokenResponse{Token: response.Token})
}

// Logout godoc
//
//	@Id				Logout
//
//	@Summary		Log out
//	@Description	Revokes the current session and clears the authentication cookie.
//	@Tags			Auth
//	@Success		204	"No Content"
//	@Router			/api/v1/auth/logout [post]
func Logout(w http.ResponseWriter, r *http.Request) {
	audit.SetUser(r, logoutSession(r))
	authcookie.Clear(w)
	w.WriteHeader(http.StatusNoContent)
}

func generateOTP(w http.ResponseWriter, r *http.Request, purpose authpb.OtpPurpose) {
	// Parse request body
	var requestUserOtp models.RequestUserOtp
	err := json.NewDecoder(r.Body).Decode(&requestUserOtp)
	if err != nil {
		zap.L().Warn("RequestUserOtp json decode", zap.Error(err))
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	// Retrieve user language from query parameters
	userLanguage := U().ParseParamLanguage(w, r)

	identifier := requestUserOtp.Email
	if identifier == "" || authenticatedPurpose(purpose) {
		// Try to get userID from context
		userID, ok := U().GetUserIDFromContext(r)
		if !ok || userID == "" {
			zap.L().Warn("generateOTP: missing identifier")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		identifier = userID
	}

	// Generate OTP
	response, err := clients.C().Auth().GenerateOTP(r.Context(), &authpb.GenerateOTPRequest{
		Identifier: identifier,
		Language:   userLanguage.String(),
		Purpose:    purpose,
	})
	// Handle errors during OTP generation
	if err != nil {
		zap.L().Error("Generate OTP", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	// Return user ID and expires_at in JSON response
	render.JSON(w, r, models.ResponseRequestUserOtp{
		Method:     response.GetMethod(),
		Error:      response.GetError(),
		ExpiresAt:  response.GetExpiresAt().AsTime(),
		Identifier: response.GetIdentifier(),
	})
}

func validateOTP(w http.ResponseWriter, r *http.Request, purpose authpb.OtpPurpose) {
	// Parse request body
	var validateUserOtp models.ValidateUserOtp
	err := json.NewDecoder(r.Body).Decode(&validateUserOtp)
	if err != nil {
		zap.L().Warn("ValidateUserOtp json decode", zap.Error(err))
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	// The operations of an authenticated user only ever apply to that user
	if authenticatedPurpose(purpose) {
		userID, ok := U().GetUserIDFromContext(r)
		if !ok || userID == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		validateUserOtp.Identifier = userID
	}

	// Validate OTP
	response, err := clients.C().Auth().ValidateOTP(r.Context(), &authpb.ValidateOTPRequest{
		Identifier: validateUserOtp.Identifier,
		Otp:        validateUserOtp.Otp,
		Purpose:    purpose,
	})
	if err != nil {
		zap.L().Error("Validate OTP", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	render.JSON(w, r, models.ResponseValidateUserOtp{
		ExpiresAt:         response.GetExpiresAt().AsTime(),
		RequestID:         response.GetRequestId(),
		TwoFactorRequired: response.GetTwoFactorRequired(),
	})
}

// authenticatedPurpose reports whether an OTP purpose is an operation of the logged-in user (identifier = their ID)
func authenticatedPurpose(purpose authpb.OtpPurpose) bool {
	return purpose == authpb.OtpPurpose_PASSWORD_CHANGE || purpose == authpb.OtpPurpose_EMAIL_CHANGE
}

// GenerateSignupOTP godoc
//
//	@Id				GenerateSignupOTP
//
//	@Summary		Starts verification process for new user
//	@Description	Handles OTP for the user with the provided email.
//	@Tags			Auth
//	@Accept			json
//	@Produce		json
//	@Param			lang	query	string					false	"Language code"
//	@Param			request	body	models.RequestUserOtp	true	"request (json)"
//	@Success		200	{object}	models.ResponseRequestUserOtp	"ResponseRequestUserOtp"
//	@Failure		400	{object}	render.ErrorResponse	"Bad RequestUserOtp"
//	@Failure		500	{object}	render.ErrorResponse	"Internal Server Error"
//	@Router			/api/v1/auth/register/otp [post]
func GenerateSignupOTP(w http.ResponseWriter, r *http.Request) {
	generateOTP(w, r, authpb.OtpPurpose_USER_SIGNUP)
}

// GenerateForgottenPasswordOTP godoc
//
//	@Id				GenerateForgottenPasswordOTP
//
//	@Summary		Starts password reset process for user
//	@Description	Handles OTP for the user with the provided email.
//	@Tags			Auth
//	@Accept			json
//	@Produce		json
//	@Param			lang	query	string					false	"Language code"
//	@Param			request	body	models.RequestUserOtp	true	"request (json)"
//	@Success		200	{object}	models.ResponseRequestUserOtp	"ResponseRequestUserOtp"
//	@Failure		400	{object}	render.ErrorResponse	"Bad RequestUserOtp"
//	@Failure		500	{object}	render.ErrorResponse	"Internal Server Error"
//	@Router			/api/v1/auth/password/reset/otp [post]
func GenerateForgottenPasswordOTP(w http.ResponseWriter, r *http.Request) {
	generateOTP(w, r, authpb.OtpPurpose_PASSWORD_RESET)
}

// GenerateChangePasswordOTP godoc
//
//	@Id				GenerateChangePasswordOTP
//
//	@Summary		Starts password change process for user
//	@Description	Handles OTP for the user with the provided email.
//	@Tags			Auth
//	@Accept			json
//	@Produce		json
//	@Security 		Bearer
//	@Param			lang	query	string					false	"Language code"
//	@Param			request	body	models.RequestUserOtp	true	"request (json)"
//	@Success		200	{object}	models.ResponseRequestUserOtp	"ResponseRequestUserOtp"
//	@Failure		400	{object}	render.ErrorResponse	"Bad RequestUserOtp"
//	@Failure		500	{object}	render.ErrorResponse	"Internal Server Error"
//	@Router			/api/v1/user/me/password/otp [post]
func GenerateChangePasswordOTP(w http.ResponseWriter, r *http.Request) {
	generateOTP(w, r, authpb.OtpPurpose_PASSWORD_CHANGE)
}

// ValidateSignupOTP godoc
//
//	@Id				ValidateSignupOTP
//
//	@Summary		Validates OTP verification process for new user and activates account
//	@Description	Handles OTP for the user with the provided email.
//	@Tags			Auth
//	@Accept			json
//	@Produce		json
//	@Param			request	body	models.ValidateUserOtp	true	"request (json)"
//	@Success		200	{object}	models.ResponseValidateUserOtp "ResponseValidateUserOtp"
//	@Failure		400	{object}	render.ErrorResponse	"Bad ValidateUserOtp"
//	@Failure		500	{object}	render.ErrorResponse	"Internal Server Error"
//	@Router			/api/v1/auth/register/otp/validate [post]
func ValidateSignupOTP(w http.ResponseWriter, r *http.Request) {
	validateOTP(w, r, authpb.OtpPurpose_USER_SIGNUP)
}

// ValidateForgottenPasswordOTP godoc
//
//	@Id				ValidateForgottenPasswordOTP
//
//	@Summary		Validates password reset OTP process for user
//	@Description	Handles OTP for the user with the provided email.
//	@Tags			Auth
//	@Accept			json
//	@Produce		json
//	@Param			request	body	models.ValidateUserOtp	true	"request (json)"
//	@Success		200	{object}	models.ResponseValidateUserOtp "ResponseValidateUserOtp"
//	@Failure		400	{object}	render.ErrorResponse	"Bad ValidateUserOtp"
//	@Failure		500	{object}	render.ErrorResponse	"Internal Server Error"
//	@Router			/api/v1/auth/password/reset/otp/validate [post]
func ValidateForgottenPasswordOTP(w http.ResponseWriter, r *http.Request) {
	validateOTP(w, r, authpb.OtpPurpose_PASSWORD_RESET)
}

// ValidateChangePasswordOTP godoc
//
//	@Id				ValidateChangePasswordOTP
//
//	@Summary		Validates password change OTP process for user
//	@Description	Handles OTP for the user with the provided email.
//	@Tags			Auth
//	@Accept			json
//	@Produce		json
//	@Security 		Bearer
//	@Param			request	body	models.ValidateUserOtp	true	"request (json)"
//	@Success		200	{object}	models.ResponseValidateUserOtp "ResponseValidateUserOtp"
//	@Failure		400	{object}	render.ErrorResponse	"Bad ValidateUserOtp"
//	@Failure		500	{object}	render.ErrorResponse	"Internal Server Error"
//	@Router			/api/v1/user/me/password/otp/validate [post]
func ValidateChangePasswordOTP(w http.ResponseWriter, r *http.Request) {
	validateOTP(w, r, authpb.OtpPurpose_PASSWORD_CHANGE)
}

// ResetForgottenPassword
//
// @Id ResetForgottenPassword
//
// @Summary Resets the user password
// @Description Executes it as part of forgotten password OTP auth process
//
//	@Tags			Auth
//	@Accept			json
//	@Produce		json
//	@Param			request	body	models.UserInputResetPassword	true	"request (json)"
//	@Success		200	{object}	string					"OK"
//	@Failure		400	{object}	render.ErrorResponse	"Bad UserInputResetPassword"
//	@Failure		500	{object}	render.ErrorResponse	"Internal Server Error"
//	@Router			/api/v1/auth/password/reset [put]
func ResetForgottenPassword(w http.ResponseWriter, r *http.Request) {
	// Parse request body
	var inputResetPassword models.UserInputResetPassword
	err := json.NewDecoder(r.Body).Decode(&inputResetPassword)
	if err != nil {
		zap.L().Warn("UserInputResetPassword json decode", zap.Error(err))
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	audit.SetUser(r, inputResetPassword.UserID.String())

	// Completes request and updates the user password
	_, err = clients.C().Auth().ResetForgottenPassword(r.Context(), &authpb.ResetForgottenPasswordRequest{
		RequestId:    inputResetPassword.OtpRequestID.String(),
		UserId:       inputResetPassword.UserID.String(),
		Password:     inputResetPassword.Password,
		Confirmation: inputResetPassword.Confirmation,
	})
	if err != nil {
		zap.L().Error("ResetForgottenPassword", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	render.OK(w, r)
}

// SubmitChangePassword
//
// @Id SubmitChangePassword
//
// @Summary Resets the user password
// @Description Executes it as part of user settings change OTP auth process
//
//	@Tags			Auth
//	@Accept			json
//	@Produce		json
//	@Security 		Bearer
//	@Param			request	body	models.UserInputChangePassword	true	"request (json)"
//	@Success		200	{object}	string					"OK"
//	@Failure		400	{object}	render.ErrorResponse	"Bad UserInputChangePassword"
//	@Failure		500	{object}	render.ErrorResponse	"Internal Server Error"
//	@Router			/api/v1/user/me/password [put]
func SubmitChangePassword(w http.ResponseWriter, r *http.Request) {
	// Parse request body
	var inputChangePassword models.UserInputChangePassword
	err := json.NewDecoder(r.Body).Decode(&inputChangePassword)
	if err != nil {
		zap.L().Warn("UserInputChangePassword json decode", zap.Error(err))
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	// Update the user password
	_, err = clients.C().Auth().UpdatePassword(r.Context(), &authpb.UpdatePasswordRequest{
		UserId:       inputChangePassword.UserID.String(),
		RequestId:    inputChangePassword.OtpRequestID.String(),
		Password:     inputChangePassword.Password,
		Confirmation: inputChangePassword.Confirmation,
	})
	if err != nil {
		zap.L().Error("UpdatePassword", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	render.OK(w, r)
}

// RegisterUser
//
// @Id RegisterUser
//
// @Summary Registers the user
// @Description Executes it as part of user creation OTP auth process
//
//	@Tags			Auth
//	@Accept			json
//	@Produce		json
//	@Param			request	body	models.UserInputCreate	true	"request (json)"
//	@Success		200	{object}	string					"OK"
//	@Failure		400	{object}	render.ErrorResponse	"Bad UserInputCreate"
//	@Failure		500	{object}	render.ErrorResponse	"Internal Server Error"
//	@Router			/api/v1/auth/register [post]
func RegisterUser(w http.ResponseWriter, r *http.Request) {
	// Parse request body
	var userInputCreate models.UserInputCreate
	err := json.NewDecoder(r.Body).Decode(&userInputCreate)
	if err != nil {
		zap.L().Warn("User json decode", zap.Error(err))
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	// Update the user password
	_, err = clients.C().Auth().CreateUser(r.Context(), &authpb.CreateUserRequest{
		RequestId:    userInputCreate.OtpRequestID.String(),
		Email:        userInputCreate.Email,
		Password:     userInputCreate.Password,
		Confirmation: userInputCreate.Confirmation,
		Checkbox:     userInputCreate.Checkbox,
		FirstName:    userInputCreate.FirstName,
		LastName:     userInputCreate.LastName,
	})
	if err != nil {
		zap.L().Error("CreateUser", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	render.OK(w, r)
}

// clientIP returns the client IP resolved by the router (trusted proxies only), else the TCP peer address
func clientIP(r *http.Request) string {
	if ip := chimw.GetClientIP(r.Context()); ip != "" {
		return ip
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

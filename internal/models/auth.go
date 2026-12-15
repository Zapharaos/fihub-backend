package models

import (
	"github.com/google/uuid"
	"time"
)

// RequestUserOtp represents the request for a user otp
type RequestUserOtp struct {
	Email string `json:"email"`
}

// ResponseRequestUserOtp represents the response for a user otp request
type ResponseRequestUserOtp struct {
	// Method is where the code comes from: "email" (sent by email) or "totp" (the user's authenticator app,
	// when two-factor authentication is enabled; no email is sent and expires_at is empty)
	Method     string    `json:"method,omitempty" enums:"email,totp"`
	Error      string    `json:"error,omitempty"`
	ExpiresAt  time.Time `json:"expires_at,omitempty"`
	Identifier string    `json:"identifier"`
}

// ValidateUserOtp represents the request for validating a user otp
type ValidateUserOtp struct {
	Identifier string `json:"identifier"`
	Otp        string `json:"otp"`
}

// ResponseValidateUserOtp represents the response for a user otp validation
type ResponseValidateUserOtp struct {
	ExpiresAt time.Time `json:"expires_at,omitempty"`
	RequestID string    `json:"request_id"`
}

type UserInputResetPassword struct {
	UserID       uuid.UUID `json:"user_id"`
	OtpRequestID uuid.UUID `json:"otp_request_id"`
	Password     string    `json:"password"`
	Confirmation string    `json:"confirmation"`
}

type UserInputChangePassword struct {
	UserID       uuid.UUID `json:"user_id"`
	OtpRequestID uuid.UUID `json:"otp_request_id"`
	Password     string    `json:"password"`
	Confirmation string    `json:"confirmation"`
}

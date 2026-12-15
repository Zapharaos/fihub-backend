package models

import (
	"errors"
	"github.com/Zapharaos/go-at"
	"github.com/google/uuid"
	"time"
)

var (
	ErrEmailRequired        = errors.New("email-required")
	ErrEmailInvalid         = errors.New("email-invalid")
	ErrCheckboxInvalid      = errors.New("checkbox-invalid")
	ErrPasswordRequired     = errors.New("password-required")
	ErrPasswordInvalid      = errors.New("password-invalid")
	ErrConfirmationRequired = errors.New("confirmation-required")
	ErrConfirmationInvalid  = errors.New("confirmation-invalid")
	ErrCurrencyInvalid      = errors.New("currency-invalid")
	ErrAvatarTooLarge       = errors.New("avatar-too-large")
	ErrAvatarInvalidType    = errors.New("avatar-invalid-type")
)

const (
	// NameMaxLength is the maximum length of a first or last name
	NameMaxLength = 100
	// AvatarMaxBytes is the maximum size of a profile picture
	AvatarMaxBytes    = 5 << 20
	PasswordMinLength = 8
	PasswordMaxLength = 64
)

// UserInputCreate extends UserInputPassword with a checkbox
type UserInputCreate struct {
	UserInputPassword
	Checkbox     bool      `json:"checkbox"`
	OtpRequestID uuid.UUID `json:"otp_request_id"`
}

// UserInputPassword extends UserWithPassword with a password-confirmation
type UserInputPassword struct {
	UserWithPassword
	Confirmation string `json:"confirmation"`
}

// UserWithPassword extends User with a password field for authentication purposes
type UserWithPassword struct {
	User
	Password string `json:"password" db:"password"`
}

// User represents a User entity in the system
type User struct {
	ID        uuid.UUID `json:"ID" db:"id"`
	Email     string    `json:"email" db:"email"`
	CreatedAt time.Time `json:"created_at" db:"created_at"`
	UpdatedAt time.Time `json:"updated_at" db:"updated_at"`

	FirstName        string     `json:"first_name" db:"first_name"`
	LastName         string     `json:"last_name" db:"last_name"`
	AnalysisCurrency string     `json:"analysis_currency" db:"analysis_currency"`
	HideAmounts      bool       `json:"hide_amounts" db:"hide_amounts"`
	HasAvatar        bool       `json:"has_avatar" db:"has_avatar"`
	AvatarUpdatedAt  *time.Time `json:"avatar_updated_at" db:"avatar_updated_at"`

	// Alert preferences (see UserPreferences)
	AlertMoveThreshold   float64 `json:"alert_move_threshold" db:"alert_move_threshold" example:"5"`
	AlertStrongMove      bool    `json:"alert_strong_move" db:"alert_strong_move"`
	AlertSyncBroken      bool    `json:"alert_sync_broken" db:"alert_sync_broken"`
	AlertMissingPrice    bool    `json:"alert_missing_price" db:"alert_missing_price"`
	AlertConsentExpiring bool    `json:"alert_consent_expiring" db:"alert_consent_expiring"`
	// Periodic portfolio recaps (opt-in)
	RecapDaily   bool `json:"recap_daily" db:"recap_daily"`
	RecapWeekly  bool `json:"recap_weekly" db:"recap_weekly"`
	RecapMonthly bool `json:"recap_monthly" db:"recap_monthly"`
	RecapYearly  bool `json:"recap_yearly" db:"recap_yearly"`

	// DateFormat is the date display format (see DateFormats)
	DateFormat string `json:"date_format" db:"date_format" example:"auto"`
}

// UserPreferences are the display and analysis preferences of a user (nil fields are left unchanged)
type UserPreferences struct {
	AnalysisCurrency *string `json:"analysis_currency"`
	HideAmounts      *bool   `json:"hide_amounts"`

	// AlertMoveThreshold is the daily move (percent, ]0, 100]) of a position or of the portfolio raising an alert
	AlertMoveThreshold *float64 `json:"alert_move_threshold" example:"5"`
	// Toggles of the alert kinds
	AlertStrongMove      *bool `json:"alert_strong_move"`
	AlertSyncBroken      *bool `json:"alert_sync_broken"`
	AlertMissingPrice    *bool `json:"alert_missing_price"`
	AlertConsentExpiring *bool `json:"alert_consent_expiring"`
	// Toggles of the periodic portfolio recaps
	RecapDaily   *bool `json:"recap_daily"`
	RecapWeekly  *bool `json:"recap_weekly"`
	RecapMonthly *bool `json:"recap_monthly"`
	RecapYearly  *bool `json:"recap_yearly"`

	// DateFormat is the date display format: auto (follow the language), dmy, mdy, ymd or long
	DateFormat *string `json:"date_format" example:"dmy"`
}

// DefaultAlertMoveThreshold is the default daily move (percent) raising a strong move alert
const DefaultAlertMoveThreshold = 5.0

// ErrAlertThresholdInvalid is returned when the alert move threshold is not in ]0, 100]
var ErrAlertThresholdInvalid = errors.New("alert-threshold-invalid")

// IsValidAlertMoveThreshold indicates whether a move threshold (percent) is in ]0, 100]
func IsValidAlertMoveThreshold(threshold float64) bool {
	return threshold > 0 && threshold <= 100
}

// DateFormats are the accepted date display formats ("auto" follows the language)
var DateFormats = []string{"auto", "dmy", "mdy", "ymd", "long"}

// ErrDateFormatInvalid is returned when the date format is not one of DateFormats
var ErrDateFormatInvalid = errors.New("date-format-invalid")

// IsValidDateFormat indicates whether a date format is one of DateFormats
func IsValidDateFormat(format string) bool {
	for _, f := range DateFormats {
		if f == format {
			return true
		}
	}
	return false
}

// UserAvatar is the profile picture of a user
type UserAvatar struct {
	MimeType  string    `db:"mime_type"`
	Data      []byte    `db:"data"`
	UpdatedAt time.Time `db:"updated_at"`
}

type Users []User

// IsValid checks if a User is valid and has no missing mandatory PGFields
// * Email must not be empty
// * Email must not be valid
func (u User) IsValid() (bool, error) {
	if u.Email == "" {
		return false, ErrEmailRequired
	}
	if !goat.IsEmailValid(u.Email) {
		return false, ErrEmailInvalid
	}
	if len([]rune(u.FirstName)) > NameMaxLength || len([]rune(u.LastName)) > NameMaxLength {
		return false, ErrNameInvalid
	}
	return true, nil
}

// IsValid checks if a User with password is valid and has no missing mandatory PGFields
// * User must be valid (see User struct)
// * Password must not be valid (see isValidPassword function)
func (u UserWithPassword) IsValid() (bool, error) {
	if ok, err := u.User.IsValid(); !ok {
		return false, err
	}
	return isValidPassword(u.Password)
}

// IsValid checks if a User input is valid and has no missing mandatory PGFields
// * UserWithPassword must be valid (see UserWithPassword struct)
// * Confirmation must not be valid (see isValidConfirmation function)
func (u UserInputPassword) IsValid() (bool, error) {
	if ok, err := u.UserWithPassword.IsValid(); !ok {
		return false, err
	}
	return isValidConfirmation(u.Password, u.Confirmation)
}

// IsValid checks if a User input is valid and has no missing mandatory PGFields
// * UserInputPassword must be valid (see UserInputPassword struct)
// * Checkbox must be true
func (u UserInputCreate) IsValid() (bool, error) {
	if ok, err := u.UserInputPassword.IsValid(); !ok {
		return false, err
	}
	if !u.Checkbox {
		return false, ErrCheckboxInvalid
	}
	return true, nil
}

// isValidPassword checks if a password is valid
// * Password must not be empty
// * Password must not be shorter than 8 characters
// * Password must not be longer than 64 characters
func isValidPassword(password string) (bool, error) {
	if password == "" {
		return false, ErrPasswordRequired
	}
	if len(password) < PasswordMinLength {
		return false, ErrPasswordInvalid
	}
	if len(password) > PasswordMaxLength {
		return false, ErrPasswordInvalid
	}
	return true, nil
}

// isValidConfirmation checks if a password and a confirmation are valid
// * Confirmation must not be empty
// * Confirmation must be equal to password
func isValidConfirmation(password, confirmation string) (bool, error) {
	if confirmation == "" {
		return false, ErrConfirmationRequired
	}
	if confirmation != password {
		return false, ErrConfirmationInvalid
	}
	return true, nil
}

// IsValidPassword checks if a User input password is valid
// * Password must not be valid (see isValidPassword function)
// * Confirmation must not be valid (see isValidConfirmation function)
func (u UserInputPassword) IsValidPassword() (bool, error) {
	if ok, err := isValidPassword(u.Password); !ok {
		return false, err
	}
	if ok, err := isValidConfirmation(u.Password, u.Confirmation); !ok {
		return false, err
	}
	return true, nil
}

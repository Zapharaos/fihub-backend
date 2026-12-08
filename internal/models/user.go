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
}

// UserPreferences are the display and analysis preferences of a user (nil fields are left unchanged)
type UserPreferences struct {
	AnalysisCurrency *string `json:"analysis_currency"`
	HideAmounts      *bool   `json:"hide_amounts"`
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

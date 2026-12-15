package render

import (
	"encoding/json"
	"errors"
	"github.com/Zapharaos/fihub-backend/internal/i18n"
	"github.com/spf13/viper"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"net/http"
)

var (
	TitleInternalServerError = "Internal Server Error - Please contact the administrator."
	TitleBadRequest          = "Bad Request - Please check your request."
	TitleNotFound            = "Not Found - The requested resource was not found."
	TitleConflict            = "Conflict - The request conflicts with the current state of the resource."
)

type ErrorResponse struct {
	Title   string `json:"title"`
	Message string `json:"message"`
	// LocalizedMessage is the message translated in the language of the request (lang query parameter or
	// Accept-Language header), when the message is a known error code
	LocalizedMessage string `json:"localized_message,omitempty"`
}

// localize translates an error code in the language of the request ("" when there is no translation)
func localize(r *http.Request, code string) string {
	if r == nil || code == "" {
		return ""
	}
	return i18n.T(i18n.Negotiate(r), "error."+code, "", nil)
}

type CountResponse struct {
	Count int64 `json:"count"`
}

// Error returns an HTTP status 500 with a specific error message
func Error(w http.ResponseWriter, r *http.Request, err error, message string) {
	resp := ErrorResponse{Title: TitleInternalServerError}
	if err != nil {
		detail := err.Error()
		if message != "" {
			detail = message + ": " + detail
		}
		zap.L().Error("Internal server error", zap.String("detail", detail))
		// Internal error details (paths, SQL, upstream messages) are only exposed outside production
		if viper.GetString("APP_ENV") != "production" {
			resp.Message = detail
		}
	}
	w.WriteHeader(http.StatusInternalServerError)
	JSON(w, r, resp)
}

// BadRequest returns an HTTP status 400 with a specific error message
func BadRequest(w http.ResponseWriter, r *http.Request, err error) {
	resp := ErrorResponse{Title: TitleBadRequest}
	if err != nil {
		zap.L().Debug("Bad Request", zap.Error(err))
		resp.Message = err.Error()
		resp.LocalizedMessage = localize(r, resp.Message)
	}
	w.WriteHeader(http.StatusBadRequest)
	JSON(w, r, resp)
}

// OK returns an HTTP status 200 with an empty body
func OK(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
}

// NotImplemented returns an HTTP status 501
func NotImplemented(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusNotImplemented)
	JSON(w, r, map[string]interface{}{"message": "Not Implemented"})
}

// JSON try to encode an interface and returns it in a specific ResponseWriter (or returns an internal api error)
func JSON(w http.ResponseWriter, r *http.Request, data interface{}) {
	err := json.NewEncoder(w).Encode(data)
	if err != nil {
		zap.L().Error("Render JSON encode", zap.Error(err))
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	OK(w, r)
}

// NotFound returns an HTTP status 404 with a specific error message
func NotFound(w http.ResponseWriter, r *http.Request, err error) {
	resp := ErrorResponse{Title: TitleNotFound}
	if err != nil {
		zap.L().Debug("Not Found", zap.Error(err))
		resp.Message = err.Error()
		resp.LocalizedMessage = localize(r, resp.Message)
	}
	w.WriteHeader(http.StatusNotFound)
	JSON(w, r, resp)
}

// Conflict returns an HTTP status 409 with a specific error message
func Conflict(w http.ResponseWriter, r *http.Request, err error) {
	resp := ErrorResponse{Title: TitleConflict}
	if err != nil {
		zap.L().Debug("Conflict", zap.Error(err))
		resp.Message = err.Error()
		resp.LocalizedMessage = localize(r, resp.Message)
	}
	w.WriteHeader(http.StatusConflict)
	JSON(w, r, resp)
}

// Count returns an HTTP status 200 with a JSON object containing the count (CountResponse)
func Count(w http.ResponseWriter, r *http.Request, count int64) {
	JSON(w, r, CountResponse{Count: count})
}

// ErrorCodesCodeToHttpCode converts gRPC error codes to HTTP status codes
func ErrorCodesCodeToHttpCode(w http.ResponseWriter, r *http.Request, err error) {
	if s, ok := status.FromError(err); ok {
		switch s.Code() {
		case codes.FailedPrecondition:
			BadRequest(w, r, errors.New(s.Message()))
			return
		case codes.AlreadyExists:
			BadRequest(w, r, errors.New(s.Message()))
			return
		case codes.Aborted:
			Conflict(w, r, errors.New(s.Message()))
			return
		case codes.InvalidArgument:
			BadRequest(w, r, errors.New(s.Message()))
			return
		case codes.NotFound:
			w.WriteHeader(http.StatusNotFound)
			return
		case codes.PermissionDenied, codes.Unauthenticated:
			w.WriteHeader(http.StatusUnauthorized)
			return
		case codes.Unavailable:
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		case codes.ResourceExhausted:
			w.WriteHeader(http.StatusTooManyRequests)
			return
		case codes.Internal:
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
	}
	w.WriteHeader(http.StatusInternalServerError)
}

// TooLarge returns an HTTP status 413 with a specific error message
func TooLarge(w http.ResponseWriter, r *http.Request, err error) {
	resp := ErrorResponse{Title: "Payload Too Large - The request is too large."}
	if err != nil {
		zap.L().Debug("Payload Too Large", zap.Error(err))
		resp.Message = err.Error()
		resp.LocalizedMessage = localize(r, resp.Message)
	}
	w.WriteHeader(http.StatusRequestEntityTooLarge)
	JSON(w, r, resp)
}

// UnsupportedMediaType returns an HTTP status 415 with a specific error message
func UnsupportedMediaType(w http.ResponseWriter, r *http.Request, err error) {
	resp := ErrorResponse{Title: "Unsupported Media Type - The format of the request is not supported."}
	if err != nil {
		zap.L().Debug("Unsupported Media Type", zap.Error(err))
		resp.Message = err.Error()
		resp.LocalizedMessage = localize(r, resp.Message)
	}
	w.WriteHeader(http.StatusUnsupportedMediaType)
	JSON(w, r, resp)
}

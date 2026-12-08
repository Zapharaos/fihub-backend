package handlers

import (
	"net/http"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/authcookie"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers/render"
	"github.com/Zapharaos/fihub-backend/gen/go/authpb"
	"github.com/Zapharaos/fihub-backend/internal/app"
	"github.com/Zapharaos/fihub-backend/internal/mappers"
	"go.uber.org/zap"
)

// sessionIDFromContext returns the ID of the session of the request (empty for legacy tokens and personal access tokens)
func sessionIDFromContext(r *http.Request) string {
	id, _ := r.Context().Value(app.ContextKeySessionID).(string)
	return id
}

// ListSessions godoc
//
//	@Id				ListSessions
//
//	@Summary		List the sessions of the authenticated user
//	@Description	Lists the active login sessions (devices) of the authenticated user, most recent activity first. The session of the request is flagged as current.
//	@Tags			Session
//	@Produce		json
//	@Security		Bearer
//	@Success		200	{array}		models.Session			"sessions"
//	@Failure		401	{string}	string					"Permission denied"
//	@Failure		500	{object}	render.ErrorResponse	"Internal Server Error"
//	@Router			/api/v1/user/me/sessions [get]
func ListSessions(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	response, err := clients.C().Auth().ListSessions(r.Context(), &authpb.ListSessionsRequest{
		UserId:           userID,
		CurrentSessionId: sessionIDFromContext(r),
	})
	if err != nil {
		zap.L().Error("List sessions", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	render.JSON(w, r, mappers.SessionsFromProto(response.GetSessions()))
}

// RevokeSession godoc
//
//	@Id				RevokeSession
//
//	@Summary		Revoke a session
//	@Description	Revokes a session of the authenticated user: its token is immediately rejected. The current session cannot be revoked here (log out instead).
//	@Tags			Session
//	@Param			id	path	string	true	"session ID"
//	@Security		Bearer
//	@Success		204	"No Content"
//	@Failure		400	{object}	render.ErrorResponse	"Bad Request (current-session)"
//	@Failure		401	{string}	string					"Permission denied"
//	@Failure		404	{string}	string					"Session not found"
//	@Failure		500	{object}	render.ErrorResponse	"Internal Server Error"
//	@Router			/api/v1/user/me/sessions/{id} [delete]
func RevokeSession(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	sessionID, ok := U().ParseParamUUID(w, r, "id")
	if !ok {
		return
	}
	if sessionID.String() == sessionIDFromContext(r) {
		render.BadRequest(w, r, errCurrentSession)
		return
	}

	_, err := clients.C().Auth().RevokeSession(r.Context(), &authpb.RevokeSessionRequest{
		UserId:    userID,
		SessionId: sessionID.String(),
	})
	if err != nil {
		zap.L().Error("Revoke session", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// RevokeOtherSessions godoc
//
//	@Id				RevokeOtherSessions
//
//	@Summary		Revoke every other session
//	@Description	Revokes every session of the authenticated user but the current one.
//	@Tags			Session
//	@Produce		json
//	@Security		Bearer
//	@Success		200	{object}	render.CountResponse	"number of revoked sessions"
//	@Failure		401	{string}	string					"Permission denied"
//	@Failure		500	{object}	render.ErrorResponse	"Internal Server Error"
//	@Router			/api/v1/user/me/sessions [delete]
func RevokeOtherSessions(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	response, err := clients.C().Auth().RevokeOtherSessions(r.Context(), &authpb.RevokeOtherSessionsRequest{
		UserId:           userID,
		CurrentSessionId: sessionIDFromContext(r),
	})
	if err != nil {
		zap.L().Error("Revoke other sessions", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	render.Count(w, r, response.GetRevoked())
}

// logoutSession closes the session of the token carried by the cookie, best effort
func logoutSession(r *http.Request) string {
	token := authcookie.Get(r)
	if token == "" {
		return ""
	}
	response, err := clients.C().Auth().ValidateToken(r.Context(), &authpb.ValidateTokenRequest{Token: token})
	if err != nil || response.GetSessionId() == "" {
		return ""
	}
	if _, err = clients.C().Auth().RevokeSession(r.Context(), &authpb.RevokeSessionRequest{
		UserId:    response.GetUserId(),
		SessionId: response.GetSessionId(),
	}); err != nil {
		zap.L().Warn("Logout: cannot revoke the session", zap.Error(err))
	}
	return response.GetUserId()
}

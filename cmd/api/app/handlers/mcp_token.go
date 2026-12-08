package handlers

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers/render"
	"github.com/Zapharaos/fihub-backend/gen/go/authpb"
	"github.com/Zapharaos/fihub-backend/internal/mappers"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"go.uber.org/zap"
)

var errCurrentSession = errors.New("current-session")

// MCPTokenRequest is the body of a token creation
type MCPTokenRequest struct {
	Name string `json:"name" example:"Claude Desktop"`
	// ExpiresDays is the lifetime in days: 0 never expires, omitted 90 days (max 365)
	ExpiresDays *int32 `json:"expires_days" example:"90"`
}

// ListMCPTokens godoc
//
//	@Id				ListMCPTokens
//
//	@Summary		List the MCP tokens of the authenticated user
//	@Description	Lists the active personal access tokens (metadata only: the token itself is never returned again).
//	@Tags			MCP
//	@Produce		json
//	@Security		Bearer
//	@Success		200	{array}		models.MCPToken			"tokens"
//	@Failure		401	{string}	string					"Permission denied"
//	@Failure		500	{object}	render.ErrorResponse	"Internal Server Error"
//	@Router			/api/v1/user/me/mcp/tokens [get]
func ListMCPTokens(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	response, err := clients.C().Auth().ListMCPTokens(r.Context(), &authpb.ListMCPTokensRequest{UserId: userID})
	if err != nil {
		zap.L().Error("List MCP tokens", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	render.JSON(w, r, mappers.MCPTokensFromProto(response.GetTokens()))
}

// CreateMCPToken godoc
//
//	@Id				CreateMCPToken
//
//	@Summary		Create an MCP token
//	@Description	Creates a personal access token for MCP clients (use it as a Bearer token). The token is returned once and cannot be retrieved later.
//	@Tags			MCP
//	@Accept			json
//	@Produce		json
//	@Param			token	body	handlers.MCPTokenRequest	true	"name and optional lifetime (json)"
//	@Security		Bearer
//	@Success		200	{object}	models.MCPTokenCreated	"created token (shown once)"
//	@Failure		400	{object}	render.ErrorResponse	"Bad Request"
//	@Failure		401	{string}	string					"Permission denied"
//	@Failure		500	{object}	render.ErrorResponse	"Internal Server Error"
//	@Router			/api/v1/user/me/mcp/tokens [post]
func CreateMCPToken(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	var body MCPTokenRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		zap.L().Warn("MCP token json decode", zap.Error(err))
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	response, err := clients.C().Auth().CreateMCPToken(r.Context(), &authpb.CreateMCPTokenRequest{
		UserId:      userID,
		Name:        body.Name,
		ExpiresDays: body.ExpiresDays,
	})
	if err != nil {
		zap.L().Error("Create MCP token", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	render.JSON(w, r, models.MCPTokenCreated{
		MCPToken: mappers.MCPTokenFromProto(response.GetToken()),
		Token:    response.GetPlaintext(),
	})
}

// RevokeMCPToken godoc
//
//	@Id				RevokeMCPToken
//
//	@Summary		Revoke an MCP token
//	@Description	Revokes a personal access token of the authenticated user.
//	@Tags			MCP
//	@Param			id	path	string	true	"token ID"
//	@Security		Bearer
//	@Success		204	"No Content"
//	@Failure		401	{string}	string					"Permission denied"
//	@Failure		404	{string}	string					"Token not found"
//	@Failure		500	{object}	render.ErrorResponse	"Internal Server Error"
//	@Router			/api/v1/user/me/mcp/tokens/{id} [delete]
func RevokeMCPToken(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	id, ok := U().ParseParamUUID(w, r, "id")
	if !ok {
		return
	}

	_, err := clients.C().Auth().RevokeMCPToken(r.Context(), &authpb.RevokeMCPTokenRequest{UserId: userID, Id: id.String()})
	if err != nil {
		zap.L().Error("Revoke MCP token", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

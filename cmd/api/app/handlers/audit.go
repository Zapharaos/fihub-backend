package handlers

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers/render"
	"github.com/Zapharaos/fihub-backend/gen/go/auditpb"
	"github.com/Zapharaos/fihub-backend/internal/mappers"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"google.golang.org/protobuf/types/known/timestamppb"
)

var errUserIDInvalid = errors.New("user-id-invalid")

// parseAuditDates parses the optional from / to query parameters (RFC3339, "to" being inclusive)
func parseAuditDates(r *http.Request) (from, to *timestamppb.Timestamp, err error) {
	query := r.URL.Query()
	if value := query.Get("from"); value != "" {
		date, parseErr := time.Parse(time.RFC3339, value)
		if parseErr != nil {
			return nil, nil, errDateInvalid
		}
		from = timestamppb.New(date.UTC())
	}
	if value := query.Get("to"); value != "" {
		date, parseErr := time.Parse(time.RFC3339, value)
		if parseErr != nil {
			return nil, nil, errDateInvalid
		}
		if date.Nanosecond() == 0 {
			date = date.Add(time.Second - time.Nanosecond)
		}
		to = timestamppb.New(date.UTC())
	}
	return from, to, nil
}

// parseAuditPagination parses the optional page / page_size query parameters
func parseAuditPagination(r *http.Request) (page, pageSize int32, err error) {
	if page, err = parsePositiveInt(r, "page"); err != nil {
		return 0, 0, err
	}
	pageSize, err = parsePositiveInt(r, "page_size")
	return page, pageSize, err
}

// splitList splits the repeatable and comma separated values of a query parameter
func splitList(values []string) []string {
	var result []string
	for _, value := range values {
		for _, item := range strings.Split(value, ",") {
			if item = strings.TrimSpace(item); item != "" {
				result = append(result, item)
			}
		}
	}
	return result
}

// ListAuditEvents godoc
//
//	@Id				ListAuditEvents
//
//	@Summary		List the audit events
//	@Description	Lists the audit trail (authentication events and meaningful actions), newest first, filtered and paginated. (Permission: <b>admin.audit.list</b>)
//	@Tags			Audit
//	@Produce		json
//	@Param			user_id		query	string		false	"only the events of this user"
//	@Param			type		query	[]string	false	"event types (repeatable or comma separated)"	collectionFormat(multi)
//	@Param			status		query	string		false	"success | failure"
//	@Param			from		query	string		false	"min date (RFC3339, inclusive)"
//	@Param			to			query	string		false	"max date (RFC3339, inclusive)"
//	@Param			search		query	string		false	"search on the user email, the IP address and the resource id"
//	@Param			page		query	int			false	"page (default 1)"
//	@Param			page_size	query	int			false	"page size (default 25, max 200)"
//	@Security		Bearer
//	@Success		200	{object}	models.AuditEventPage	"audit events"
//	@Failure		400	{object}	render.ErrorResponse	"Bad Request"
//	@Failure		401	{string}	string					"Permission denied"
//	@Failure		500	{object}	render.ErrorResponse	"Internal Server Error"
//	@Router			/api/v1/audit/events [get]
func ListAuditEvents(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	request := &auditpb.ListEventsRequest{
		UserId: query.Get("user_id"),
		Types:  splitList(query["type"]),
		Status: query.Get("status"),
		Search: query.Get("search"),
	}
	if request.UserId != "" {
		if _, err := uuid.Parse(request.UserId); err != nil {
			render.BadRequest(w, r, errUserIDInvalid)
			return
		}
	}
	var err error
	if request.From, request.To, err = parseAuditDates(r); err != nil {
		render.BadRequest(w, r, err)
		return
	}
	if request.Page, request.PageSize, err = parseAuditPagination(r); err != nil {
		render.BadRequest(w, r, err)
		return
	}

	response, err := clients.C().Audit().ListEvents(r.Context(), request)
	if err != nil {
		zap.L().Error("List audit events", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, mappers.AuditEventPageFromProto(response))
}

// ListSuspiciousLogins godoc
//
//	@Id				ListSuspiciousLogins
//
//	@Summary		List the suspicious logins
//	@Description	Lists the logins from a country different from the one of the previous session, newest first. (Permission: <b>admin.audit.list</b>)
//	@Tags			Audit
//	@Produce		json
//	@Param			from		query	string	false	"min date (RFC3339, inclusive)"
//	@Param			to			query	string	false	"max date (RFC3339, inclusive)"
//	@Param			page		query	int		false	"page (default 1)"
//	@Param			page_size	query	int		false	"page size (default 25, max 200)"
//	@Security		Bearer
//	@Success		200	{object}	models.AuditEventPage	"suspicious logins"
//	@Failure		400	{object}	render.ErrorResponse	"Bad Request"
//	@Failure		401	{string}	string					"Permission denied"
//	@Failure		500	{object}	render.ErrorResponse	"Internal Server Error"
//	@Router			/api/v1/audit/suspicious-logins [get]
func ListSuspiciousLogins(w http.ResponseWriter, r *http.Request) {
	request := &auditpb.ListSuspiciousLoginsRequest{}
	var err error
	if request.From, request.To, err = parseAuditDates(r); err != nil {
		render.BadRequest(w, r, err)
		return
	}
	if request.Page, request.PageSize, err = parseAuditPagination(r); err != nil {
		render.BadRequest(w, r, err)
		return
	}

	response, err := clients.C().Audit().ListSuspiciousLogins(r.Context(), request)
	if err != nil {
		zap.L().Error("List suspicious logins", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, mappers.AuditEventPageFromProto(response))
}

// ListLoginCountries godoc
//
//	@Id				ListLoginCountries
//
//	@Summary		Count the logins per country
//	@Description	Counts the successful logins per country, suspicious ones apart (every user, or one user). (Permission: <b>admin.audit.list</b>)
//	@Tags			Audit
//	@Produce		json
//	@Param			user_id	query	string	false	"only the logins of this user"
//	@Security		Bearer
//	@Success		200	{array}		models.LoginCountryStats	"logins per country"
//	@Failure		400	{object}	render.ErrorResponse		"Bad Request"
//	@Failure		401	{string}	string						"Permission denied"
//	@Failure		500	{object}	render.ErrorResponse		"Internal Server Error"
//	@Router			/api/v1/audit/logins-by-country [get]
func ListLoginCountries(w http.ResponseWriter, r *http.Request) {
	userID := r.URL.Query().Get("user_id")
	if userID != "" {
		if _, err := uuid.Parse(userID); err != nil {
			render.BadRequest(w, r, errUserIDInvalid)
			return
		}
	}

	response, err := clients.C().Audit().ListLoginCountries(r.Context(), &auditpb.ListLoginCountriesRequest{UserId: userID})
	if err != nil {
		zap.L().Error("List login countries", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, mappers.LoginCountriesFromProto(response.GetCountries()))
}

package service

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/Zapharaos/fihub-backend/gen/go/auditpb"
	"github.com/Zapharaos/fihub-backend/internal/audit"
	"github.com/Zapharaos/fihub-backend/internal/geoip"
	"github.com/Zapharaos/fihub-backend/internal/mappers"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/security"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	// permissionAuditList is the permission required to read the audit trail
	permissionAuditList = "admin.audit.list"
	// maxAuditMetadataLength is the maximum size of the metadata of an event
	maxAuditMetadataLength = 4096
	// maxAuditPageSize is the maximum page size of the audit events
	maxAuditPageSize = 200
)

// AuditService is the implementation of the AuditService interface.
type AuditService struct {
	auditpb.UnimplementedAuditServiceServer
}

// RecordEvent implements the RecordEvent RPC method (internal: no permission required).
// The country of the event is resolved from the IP address.
func (s *AuditService) RecordEvent(_ context.Context, req *auditpb.RecordEventRequest) (*auditpb.RecordEventResponse, error) {
	if !slices.Contains(models.AuditEventTypes, req.GetEventType()) {
		return nil, status.Error(codes.InvalidArgument, models.ErrAuditEventInvalid.Error())
	}
	eventStatus := req.GetStatus()
	if eventStatus == "" {
		eventStatus = models.AuditStatusSuccess
	}
	if eventStatus != models.AuditStatusSuccess && eventStatus != models.AuditStatusFailure {
		return nil, status.Error(codes.InvalidArgument, models.ErrAuditEventInvalid.Error())
	}

	metadata := json.RawMessage(req.GetMetadataJson())
	if len(metadata) == 0 {
		metadata = json.RawMessage("{}")
	}
	if len(metadata) > maxAuditMetadataLength || !json.Valid(metadata) {
		return nil, status.Error(codes.InvalidArgument, models.ErrAuditEventInvalid.Error())
	}

	event := models.AuditEvent{
		EventType:    req.GetEventType(),
		ResourceType: req.GetResourceType(),
		ResourceID:   req.GetResourceId(),
		Status:       eventStatus,
		IPAddress:    req.GetIpAddress(),
		UserAgent:    req.GetUserAgent(),
		CountryCode:  geoip.R().CountryForIP(req.GetIpAddress()),
		Metadata:     metadata,
	}
	if userID, err := uuid.Parse(req.GetUserId()); err == nil {
		event.UserID = &userID
	}

	repository := audit.R()
	if repository == nil {
		return nil, status.Error(codes.Unavailable, "audit unavailable")
	}
	if err := repository.Create(event); err != nil {
		zap.L().Error("Cannot record audit event", zap.String("type", event.EventType), zap.Error(err))
		return nil, status.Error(codes.Internal, "Failed to record audit event")
	}
	return &auditpb.RecordEventResponse{}, nil
}

// ListEvents implements the ListEvents RPC method.
func (s *AuditService) ListEvents(ctx context.Context, req *auditpb.ListEventsRequest) (*auditpb.ListEventsResponse, error) {
	if err := security.Facade().CheckPermission(ctx, permissionAuditList); err != nil {
		zap.L().Error("CheckPermission", zap.Error(err))
		return nil, err
	}

	filter := models.AuditEventFilter{Status: req.GetStatus(), Types: req.GetTypes(), Search: req.GetSearch()}
	if req.GetUserId() != "" {
		userID, err := uuid.Parse(req.GetUserId())
		if err != nil {
			return nil, status.Error(codes.InvalidArgument, "Invalid user ID")
		}
		filter.UserID = &userID
	}
	if filter.Status != "" && filter.Status != models.AuditStatusSuccess && filter.Status != models.AuditStatusFailure {
		return nil, status.Error(codes.InvalidArgument, models.ErrAuditEventInvalid.Error())
	}
	for _, t := range filter.Types {
		if !slices.Contains(models.AuditEventTypes, t) {
			return nil, status.Error(codes.InvalidArgument, models.ErrAuditEventInvalid.Error())
		}
	}
	filter.From, filter.To = optionalTimestamps(req.GetFrom(), req.GetTo())

	var err error
	filter.Page, filter.PageSize, err = models.NormalizePagination(int(req.GetPage()), int(req.GetPageSize()),
		models.DefaultAuditPageSize, maxAuditPageSize)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}

	return s.list(func() ([]models.AuditEvent, int64, error) { return audit.R().List(filter) }, filter.Page, filter.PageSize)
}

// ListSuspiciousLogins implements the ListSuspiciousLogins RPC method.
func (s *AuditService) ListSuspiciousLogins(ctx context.Context, req *auditpb.ListSuspiciousLoginsRequest) (*auditpb.ListEventsResponse, error) {
	if err := security.Facade().CheckPermission(ctx, permissionAuditList); err != nil {
		zap.L().Error("CheckPermission", zap.Error(err))
		return nil, err
	}

	page, pageSize, err := models.NormalizePagination(int(req.GetPage()), int(req.GetPageSize()),
		models.DefaultAuditPageSize, maxAuditPageSize)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	from, to := optionalTimestamps(req.GetFrom(), req.GetTo())

	return s.list(func() ([]models.AuditEvent, int64, error) {
		return audit.R().ListSuspiciousLogins(from, to, page, pageSize)
	}, page, pageSize)
}

// ListLoginCountries implements the ListLoginCountries RPC method.
func (s *AuditService) ListLoginCountries(ctx context.Context, req *auditpb.ListLoginCountriesRequest) (*auditpb.ListLoginCountriesResponse, error) {
	if err := security.Facade().CheckPermission(ctx, permissionAuditList); err != nil {
		zap.L().Error("CheckPermission", zap.Error(err))
		return nil, err
	}

	var userID *uuid.UUID
	if req.GetUserId() != "" {
		id, err := uuid.Parse(req.GetUserId())
		if err != nil {
			return nil, status.Error(codes.InvalidArgument, "Invalid user ID")
		}
		userID = &id
	}

	stats, err := audit.R().CountLoginsByCountry(userID)
	if err != nil {
		zap.L().Error("Cannot count the logins by country", zap.Error(err))
		return nil, status.Error(codes.Internal, "Failed to count the logins")
	}

	response := &auditpb.ListLoginCountriesResponse{Countries: make([]*auditpb.LoginCountry, len(stats))}
	for i, s := range stats {
		response.Countries[i] = &auditpb.LoginCountry{CountryCode: s.CountryCode, Count: s.Count, SuspiciousCount: s.SuspiciousCount}
	}
	return response, nil
}

func (s *AuditService) list(query func() ([]models.AuditEvent, int64, error), page, pageSize int) (*auditpb.ListEventsResponse, error) {
	if audit.R() == nil {
		return nil, status.Error(codes.Unavailable, "audit unavailable")
	}
	events, total, err := query()
	if err != nil {
		zap.L().Error("Cannot list the audit events", zap.Error(err))
		return nil, status.Error(codes.Internal, "Failed to list audit events")
	}
	return &auditpb.ListEventsResponse{
		Events:   mappers.AuditEventsToProto(events),
		Total:    total,
		Page:     int32(page),
		PageSize: int32(pageSize),
	}, nil
}

func optionalTimestamps(from, to *timestamppb.Timestamp) (*time.Time, *time.Time) {
	var f, t *time.Time
	if from != nil {
		a := from.AsTime().UTC()
		f = &a
	}
	if to != nil {
		b := to.AsTime().UTC()
		t = &b
	}
	return f, t
}
